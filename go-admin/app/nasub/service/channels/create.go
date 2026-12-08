package channels

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/naslog"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/syncinfra"
)

const (
	maxKeyBytes = 64 << 10
	typeCodex   = 57
	typeAzure   = 3
	typeVertex  = 41
	typeAWS     = 33
)

// 一次提交的推送并发：整体至多 pushMaxParallel 条在途，同一站点至多
// pushPerPoolParallel 条（多命中同站点时排队，不超发）。
const (
	pushMaxParallel     = 4
	pushPerPoolParallel = 2
)

// CreateRequest is the body of a channel submission; anything else in it is
// ignored. UserID counts for admins only (a key on behalf of one of their
// suppliers). The channel always uses its template's base URL — BaseURL in a
// submission is ignored for every caller (an address the operator did not
// choose is an attack surface). Label is the required 标识: the seed the
// 批次名称 is generated from (「标识-日期-时间-随机码」, stored as the main
// table's own name; see PushName) — every channel name follows the same rule.
// Extra holds the new-api fields the type needs — Vertex AI's key format /
// project id (settings) and deployment region (other) — validated by
// ParseExtra. Azure's API version no longer lives here: it rides the
// 三段式 key (资源段|密钥|API版本, parseAzureKey), as does the endpoint.
//
// 匹配上号是唯一的上号路径：TemplateID 必须为 0（传了即 400），GroupID 必选。
// 旧的单模板路径（TemplateID>0，一模板一条渠道、批量一行一密钥）已下线——
// 它建出的渠道不挂在渠道主表（上传批次）下，出账与结算没有归属。
type CreateRequest struct {
	Type  int    `json:"type"`
	Label string `json:"label"`
	// Proxy is the supplier's relay egress (socks5/socks5h/http/https), one
	// line per channel: a single line is shared by the whole submission, one
	// line per key maps line to channel. It rides the channel's new-api
	// setting — never the base_url (SSRF 红线不变).
	Proxy          string `json:"proxy"`
	RpmLimit       int    `json:"rpm_limit"`
	RpmRampMinutes int    `json:"rpm_ramp_minutes"`
	Key            string `json:"key"`
	Mode           string `json:"mode"`
	MultiKeyMode   string `json:"multi_key_mode"`
	UserID         int64  `json:"user_id"`
	Models         string `json:"models"`
	TemplateID     int64  `json:"template_id"`
	// GroupID 是必选的渠道分组（nasub_channel_group）：分组是运营定的具名口径
	// （结算折扣/模型范围/站点集合），一次提交的分流边界——只在该分组的启用
	// 模板里匹配。
	GroupID int             `json:"group_id"`
	BaseURL string          `json:"base_url"`
	Extra   json.RawMessage `json:"extra"`
	// RetryOfSupply 是「补齐失败命中」模式：传批次 id 时不再新建主表行，
	// 命中渠道挂到该批次下（沿用原批次的配置，密钥来自本次提交）。只补批次
	// 还缺的命中——已有正常渠道（或已被删除）的不再建第二份（refillGaps）。
	// 归属校验不过即 404。密钥不落库（方案 B）是补齐必须重新粘贴密钥的原因。
	RetryOfSupply int `json:"retry_of_supply"`
	// RequestId 是提交幂等键（客户端生成的 UUID）：重复提交（双击/重试）
	// 命中唯一键即返回原批次，不再建出第二份渠道。空 = 不做幂等。
	RequestId string `json:"request_id"`
	// KeyMode 是 AWS 的密钥形态（配置区胶囊二选一）：bedrock = AK/SK 两段
	// 或 ABSK 单段混传（系统探测，原样上送）；claude_proxy = 每行
	// 「密钥,BaseURL」，BaseURL 限 AWS 官方地址白名单（parseAwsClaudeProxyKey
	// 拆出渠道级地址，同 Azure 三段式的注入模式）。空 = 类型默认形态。
	KeyMode string `json:"key_mode"`
}

func errf(status int, format string, args ...any) error {
	return &connection.Error{Status: status, Msg: fmt.Sprintf(format, args...)}
}

// 站点不可推送的两档原因（定型阶段与推送前复核共用同一文案）：down =
// 瞬态可重试；已禁 = 运营闸门，联系管理员。
const (
	poolDownMsg  = "站点暂时不可用，请稍后再试"
	poolNoNewMsg = "该模板的站点已停止接收新渠道，请联系管理员"
)

// pushablePool answers the pool a hit may push to right now, or a rejection
// reason: 推送前的运行时复核（Reload 换整套原子集，拿到的是新鲜指针）——
// 定型阶段到并行推送之间站点可能已被禁用/失联，不再把渠道推进去。
func pushablePool(pools *connection.Pools, poolID int64) (*connection.Pool, string) {
	p := pools.Get(poolID)
	if p == nil || p.Reason != "" {
		return nil, poolDownMsg
	}
	if !p.AcceptNew {
		return nil, poolNoNewMsg
	}
	return p, ""
}

// validLabel trims and checks a 标识 (the batch-name seed): required, 1-40
// characters, no control characters. The stored 批次名称 is generated from
// it as 「标识-日期-时间-随机码」 (PushName), so 40 seed runes keep the
// generated name ≤ 61 — inside the label column's 64 and new-api's 128.
func validLabel(label string) (string, error) {
	label = strings.TrimSpace(label)
	if label == "" {
		return "", errf(http.StatusBadRequest, "批次名称（标识）不能为空")
	}
	n := utf8.RuneCountInString(label)
	if n > 40 || !utf8.ValidString(label) || strings.ContainsFunc(label, unicode.IsControl) {
		return "", errf(http.StatusBadRequest, "批次名称（标识）须为 1–40 个字符且不含控制字符")
	}
	return label, nil
}

// CleanKey trims every line and drops the empty ones, in every mode: a pasted
// trailing newline would otherwise make a key that always fails upstream.
func CleanKey(raw string) string {
	var lines []string
	for line := range strings.Lines(raw) {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

// azureRegions 是「只填地区」写法认得的 Azure 区域名（小写）：命中才解析成
// {region}.api.cognitive.microsoft.com，其余不带点号的第一段按资源名处理
// （{resource}.openai.azure.com）。资源名恰与某个区域同名的，请粘完整地址。
var azureRegions = map[string]bool{
	"eastus": true, "eastus2": true, "westus": true, "westus2": true, "westus3": true,
	"centralus": true, "northcentralus": true, "southcentralus": true, "westcentralus": true,
	"canadacentral": true, "canadaeast": true, "brazilsouth": true, "brazilsoutheast": true, "mexicocentral": true,
	"northeurope": true, "westeurope": true, "uksouth": true, "ukwest": true,
	"francecentral": true, "francesouth": true, "germanywestcentral": true,
	"switzerlandnorth": true, "switzerlandwest": true, "swedencentral": true, "norwayeast": true,
	"polandcentral": true, "spaincentral": true, "italynorth": true, "austriaeast": true, "denmarkeast": true,
	"japaneast": true, "japanwest": true, "koreacentral": true, "koreasouth": true,
	"southeastasia": true, "eastasia": true,
	"australiaeast": true, "australiasoutheast": true, "australiacentral": true,
	"centralindia": true, "southindia": true, "westindia": true,
	"israelcentral": true, "uaenorth": true, "qatarcentral": true, "southafricanorth": true,
}

// upstreamURL 解析供应商粘贴的上游地址，只放行"host 可被白名单精确约束"
// 的输入。能把文本走私过 host 匹配的语法——锚点（#）、查询（?）、账号
// （user@）、显式端口、反斜杠——在这些端点上没有正当用途，一律拒绝：
// `bedrock-runtime.attacker.com#.amazonaws.com`、`127.0.0.1/?.amazonaws.com`
// 这类经典绕过全部骑在这些语法上。回环/内网/链路本地地址也在此拒绝——
// 这是"操作员没有选择的地址"入口（中继代理入口另有 ForbiddenProxyHost，
// 两者共用同一把尺）。反斜杠单独拒绝：url.Parse 对它处理含糊，不值得依赖。
func upstreamURL(raw string) (*url.URL, error) {
	s := strings.TrimSpace(raw)
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	if strings.Contains(s, `\`) {
		return nil, errors.New("地址不允许包含反斜杠")
	}
	u, perr := url.Parse(s)
	if perr != nil || u.Host == "" {
		return nil, errors.New("地址无法解析")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, errors.New("地址只支持 http(s)")
	}
	if u.Fragment != "" || u.RawQuery != "" || u.User != nil {
		return nil, errors.New("地址不允许携带锚点、查询或账号信息")
	}
	if u.Port() != "" {
		return nil, errors.New("地址不允许携带端口")
	}
	host := strings.ToLower(u.Hostname())
	if why, bad := ForbiddenProxyHost(host); bad {
		return nil, fmt.Errorf("内网地址不可用（%s）", why)
	}
	return u, nil
}

// hostOnSuffixes 报告 host 是否恰好是后缀之一或其真子域——"." 边界把
// evilazure.com 这类假后缀挡在外面。
func hostOnSuffixes(host string, suffixes []string) bool {
	for _, s := range suffixes {
		if host == s || strings.HasSuffix(host, "."+s) {
			return true
		}
	}
	return false
}

// azureEndpointHosts 是 Azure 官方资源域后缀：供应商资源段（三段式密钥的
// 第一段）落在其中之一才放行——"官方地址"红线在这里收口。商用云与政府云
// （azure.us）都在微软控制的域内。模板地址不走这里：那是操作员选择的地址，
// 信任前提不同（ValidURL）。
var azureEndpointHosts = []string{
	"openai.azure.com", "services.ai.azure.com", "cognitiveservices.azure.com",
	"api.cognitive.microsoft.com",
	"openai.azure.us", "services.ai.azure.us", "cognitiveservices.azure.us",
}

// azureEndpoint resolves the first key segment into the channel's upstream
// address, the three accepted spellings of the 三段式 key:
//   - a full address (with or without the scheme) is used as pasted — but the
//     host must land on the Azure official domains (azureEndpointHosts):
//     the supplier knows their own resource, the platform still refuses to
//     relay to anything else (SSRF 红线)；
//   - a dotted host gets https prepended (docs-xxx.openai.azure.com);
//   - a bare word is a region on the list or, failing that, a resource name.
func azureEndpoint(seg string, granted map[string]struct{}) (string, error) {
	s := strings.TrimRight(strings.TrimSpace(seg), "/")
	if !strings.Contains(s, "://") && strings.Contains(s, ".") {
		s = "https://" + s // 省了协议的主机名，与 extra.base_url 的旧口径一致
	}
	if strings.Contains(s, "://") {
		u, err := upstreamURL(s)
		if err != nil {
			return "", err
		}
		host := strings.ToLower(u.Hostname())
		// 特批名单（方案决策点 D5）：官方域之外，管理员逐 host 特批的也能走
		// ——走私语法与内网检查已在 upstreamURL 全数通过，这里只放宽「官方域」。
		if !hostOnSuffixes(host, azureEndpointHosts) {
			if _, ok := granted[host]; !ok {
				return "", errors.New("地址不在 Azure 官方域内（openai.azure.com / services.ai.azure.com / cognitiveservices.azure.com / api.cognitive.microsoft.com 及 azure.us 对应域）")
			}
		}
		return s, nil
	}
	if azureRegions[strings.ToLower(s)] {
		return fmt.Sprintf("https://%s.api.cognitive.microsoft.com", strings.ToLower(s)), nil
	}
	return fmt.Sprintf("https://%s.openai.azure.com", s), nil
}

// parseAzureKey splits the 三段式 Azure onboarding key 「资源段|密钥|API版本」:
// it returns the bare key text (the middle segment per line, line order kept
// for the aggregated multi-key channel) plus the channel-level upstream
// address and API version. Aggregating lines must agree on both — the
// channel carries exactly one of each. The key segment itself holds no pipe
// (Azure keys are base64-shaped), so anything but exactly three segments is
// a paste gone wrong and is named as such with the line number.
func parseAzureKey(raw string, granted map[string]struct{}) (key, baseURL, apiVersion string, err error) {
	lines := strings.Split(raw, "\n")
	pure := make([]string, 0, len(lines))
	for i, line := range lines {
		parts := strings.Split(line, "|")
		if len(parts) != 3 {
			return "", "", "", errf(http.StatusBadRequest, "Azure 密钥格式须为 资源|密钥|API版本（第 %d 行）", i+1)
		}
		seg, k, ver := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]), strings.TrimSpace(parts[2])
		if seg == "" || k == "" || ver == "" {
			return "", "", "", errf(http.StatusBadRequest, "Azure 密钥三段（资源|密钥|API版本）都不能为空（第 %d 行）", i+1)
		}
		base, eerr := azureEndpoint(seg, granted)
		if eerr != nil {
			return "", "", "", errf(http.StatusBadRequest, "Azure 密钥资源段不合法（第 %d 行）：%v", i+1, eerr)
		}
		if i == 0 {
			baseURL, apiVersion = base, ver
		} else if base != baseURL || ver != apiVersion {
			return "", "", "", errf(http.StatusBadRequest, "多密钥聚合的资源段与 API 版本必须一致（第 %d 行与第 1 行不同）", i+1)
		}
		pure = append(pure, k)
	}
	return strings.Join(pure, "\n"), baseURL, apiVersion, nil
}

// awsClaudeProxyBaseHostRe 是 Claude 代理 (api.aws) 形态 Base URL 的白名单：
// 三个 AWS 官方地址格式，{region} 限 AWS 地区字符集，域名必须落在 AWS 控
// 制的 api.aws / amazonaws.com 之下。匹配对象是 url.Parse 取出的 host
// （upstreamURL）——`#`/`?`/userinfo/端口等走私语法在解析层就已拒绝，
// 旧的字符串前后缀匹配（`bedrock-runtime.attacker.com#.amazonaws.com` 可
// 绕过）不能再用。
var awsClaudeProxyBaseHostRe = regexp.MustCompile(
	`^(bedrock-mantle|bedrock-runtime|aws-external-anthropic)\.[a-z0-9-]{1,32}\.(api\.aws|amazonaws\.com)$`)

// awsClaudeProxyBaseOK reports whether a Base URL lands on the whitelist.
// The scheme is optional (https prepended), the trailing slash and any path
// are ignored for the channel value but a non-root path refuses: these
// endpoints live at the domain root, a path is either a paste gone wrong or
// an attempt to smuggle something past the host check.
func awsClaudeProxyBaseOK(base string, granted map[string]struct{}) bool {
	u, err := upstreamURL(strings.TrimRight(strings.TrimSpace(base), "/"))
	if err != nil {
		return false
	}
	if p := strings.TrimRight(u.Path, "/"); p != "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return awsClaudeProxyBaseHostRe.MatchString(host) || hostGranted(host, granted)
}

// hostGranted answers whether the host sits on the admin-approved list
// (方案决策点 D5): the official-domain whitelists take it in addition.
func hostGranted(host string, granted map[string]struct{}) bool {
	if len(granted) == 0 {
		return false
	}
	_, ok := granted[host]
	return ok
}

// parseAwsClaudeProxyKey splits the AWS Claude 代理 (api.aws) key lines
// 「密钥,BaseURL」（逗号或空格分隔）: it returns the bare key text plus the
// channel-level Base URL, which must land on the AWS whitelist
// (awsClaudeProxyBaseOK). Aggregating lines must share one Base URL — the
// channel carries exactly one (same constraint as the Azure 三段式).
func parseAwsClaudeProxyKey(raw string, granted map[string]struct{}) (key, baseURL string, err error) {
	lines := strings.Split(raw, "\n")
	pure := make([]string, 0, len(lines))
	for i, line := range lines {
		parts := strings.FieldsFunc(line, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' })
		if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
			return "", "", errf(http.StatusBadRequest, "AWS 密钥格式须为 密钥,BaseURL（第 %d 行）", i+1)
		}
		k, base := strings.TrimSpace(parts[0]), strings.TrimRight(strings.TrimSpace(parts[1]), "/")
		if !awsClaudeProxyBaseOK(base, granted) {
			return "", "", errf(http.StatusBadRequest, "第 %d 行渠道 Base URL 不在白名单内（限 bedrock-mantle.{region}.api.aws、bedrock-runtime.{region}.amazonaws.com、aws-external-anthropic.{region}.api.aws）", i+1)
		}
		if i == 0 {
			baseURL = base
		} else if !strings.EqualFold(strings.TrimRight(base, "/"), strings.TrimRight(baseURL, "/")) {
			return "", "", errf(http.StatusBadRequest, "多密钥聚合的 Base URL 必须一致（第 %d 行与第 1 行不同）", i+1)
		}
		pure = append(pure, k)
	}
	return strings.Join(pure, "\n"), baseURL, nil
}

// ValidURL is the format check for a base URL set in a template, which may
// point at http and internal hosts. Credentials are refused: the URL ends up
// in the audit log.
func ValidURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.User == nil
}

// checkMode also refuses what new-api would accept but cannot work: several
// plain keys stored as one key, or a Codex JSON key split into lines.
func checkMode(req CreateRequest, key string) error {
	switch req.Mode {
	case "single":
		if strings.Contains(key, "\n") && !strings.HasPrefix(key, "{") && !strings.HasPrefix(key, "[") {
			return errf(http.StatusBadRequest, "单个添加只能填一个密钥，多个密钥请选择批量添加或多密钥聚合")
		}
		return nil
	case "batch", "multi_to_single":
		if req.Type == typeCodex {
			return errf(http.StatusBadRequest, "Codex 渠道只支持单个添加")
		}
		if req.Mode == "multi_to_single" && req.MultiKeyMode != "" && req.MultiKeyMode != "random" && req.MultiKeyMode != "polling" {
			return errf(http.StatusBadRequest, "multi_key_mode 只能为 random 或 polling")
		}
		return nil
	}
	return errf(http.StatusBadRequest, "mode 只能为 single、batch 或 multi_to_single")
}

// templatesOfGroup keeps a type's enabled templates bound to one 渠道分组 —
// 分组限定匹配：跨组的模板即使模型有交集也不命中（分组是一次提交的分流
// 边界：结算折扣与模型范围按组计）。模板可绑多个分组：集合含目标分组即
// 命中，同一模板参与其每个绑定分组的匹配。
func templatesOfGroup(tpls []Template, groupID int) []Template {
	return slices.DeleteFunc(slices.Clone(tpls), func(t Template) bool { return !slices.Contains(t.GroupIDs, groupID) })
}

// refillGaps keeps the hits a 补齐 (RetryOfSupply) still owes the batch. Every
// enabled template of the group matches again, the ones that already came
// out included — re-creating those put the same key on the same site twice.
// A template is no longer owed once the batch holds a channel of it that is
// in good order (the lost page's own yardstick, negated: batch intent,
// channel intent, remote state and every delivery converged) or was deleted
// on purpose — 补齐 never brings a deleted channel back. What the lost page
// lists is exactly what gets re-created, and a retried 补齐 finds its own
// work converged and answers that nothing is owed.
func refillGaps(ctx context.Context, orm *gorm.DB, tpls []Template, supplyID int) ([]Template, error) {
	var done []struct{ TemplateID int64 }
	if err := orm.WithContext(ctx).Raw(`SELECT DISTINCT c.template_id AS template_id FROM nasub_channel c
		JOIN nasub_supply s ON s.id = c.supply_id
		WHERE c.supply_id = ? AND c.template_id IS NOT NULL
			AND (c.deleted_at <> 0 OR NOT `+fmt.Sprintf(lostChannelCond, "s.status")+`)`, supplyID).Scan(&done).Error; err != nil {
		return nil, err
	}
	set := make(map[int64]bool, len(done))
	for _, d := range done {
		set[d.TemplateID] = true
	}
	return slices.DeleteFunc(slices.Clone(tpls), func(t Template) bool { return set[t.ID] }), nil
}

// assignPoolProxy 提交留空代理时的分配器：按「最少分配优先」从可用代理里
// 挑一台并把计数 +1，返回这台的池内 id 与带凭据的地址。挑选与 +1 在同一
// 事务里，候选行先锁后读（FOR UPDATE；sqlite 无行锁，靠它单写者串行）：
// 先读后写时两次并发提交都按旧计数挑中同一台，「差 ≤1」的轮转在并发下
// 失真。池子空/查询失败返回 (0, "")：渠道直连（现行为兜底）。分出去的
// 计数在命中推送/落库失败时由 releasePoolProxy 收回。
func assignPoolProxy(ctx context.Context, orm *gorm.DB) (int, string) {
	var pick models.ProxyPoolItem
	err := orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		q := tx.Where("status = 1 AND deleted_at = 0").Order("assigned_count ASC, id ASC")
		if tx.Dialector.Name() != "sqlite" {
			q = q.Clauses(clause.Locking{Strength: "UPDATE"})
		}
		if err := q.First(&pick).Error; err != nil {
			return err
		}
		return tx.Model(&models.ProxyPoolItem{}).Where("id = ?", pick.Id).
			UpdateColumn("assigned_count", gorm.Expr("assigned_count + 1")).Error
	})
	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			logf("proxy pool assign: %v", err)
		}
		return 0, "" // 池子空或查询失败：渠道直连
	}
	return pick.Id, pick.URL()
}

// releasePoolProxy 把 assignPoolProxy 分出去的计数还回去：那次命中的
// 渠道没建出来（推送失败）或没落库（站点上已补偿删除），没有渠道走这台
// 代理。只增不减会让「最少分配优先」越来越偏向没接过活的机器。减到 0
// 为止——迁移/软删路径不经过这里，计数可能已经低于本地的记法。
func releasePoolProxy(ctx context.Context, orm *gorm.DB, id int) {
	if id <= 0 {
		return
	}
	err := orm.WithContext(ctx).Model(&models.ProxyPoolItem{}).Where("id = ?", id).
		UpdateColumn("assigned_count", gorm.Expr("CASE WHEN assigned_count > 0 THEN assigned_count - 1 ELSE 0 END")).Error
	if err != nil {
		logf("proxy pool release: %v", err)
	}
}

// movePoolProxyCount 让计数跟上编辑：渠道的出口从一台池代理换到别处，它
// 名下的分配随之交回；换到另一台池代理则由那台接手。只认池代理的完整地址
// （含凭据）——用户自己填的地址即使落在池代理的主机上，也不是池子分出去的。
// 掩码地址原样提交的往返前后同值，这里不动。
func movePoolProxyCount(ctx context.Context, orm *gorm.DB, from, to string) {
	if from == to {
		return
	}
	var items []models.ProxyPoolItem
	if err := orm.WithContext(ctx).Where("deleted_at = 0").Find(&items).Error; err != nil {
		logf("proxy pool recount: %v", err)
		return
	}
	for i := range items {
		switch items[i].URL() {
		case from:
			releasePoolProxy(ctx, orm, items[i].Id)
		case to:
			if err := orm.WithContext(ctx).Model(&models.ProxyPoolItem{}).Where("id = ?", items[i].Id).
				UpdateColumn("assigned_count", gorm.Expr("assigned_count + 1")).Error; err != nil {
				logf("proxy pool recount: %v", err)
			}
		}
	}
}

// ModelList splits a comma-separated model list, trimmed and without repeats.
func ModelList(models string) []string {
	var out []string
	for m := range strings.SplitSeq(models, ",") {
		if m = strings.TrimSpace(m); m != "" && !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	return out
}

// pickModels checks that requested names at least one model of the template and
// no other, and returns them in the template's order.
func pickModels(template, requested string) (string, error) {
	allowed, want := ModelList(template), ModelList(requested)
	if len(want) == 0 {
		return "", errf(http.StatusBadRequest, "至少选择一个模型")
	}
	for _, m := range want {
		if !slices.Contains(allowed, m) {
			return "", errf(http.StatusBadRequest, "模型 %s 不在可选范围内", m)
		}
	}
	allowed = slices.DeleteFunc(allowed, func(m string) bool { return !slices.Contains(want, m) })
	return strings.Join(allowed, ","), nil
}

// intersectModels keeps the requested names that are also in the template's
// own list, in the template's order — pickModels' ordering rule, but names
// the template lacks simply don't match this template instead of failing it.
// Empty answer = this template is not a match.
func intersectModels(templateModels string, want []string) string {
	allowed := ModelList(templateModels)
	kept := slices.DeleteFunc(slices.Clone(allowed), func(m string) bool { return !slices.Contains(want, m) })
	return strings.Join(kept, ",")
}

// matchClaims narrows a template's claimed models to what may actually flow
// at match time: 类型级停用摘除（「可选模型」页只停用不删除，模板保存时刻
// 的 checkTypeModels 约束不回溯存量行）+ 所选分组范围（非空时）交集（分组
// 调小不回溯存量模板）。两条都是保存校验的提交侧镜像——摘完与所选模型无
// 交集的模板自然不命中，而不是带着越界/停用模型建出渠道。
func matchClaims(tplModels string, disabled map[string]bool, scope []string) string {
	kept := make([]string, 0, 8)
	for _, m := range ModelList(tplModels) {
		if disabled[m] {
			continue
		}
		if len(scope) > 0 && !slices.Contains(scope, m) {
			continue
		}
		kept = append(kept, m)
	}
	return strings.Join(kept, ",")
}

// typeDisabledByType answers 类型级停用模型（「可选模型」页的 Disabled 名单）
// 按类型号归集：停用即退出该类型的可选范围——目录候选（Types()）与匹配定
// 型（createMatched）共用同一份，所见即所选。查无行 = 未配置，空表；读失败
// 返回错误——调用方据此拒答（目录不出、提交不受），名单读不到就当没停用
// 等于把停用模型重新放出来。
func typeDisabledByType(ctx context.Context, orm *gorm.DB) (map[int]map[string]bool, error) {
	var rows []models.TypeModels
	if err := orm.WithContext(ctx).Select("channel_type", "disabled").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("read type disabled models: %w", err)
	}
	out := make(map[int]map[string]bool, len(rows))
	for _, r := range rows {
		set := make(map[string]bool)
		for _, m := range ModelList(r.Disabled) {
			set[m] = true
		}
		out[r.ChannelType] = set
	}
	return out, nil
}

// applyTemplateExtra merges the template's new-api passthrough baseline under
// the caller's own extra: the caller's value wins, the template fills what
// the caller left out. The baseline carries no setting/settings/base_url, so
// nothing here can touch the key-format or the address rules.
func applyTemplateExtra(extra newapi.Extra, tpl Template) newapi.Extra {
	if tpl.Extra == nil {
		return extra
	}
	t := tpl.Extra
	if strings.TrimSpace(extra.Other) == "" {
		extra.Other = t.Other
	}
	if extra.ModelMapping == "" {
		extra.ModelMapping = t.ModelMapping
	}
	if extra.StatusCodeMapping == "" {
		extra.StatusCodeMapping = t.StatusCodeMapping
	}
	if extra.HeaderOverride == "" {
		extra.HeaderOverride = t.HeaderOverride
	}
	if extra.ParamOverride == "" {
		extra.ParamOverride = t.ParamOverride
	}
	if extra.AutoBan == nil {
		extra.AutoBan = t.AutoBan
	}
	if extra.Tag == "" {
		extra.Tag = t.Tag
	}
	if extra.OpenAIOrganization == "" {
		extra.OpenAIOrganization = t.OpenAIOrganization
	}
	return extra
}

// Owner resolves whose the new channel is: a supplier owns theirs; an admin
// owns it themselves or gives it to a supplier in their scope. Either way the
// channel lands in the "own chain" of the supplier's admin (A6: AdminId is
// the owner's create_by, or the owner themself).
type Owner struct {
	UserID  int64 // the owner sys_user id
	AdminID int64
	// BySupplier：提交账号自己是供应商（不是管理员代供应商提交）。供应商
	// 上号带不了运营侧的基线字段（见 withoutOperatorExtra）。
	BySupplier bool
}

// withoutOperatorExtra takes the operator-side baseline fields out of a
// supplier's submission: 状态码映射 / header 覆盖 / 参数覆盖 / 自动禁用 /
// 标签不随提交者的请求走——只认模板（模板没配就是没有）。修改路径早就这么
// 管（overlayEditExtra：供应商一律保留 spec 冻结值，header_override 可能含
// 上游凭据，不随编辑泄漏），上号却让请求逐字段覆盖模板基线——同一条红线
// 两个口径，重新上一次号就绕过了它。动态字段（other/settings/组织/模型
// 映射/Azure 地址）仍由请求决定。标签列另有系统盖章：上号在 prepareMatch
// 把批次名称盖进 tag（见彼处注释），这里的剥离保证的是提交者带不进自己
// 的标签。
func withoutOperatorExtra(extra newapi.Extra) newapi.Extra {
	extra.StatusCodeMapping, extra.HeaderOverride = "", ""
	extra.ParamOverride, extra.Tag, extra.AutoBan = "", "", nil
	return extra
}

// extraOutcome is extraRules' answer: the (possibly normalized) extra and the
// effective upstream address that goes with it.
type extraOutcome struct {
	extra   newapi.Extra
	baseURL string
}

// relayPolicy is the caller's per-channel relay configuration: the egress
// proxy lines (one shared, or exactly one per key) and the RPM protection
// values (模板基线已垫底). It becomes the channel's new-api setting at push
// time — relay traffic only, never the management egress (ProxySealed).
type relayPolicy struct {
	proxyLines     []string
	rpmLimit       int
	rpmRampMinutes int
}

// relayPolicyOf validates the submission's proxy/RPM fields and lays the
// template's RPM baseline under them (the caller wins, the template fills).
func relayPolicyOf(req CreateRequest, tpl Template) (relayPolicy, error) {
	p := relayPolicy{
		proxyLines:     splitProxyLines(req.Proxy),
		rpmLimit:       req.RpmLimit,
		rpmRampMinutes: req.RpmRampMinutes,
	}
	for _, line := range p.proxyLines {
		if err := validRelayProxy(line); err != nil {
			return p, err
		}
	}
	if p.rpmLimit <= 0 && tpl.Extra != nil && tpl.Extra.RpmLimit > 0 {
		p.rpmLimit = tpl.Extra.RpmLimit
		if p.rpmRampMinutes <= 0 && tpl.Extra.RpmRampMinutes > 0 {
			p.rpmRampMinutes = tpl.Extra.RpmRampMinutes
		}
	}
	if p.rpmLimit < 0 {
		return p, errf(http.StatusBadRequest, "RPM 上限不能为负数")
	}
	if p.rpmRampMinutes < 0 || p.rpmRampMinutes > 60 {
		return p, errf(http.StatusBadRequest, "RPM 爬坡时间须在 0–60 分钟")
	}
	return p, nil
}

// splitProxyLines trims the proxy textarea into its non-empty lines.
func splitProxyLines(raw string) []string {
	var out []string
	for line := range strings.Lines(raw) {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

// validRelayProxy checks one supplier proxy line against the schemes new-api's
// relay dials, and against the addresses that must not be dialled at all.
// Credentials are allowed: the proxy is the supplier's own infrastructure, and
// it is echoed back only to that supplier.
func validRelayProxy(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || !slices.Contains([]string{"http", "https", "socks5", "socks5h"}, u.Scheme) {
		return errf(http.StatusBadRequest, "代理只支持 http/https/socks5/socks5h 地址，如 socks5://user:pass@host:1080")
	}
	// SSRF 硬化，与代理池入库同一把尺：出口代理由站点去拨——供应商填一个
	// 内网/回环地址，站点就成了对方手里的内网端口探针（通/不通即开/关）。
	// 池代理早就拒收这类地址，供应商自填的这一路此前绕过了它。
	if runtime.Tune().ProxyAllowPrivate {
		return nil
	}
	if why, bad := ForbiddenProxyHost(u.Host); bad {
		return errf(http.StatusBadRequest, "不允许内网/回环代理地址（%s），请填写公网可达的代理", why)
	}
	return nil
}

// ForbiddenProxyHost is the SSRF hardening both proxy entrances share — the
// pool's batch import and a supplier's relay proxy line. host 是字面 IP 时直接
// 判私网/回环/链路本地/未指定；是「localhost」直接拒。域名形态不做 DNS 解析
// 校验（解析型内网地址由心跳判活兜底——内网域名拨不出公网目标，自然标
// dead），保持校验纯函数、可单测、无网络往返。It answers why when it
// refuses.
func ForbiddenProxyHost(host string) (string, bool) {
	h := host
	if nh, _, err := net.SplitHostPort(host); err == nil {
		h = nh
	}
	if strings.EqualFold(h, "localhost") {
		return "loopback", true
	}
	ip := net.ParseIP(h)
	if ip == nil {
		return "", false
	}
	switch {
	case ip.IsLoopback():
		return "loopback（" + ip.String() + "）", true
	case ip.IsPrivate():
		return "private（" + ip.String() + "）", true
	case ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast():
		return "link-local（" + ip.String() + "）", true
	case ip.IsUnspecified():
		return "unspecified（" + ip.String() + "）", true
	}
	return "", false
}

// composeSetting builds the channel's new-api `setting` JSON: the relay egress
// proxy, a key of new-api's ChannelSettings dto, and the channel-level RPM
// protection (rpm_limit / rpm_ramp_minutes), which new-api builds that carry
// that middleware read — upstream new-api has no such keys and keeps them
// unacted-on. Empty when nothing is configured, so Extra.Setting stays omitted.
func composeSetting(proxy string, rpmLimit, rpmRampMinutes int) string {
	if proxy == "" && rpmLimit <= 0 && rpmRampMinutes <= 0 {
		return ""
	}
	obj := map[string]any{}
	if proxy != "" {
		obj["proxy"] = proxy
	}
	if rpmLimit > 0 {
		obj["rpm_limit"] = rpmLimit
	}
	if rpmRampMinutes > 0 {
		obj["rpm_ramp_minutes"] = rpmRampMinutes
	}
	raw, err := json.Marshal(obj)
	if err != nil {
		return "" // unreachable: scalars only
	}
	return string(raw)
}

// SettingWithoutProxy clears the proxy out of a setting JSON (channel dials
// direct), keeping rpm_limit / rpm_ramp_minutes as they were; canonical
// re-compose, so a proxy-only setting collapses to "" like a fresh one.
// Only moves when the proxy field is exactly proxyURL — the same full-URL
// match the pool migration uses to leave user-typed addresses alone.
// Returns the new setting and whether it hit.
func SettingWithoutProxy(raw, proxyURL string) (string, bool) {
	st := parseSettingPublic(raw)
	if st.Proxy != proxyURL || st.Proxy == "" {
		return raw, false
	}
	return composeSetting("", st.RpmLimit, st.RpmRampMinutes), true
}

// extraRules validates and normalizes the channel-type rules on extra — the
// one place 上号 and 修改 both run, so the two entries cannot drift:
//   - types that cannot work without other must have it (at submission the
//     template's baseline is already merged in, so other may come from the
//     template when the caller left it out; for Azure it is always the
//     version the 三段式 key carried — parseAzureKey injected it upstream);
//   - Azure's endpoint and AWS claude_proxy's Base URL are channel-level
//     (extra.base_url, required, resolved from the key lines — parseAzureKey /
//     parseAwsClaudeProxyKey); every other type's address stays template-
//     governed, so a base_url there is refused (SSRF: no pointing channels at
//     hosts the operator did not choose) — changing it goes through template
//     editing;
//   - Vertex's region is wrapped into the JSON object new-api demands.
func extraRules(channelType int, extra newapi.Extra, tplBase, keyMode string) (extraOutcome, error) {
	if extra.MissingOther(channelType) {
		return extraOutcome{}, errf(http.StatusBadRequest, "该渠道类型需要填写版本/区域等配置（extra.other）")
	}
	base := tplBase
	switch {
	case channelType == typeAzure:
		base = strings.TrimSpace(extra.BaseURL)
		if base == "" {
			return extraOutcome{}, errf(http.StatusBadRequest, "Azure 渠道需要填写资源地址（extra.base_url）")
		}
	case channelType == typeAWS && keyMode == "claude_proxy":
		// 渠道级地址随密钥行下发（白名单已在 parseAwsClaudeProxyKey 把关）
		base = strings.TrimSpace(extra.BaseURL)
		if base == "" {
			return extraOutcome{}, errf(http.StatusBadRequest, "AWS 渠道需要填写 Base URL（extra.base_url）")
		}
	case strings.TrimSpace(extra.BaseURL) != "":
		return extraOutcome{}, errf(http.StatusBadRequest, "该类型地址随模板下发，不接受上号时填写")
	}
	if channelType == typeVertex {
		extra.Other = newapi.NormalizeVertexRegion(extra.Other)
	}
	return extraOutcome{extra: extra, baseURL: base}, nil
}

// resolveOwner checks the caller (a sys_user id) and, for an admin submitting
// on behalf of a supplier, that the supplier is in the caller's chain: their
// own create_by, or anything for a caller that may see all data. AdminID is
// the owner's create_by, or the owner themself when nobody created them.
// 供应商（含总代）一律只能为自己上号：渠道归属自己，总代的家族经营体现在
// 视野/折扣/结算口径上，不在代上号。
func resolveOwner(ctx context.Context, orm *gorm.DB, caller int64, allData bool, requested int64) (Owner, error) {
	var n int64
	if err := orm.WithContext(ctx).Table("sys_user").Where("user_id = ?", caller).Count(&n).Error; err != nil {
		return Owner{}, err
	}
	if n == 0 {
		return Owner{}, errf(http.StatusNotFound, "用户不存在")
	}
	const profileOf = `SELECT u.create_by AS create_by,
		(SELECT COUNT(*) FROM nasub_portal_profile p WHERE p.user_id = u.user_id) AS profile
		FROM sys_user u WHERE u.user_id = ?`
	var me struct {
		CreateBy int
		Profile  int64
	}
	if err := orm.WithContext(ctx).Raw(profileOf, caller).Scan(&me).Error; err != nil {
		return Owner{}, err
	}
	if me.Profile > 0 { // a supplier submits only for themselves
		if requested != 0 && requested != caller {
			return Owner{}, errf(http.StatusForbidden, "供应商只能为自己上号")
		}
		admin := int64(me.CreateBy)
		if admin == 0 {
			admin = caller
		}
		return Owner{UserID: caller, AdminID: admin, BySupplier: true}, nil
	}
	if requested == 0 { // an admin's own key
		return Owner{UserID: caller, AdminID: caller}, nil
	}
	var target struct {
		CreateBy int
		Profile  int64
	}
	if err := orm.WithContext(ctx).Raw(profileOf, requested).Scan(&target).Error; err != nil {
		return Owner{}, err
	}
	if target.Profile == 0 {
		return Owner{}, errf(http.StatusBadRequest, "所选用户不是供应商")
	}
	if !allData && int64(target.CreateBy) != caller {
		return Owner{}, errf(http.StatusNotFound, "用户不存在")
	}
	admin := int64(target.CreateBy)
	if admin == 0 {
		admin = requested
	}
	return Owner{UserID: requested, AdminID: admin}, nil
}

// Created is one channel a submission made: its local id and the new-api id
// it was pushed to the pool as.
type Created struct {
	ID       int
	NewAPIID int
}

// CreateResult is what a submission produced: the channels recorded (one per
// hit template), the generated 批次名称 (「标识-日期-时间-随机码」— what the
// result card shows and the channel list searches by), its 上传主表 row and
// the per-template outcomes (Matches): one channel per hit, the intersection
// as its models.
type CreateResult struct {
	Channels []Created
	Label    string
	SupplyID int // 上传主表 (nasub_supply) 行
	Matches  []MatchOutcome
	// Replayed：本次是幂等回放（同 request_id 的重复提交）——Channels/Label/
	// SupplyID 是原批次的，Matches 不可重建。调用方据此如实告知「重复提交，
	// 返回的是原批次」，别把它报成「提交了 0 个渠道」。
	Replayed bool
}

// MatchOutcome is one template a matching submission hit: the intersection
// pushed as the channel's models and where the channel landed — or why this
// template failed while its siblings went through.
type MatchOutcome struct {
	TemplateID   int64  `json:"template_id"`
	TemplateName string `json:"template_name"`
	PoolID       int64  `json:"pool_id"`
	Models       string `json:"models"`
	OK           bool   `json:"ok"`
	ChannelID    int    `json:"channel_id,omitempty"`
	NewAPIID     int    `json:"newapi_channel_id,omitempty"`
	Msg          string `json:"msg,omitempty"`
}

// checkMatchMode narrows the modes a matching submission may use: one key, or
// an aggregated multi-key channel, per hit template. A plain batch (a channel
// per key) belonged to the retired single-template path and is refused.
func checkMatchMode(req CreateRequest) error {
	switch req.Mode {
	case "", "single", "multi_to_single":
		return nil
	}
	return errf(http.StatusBadRequest, "匹配上号只支持单个上传或批量上传（聚合）")
}

// shapeMatched freezes one hit template's channel shape: the request's extra
// and relay fields laid over that template's baseline, the intersection as
// the channel's models. claims is the template's model list already narrowed
// by matchClaims（类型级停用/分组范围外的名字不得借道重算回流）; A shape
// error fails this template only; its siblings go on.
func shapeMatched(req CreateRequest, tpl Template, reqExtra newapi.Extra, want []string, claims string) (newapi.ChannelInput, relayPolicy, error) {
	if tpl.ChannelType == typeVertex && reqExtra.Public().VertexKeyType == "api_key" && req.Mode != "" && req.Mode != "single" {
		return newapi.ChannelInput{}, relayPolicy{}, errf(http.StatusBadRequest, "Vertex AI API 密钥模式只支持单个上号")
	}
	policy, err := relayPolicyOf(req, tpl)
	if err != nil {
		return newapi.ChannelInput{}, policy, err
	}
	// 模板基线先垫底再过类型规则：请求覆盖、模板补缺。reqExtra 按值拷贝，
	// 各命中互不串写。
	extra := applyTemplateExtra(reqExtra, tpl)
	base, err := extraRules(tpl.ChannelType, extra, tpl.BaseURL, req.KeyMode)
	if err != nil {
		return newapi.ChannelInput{}, policy, err
	}
	models := intersectModels(claims, want)
	if models == "" { // unreachable: callers only shape intersection hits
		return newapi.ChannelInput{}, policy, errf(http.StatusBadRequest, "该模板没有与所选模型相交的模型")
	}
	ch := newapi.ChannelInput{Type: tpl.ChannelType, BaseURL: base.baseURL, Models: models, Group: tpl.Group,
		Priority: tpl.Priority, Weight: tpl.Weight, Status: 1, Extra: base.extra}
	return ch, policy, nil
}

// createMatched is the matching path of a submission (TemplateID 0): 渠道分类
// and the model list are the caller's choice; every enabled template of the
// type whose model list intersects the submission's models gets one channel —
// its models are the intersection (template order), its site the template's.
// The submission's configuration is recorded once in the 上传主表
// (nasub_supply, keys never stored — 方案 B), the distributed channels hang
// under it (子表, nasub_channel.supply_id). One hit failing to shape, reach
// its pool or push never touches its siblings; the request fails outright
// only when nothing matched or everything pushed failed.
func createMatched(ctx context.Context, orm *gorm.DB, req CreateRequest, label, key string, owner Owner, attachTo int) (CreateResult, error) {
	// 四段流水线：校验与定型准备 → 逐命中定型 → 并行推送 → 落库与回填。
	// 每段只读上一段的产物（见各类型 doc）；段落边界就是拆分前的注释分界，
	// 行为与单体版一致。
	prep, err := prepareMatch(ctx, orm, req, label, key, owner, attachTo)
	if err != nil {
		return CreateResult{}, err
	}
	hits, pos, matches, err := shapeMatches(ctx, orm, prep)
	if err != nil {
		return CreateResult{}, err
	}
	done, chs, results, poolPick, err := pushMatches(ctx, orm, prep, owner, hits, pos, matches)
	if err != nil {
		return CreateResult{}, err
	}
	return recordMatches(ctx, orm, prep, owner, attachTo, hits, matches, done, chs, results, poolPick)
}

// matchedHit is one template-level hit shaped cleanly onto a live, accepting
// pool: 逐命中定型阶段的产物，推送阶段的输入。
type matchedHit struct {
	tpl    Template
	ch     newapi.ChannelInput
	policy relayPolicy
	pool   *connection.Pool
}

// pushedOne is a hit the site confirmed created（含按名读回确认的 recovered）。
type pushedOne struct {
	pool     *connection.Pool
	newapiID int
	pos      int // 在 matches 里的下标（回执顺序 = 模板匹配顺序）
}

// preparedPush is one hit's push payload: spec/名字/出口上下文先串行定型
// （无共享写），只有 CreateChannel 并行。
type preparedPush struct {
	chIn   newapi.ChannelInput
	mode   string
	mkm    string
	raw    []byte
	name   string
	remark string
	pctx   context.Context
}

// pushedResult is one hit's push outcome; 未知的（超时/5xx）带读回提示文案。
type pushedResult struct {
	ok        bool
	newapiID  int
	msg       string
	recovered bool             // 推送异常后按名读回确认成功——回执要说明这一点
	pool      *connection.Pool // 实际推送用的站点（推送前复核后可能比定型阶段的新）
}

// matchPrep is what prepareMatch validates once per submission and the later
// stages read: the request's own words（req/标识/纯密钥）, the matching scope
// （模型清单/停用名单/分组范围/定型好的 extra）and the submission-wide
// fields（代理行/模式/钥匙数/主表名/命中的模板清单）.
type matchPrep struct {
	req        CreateRequest
	label      string
	key        string // 纯密钥：Azure/AWS 三段式已在 prepareMatch 拆段
	want       []string
	disabled   map[string]bool
	groupScope []string
	reqExtra   newapi.Extra
	proxyLines []string
	mode       string
	keyCount   int
	batchLabel string
	templates  []Template // 分组过滤（与补齐缺漏）后的启用模板，定型阶段遍历
}

// prepareMatch is stage one of the submission pipeline: 模式/模型/分组/补齐
// 范围与运行时复核、extra 解析、Azure/AWS 密钥拆段、代理行与聚合参数、
// 主表名。只读库不碰站点；全部通过后返回 matchPrep，后续阶段不重复检查。
func prepareMatch(ctx context.Context, orm *gorm.DB, req CreateRequest, label, key string, owner Owner, attachTo int) (*matchPrep, error) {
	if err := checkMatchMode(req); err != nil {
		return nil, err
	}
	want := ModelList(req.Models)
	if len(want) == 0 {
		return nil, errf(http.StatusBadRequest, "至少选择一个模型")
	}
	enabled, err := EnabledTemplates(ctx, orm, req.Type)
	if err != nil {
		return nil, err
	}
	if len(enabled) == 0 {
		return nil, errf(http.StatusBadRequest, "该分类未开放")
	}
	// 分组限定（上传表单「分类→分组→模型」级联的落点）：只匹配所选渠道
	// 分组的启用模板——同一分组的模板共享运营口径（结算折扣/模型范围），
	// 跨组的模板即使模型有交集也不命中。分组必选、须属于该分类且启用。
	if req.GroupID <= 0 {
		return nil, errf(http.StatusBadRequest, "请选择渠道分组")
	}
	var group models.ChannelGroup
	if err := orm.WithContext(ctx).First(&group, "id = ? AND enabled = ?", req.GroupID, true).Error; err != nil {
		return nil, errf(http.StatusBadRequest, "所选渠道分组不存在或已停用，请重新选择")
	}
	if group.ChannelType != req.Type {
		return nil, errf(http.StatusBadRequest, "渠道分组 %s 不属于所选分类，请重新选择", group.Name)
	}
	enabled = templatesOfGroup(enabled, req.GroupID)
	if len(enabled) == 0 {
		return nil, errf(http.StatusBadRequest, "渠道分组 %s 下没有启用的模板，请联系管理员", group.Name)
	}
	if attachTo > 0 {
		// 补齐只补缺：见 refillGaps。
		enabled, err = refillGaps(ctx, orm, enabled, attachTo)
		if err != nil {
			return nil, err
		}
		if len(enabled) == 0 {
			return nil, errf(http.StatusBadRequest, "该批次的命中都已在，无需补齐")
		}
	}
	// 模型口径运行时复核：类型级停用摘除 + 分组范围交集——模板/分组保存时刻
	// 的约束不回溯存量行，这里按当前口径收窄每条命中（所见即所选的兜底：
	// 目录侧行也按同一口径摘，正常流到不了越界名）。
	tdisabled, err := typeDisabledByType(ctx, orm)
	if err != nil {
		// 停用名单读不到就不提交：当作没停用会把类型级停用的模型重新放出来。
		return nil, errf(http.StatusInternalServerError, "读取停用模型失败，请稍后重试")
	}
	reqExtra, err := newapi.ParseExtra(req.Extra)
	if err != nil {
		return nil, errf(http.StatusBadRequest, "%s", err) // 客户端的 extra 问题，按 400 报
	}
	if owner.BySupplier {
		reqExtra = withoutOperatorExtra(reqExtra)
	}
	if reqExtra.Setting != "" {
		return nil, errf(http.StatusBadRequest, "出口代理与 RPM 保护请用上号表单的专用字段（proxy / rpm），不接受 extra.setting")
	}
	// Azure 的密钥是三段式（资源段|密钥|API版本）：拆出纯密钥与渠道级的上游
	// 地址、API 版本，随 reqExtra 进定型——这两个字段以密钥为准（请求 extra
	// 里的 base_url/other 是旧表单的入口，密钥在即被覆盖）；聚合多行须全行
	// 一致（渠道级字段只有一份，parseAzureKey 内把关）。
	// 特批名单读一次（本渠道类型要用到才真读，空名单零开销）。
	granted := UpstreamGrantSet(ctx, orm)
	if req.Type == typeAzure {
		pure, base, ver, perr := parseAzureKey(key, granted)
		if perr != nil {
			return nil, perr
		}
		key = pure
		reqExtra.BaseURL = base
		reqExtra.Other = ver
	}
	// AWS claude_proxy 形态：每行「密钥,BaseURL」，拆出纯密钥与渠道级 Base
	// URL（白名单三个 AWS 官方地址，同 Azure 三段式的注入模式，地址随密钥
	// 走、模板的不算）。枚举与类型已在 Create() 把关。
	if req.KeyMode == "claude_proxy" {
		pure, base, perr := parseAwsClaudeProxyKey(key, granted)
		if perr != nil {
			return nil, perr
		}
		key = pure
		reqExtra.BaseURL = base
	}
	// 代理在匹配口径下只有共用一行：填一行 = 全部命中共用；留空 = 直连
	// （不走代理）。逐行对应的用法留在老的单模板路径。
	proxyLines := splitProxyLines(req.Proxy)
	if len(proxyLines) > 1 {
		return nil, errf(http.StatusBadRequest, "匹配上号的代理只支持填一行（全部命中共用），留空则直连")
	}
	// 代理行是整次提交的字段：不合规矩在这里就以 400 直答。放进逐命中的定型
	// 里会被包成「全部命中推送失败」的 502——其实一个站点都没碰。
	for _, line := range proxyLines {
		if err := validRelayProxy(line); err != nil {
			return nil, err
		}
	}
	mode := req.Mode
	if mode == "" {
		mode = "single"
	}
	keyCount := 1
	if mode == "multi_to_single" {
		keyCount = len(strings.Split(key, "\n")) // 聚合：多行并成一把多密钥
	}
	// 批次名称按「标识-日期-时间-随机码」生成（主表自己的名字，一次提交
	// 一个）；标识是种子。命中的渠道随后各自再调 PushName——同名规则、
	// 独立的时间与随机码。
	batchLabel := PushName(label)
	// 批次名称随渠道进标签列：new-api 的 tag（带索引）是站点上按批次找
	// 渠道、批量操作渠道的把手。一次提交一枚批次名称，同批命中的每个渠道
	// 带同一枚标签；请求与模板基线里的标签被它覆盖——标签列说的是「这些
	// 渠道来自哪个批次」，比模板口径更近一层。剥请求侧标签的红线不变
	// （withoutOperatorExtra，提交者带不进标签），批次名称是系统生成的
	// 提交级字段，与渠道名同源，不是提交者的额外输入。标签随 extra 冻结
	// 进 spec：站点侧改配置与重推都带着它。
	reqExtra.Tag = batchLabel
	return &matchPrep{
		req:        req,
		label:      label,
		key:        key,
		want:       want,
		disabled:   tdisabled[req.Type],
		groupScope: ModelList(group.Models),
		reqExtra:   reqExtra,
		proxyLines: proxyLines,
		mode:       mode,
		keyCount:   keyCount,
		batchLabel: batchLabel,
		templates:  enabled,
	}, nil
}

// shapeMatches is stage two: 第一遍逐命中定型（含站点可达性），全部完成后
// 才开始推送：定型阶段不碰站点，推出去的渠道才需要补偿。单个命中失败只写
// 自己的 Msg，不影响兄弟命中。
func shapeMatches(ctx context.Context, orm *gorm.DB, prep *matchPrep) ([]matchedHit, []int, []MatchOutcome, error) {
	pools := runtime.Pools()
	hits := make([]matchedHit, 0, len(prep.templates))
	pos := make([]int, 0, len(prep.templates)) // hits[i] 的结果写在 matches[pos[i]]
	matches := make([]MatchOutcome, 0, len(prep.templates))
	for _, tpl := range prep.templates {
		claims := matchClaims(tpl.Models, prep.disabled, prep.groupScope)
		inter := intersectModels(claims, prep.want)
		if inter == "" { // 无交集：既非命中也非失败
			continue
		}
		pos = append(pos, len(matches))
		matches = append(matches, MatchOutcome{TemplateID: tpl.ID, TemplateName: tpl.Name,
			PoolID: tpl.PoolID, Models: inter})
		ch, policy, err := shapeMatched(prep.req, tpl, prep.reqExtra, prep.want, claims)
		if err != nil {
			matches[len(matches)-1].Msg = err.Error()
			continue
		}
		pool := pools.Get(tpl.PoolID)
		if pool == nil || pool.Reason != "" {
			matches[len(matches)-1].Msg = poolDownMsg
			continue
		}
		var takesNew int64
		if err := orm.WithContext(ctx).Model(&models.Pool{}).Where("id = ? AND accept_new = ?", tpl.PoolID, true).Count(&takesNew).Error; err != nil {
			return nil, nil, nil, err
		}
		if takesNew == 0 {
			matches[len(matches)-1].Msg = poolNoNewMsg
			continue
		}
		hits = append(hits, matchedHit{tpl: tpl, ch: ch, policy: policy, pool: pool})
	}
	if len(matches) == 0 {
		return nil, nil, nil, errf(http.StatusBadRequest, "所选模型与该分类的启用模板无交集")
	}
	return hits, pos, matches, nil
}

// pushMatches is stage three: 上号（方案 B）的并行推送。密钥只随请求飞行，
// 逐命中并行推送、逐命中补偿——一个命中失败只回滚它自己，兄弟命中照常落库。
// 每个命中恰好一条渠道（聚合模式整把多密钥并成一条），站点上按 remark 幂等。
// 有界并发：整体 pushMaxParallel、每站点 ≤ pushPerPoolParallel（多命中同
// 站点时排队，不超发）——一次提交扇出 N 个平台时，时延从 Σ命中 降到 ≈最慢
// 命中。spec/名字/出口上下文先串行定型（无共享写），只有 CreateChannel 并行；
// 结果落 results[i] 各自独占一格，汇合后按命中顺序拼装 done/chs。全部命中
// 失败在这里以 502 直答；成功与部分失败交 recordMatches 落库。
func pushMatches(ctx context.Context, orm *gorm.DB, prep *matchPrep, owner Owner, hits []matchedHit, pos []int, matches []MatchOutcome) ([]pushedOne, []NewChannel, []pushedResult, []int, error) {
	// 代理：填一行 = 全部命中共用；留空 = 平台从代理池按最少分配优先分配
	// （全局负载均衡），池子为空则渠道直连（现行为兜底）。每个命中分到的
	// 池代理记在 poolPick（0 = 不是池子分的）：命中没成，计数还回去。
	poolPick := make([]int, len(hits))
	proxyForHit := func(i int) string {
		if len(prep.proxyLines) == 1 {
			return prep.proxyLines[0]
		}
		id, url := assignPoolProxy(ctx, orm)
		poolPick[i] = id
		return url
	}

	// 推送段脱管 ctx：请求断开不影响已飞出的创建（结局由读回确认兜住）。
	ctx = context.WithoutCancel(ctx)
	pools := runtime.Pools()
	prepared := make([]preparedPush, len(hits))
	for i, h := range hits {
		sp := Spec{ChannelInput: h.ch, Mode: prep.mode, ProxySealed: h.tpl.ProxySealed}
		if prep.mode == "multi_to_single" {
			sp.MultiKeyMode = prep.req.MultiKeyMode
		}
		// 出口代理：共用行或池子分配，RPM 随 setting 冻进渠道。
		sp.Extra.Setting = composeSetting(proxyForHit(i), h.policy.rpmLimit, h.policy.rpmRampMinutes)
		raw, err := json.Marshal(sp)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		// 模板出口代理（提交时快照进 spec）：创建请求经它发出；解密失败按
		// 未配置处理，直连的创建请求会自己说话。
		pctx := withTemplateProxy(ctx, sp.ProxySealed)
		chIn := h.ch
		chIn.Name, chIn.Key, chIn.Remark, chIn.Status = PushName(prep.label), prep.key, newRemark(owner.UserID, owner.AdminID), 1
		prepared[i] = preparedPush{chIn: chIn, mode: sp.Mode, mkm: sp.MultiKeyMode, raw: raw,
			name: chIn.Name, remark: chIn.Remark, pctx: pctx}
	}
	// 有界并发由 Fanout 统一：整体 pushMaxParallel、每站点 ≤
	// pushPerPoolParallel（多命中同站点时排队，不超发）。结果落 results[i]
	// 各自独占一格，汇合后按命中顺序拼装 done/chs。
	results := make([]pushedResult, len(hits))
	pushes := syncinfra.NewFanout[int64](pushMaxParallel, pushPerPoolParallel)
	for i, h := range hits {
		// 推送前复核站点现状（定型阶段到并行推送之间，有界并发会拉开
		// 数秒）：被禁/失联的命中转失败，文案与定型阶段同款，不推送。
		pool, blocked := pushablePool(pools, h.tpl.PoolID)
		if blocked != "" {
			results[i] = pushedResult{msg: blocked}
			continue
		}
		pushes.Go(ctx, pool.ID, func() {
			defer func() {
				// 一条命中的推送 panic 只烧掉它自己：渠道服务与 worker 同进程，
				// 裸协程的 panic 会带走整个服务，其余命中与这次提交一起没了。
				if r := recover(); r != nil {
					log.Printf("PANIC nasub create: push hit %s: %v\n%s",
						naslog.KV("pool", pool.ID, "template", h.tpl.ID), r, debug.Stack())
					results[i] = pushedResult{pool: pool, msg: "推送异常，请稍后重试"}
				}
			}()
			results[i] = pushHit(ctx, pool, prepared[i])
		})
	}
	pushes.Wait()
	done := make([]pushedOne, 0, len(hits))
	chs := make([]NewChannel, 0, len(hits))
	for i, h := range hits {
		m := &matches[pos[i]]
		if !results[i].ok {
			m.Msg = results[i].msg
			releasePoolProxy(ctx, orm, poolPick[i]) // 没成的命中：池代理计数还回去
			continue
		}
		m.OK, m.NewAPIID = true, results[i].newapiID
		if results[i].recovered {
			m.Msg = "推送异常（超时/站点错误）后按名读回确认成功"
		}
		done = append(done, pushedOne{pool: results[i].pool, newapiID: results[i].newapiID, pos: pos[i]})
		chs = append(chs, NewChannel{OwnerUserID: owner.UserID, AdminID: owner.AdminID,
			TemplateID: h.tpl.ID, Label: prep.label, Name: prepared[i].name, Spec: prepared[i].raw,
			ModelsUpload: h.ch.Models,
			PoolID:       h.tpl.PoolID, NewAPIID: results[i].newapiID, Remark: prepared[i].remark})
	}
	if len(done) == 0 {
		msgs := make([]string, 0, len(matches))
		for _, m := range matches {
			msgs = append(msgs, m.TemplateName+"："+m.Msg)
		}
		return nil, nil, nil, nil, errf(http.StatusBadGateway, "全部命中推送失败：%s", strings.Join(msgs, "；"))
	}
	return done, chs, results, poolPick, nil
}

// pushHit pushes one hit to its pool and reads its outcome: the site's id
// when it says which channel it made, the by-name read-back when the outcome
// is unknown (see below). One hit, one channel — a failure here is this
// hit's alone; its siblings are pushed by their own units.
func pushHit(ctx context.Context, pool *connection.Pool, p preparedPush) pushedResult {
	newIDs, err := pool.API.CreateChannel(p.pctx, newapi.CreateRequest{Mode: p.mode, MultiKeyMode: p.mkm, Channel: p.chIn})
	if err != nil {
		res := pushedResult{pool: pool, msg: UpstreamErr(err).Error()}
		// 明确拒绝（4xx）= 渠道不可能已建出，直接失败。其余（超时/
		// 5xx/断连）是**未知**——渠道可能已在站点建出（否则成无主
		// 孤儿）：按推送名读回确认，查到 = 按成功处理（取远端 id），
		// 查不到 = 确认失败，读回失败 = 保持未知，回执提示上站点核对。
		if newapi.IsConfirmedRejection(err) {
			return res
		}
		looker, canLook := pool.API.(newapi.NameLookupAPI)
		if !canLook {
			res.msg += "（结果未知，请上站点按名核对）"
			return res
		}
		rid, found, lerr := looker.FindChannelByName(p.pctx, p.name)
		if lerr != nil {
			// 读回失败多为瞬时（列表读超时/限流）：立即重试一次，仍
			// 失败才交「结果未知」——盲删可能删掉活渠道，不删则重复
			// 提交会再建一条，重试是两头代价最小的那一头。
			rid, found, lerr = looker.FindChannelByName(p.pctx, p.name)
		}
		switch {
		case lerr != nil:
			res.msg += "（结果未知，请上站点按名核对）"
		case found:
			res = pushedResult{ok: true, newapiID: rid, recovered: true, pool: pool}
		}
		return res
	}
	if len(newIDs) != 1 {
		return pushedResult{msg: "new-api 响应缺少渠道 id，请稍后重试"}
	}
	return pushedResult{ok: true, newapiID: newIDs[0], pool: pool}
}

// withTemplateProxy routes a call through the template's egress proxy — the
// sealed address snapshotted into the spec at submission: the create of a
// channel and the channel test go the way the channel's traffic will. A
// proxy that cannot be opened or parsed counts as not configured: the call
// goes direct and its own result says what the route is worth.
func withTemplateProxy(ctx context.Context, sealed []byte) context.Context {
	if len(sealed) == 0 || runtime.Box() == nil {
		return ctx
	}
	plain, err := runtime.Box().ChannelKey.Open(ProxyField, sealed)
	if err != nil {
		return ctx
	}
	if pctx, err := newapi.WithProxy(ctx, string(plain)); err == nil {
		return pctx
	}
	return ctx
}

// recordMatches is stage four: 落库与回填。主表一行（提交的配置：分类/模型/
// 模式/RPM/代理/模型映射），命中的渠道挂 supply_id 作子表行；落库失败时
// 站点上的渠道逐一补偿删除（无主孤儿清零），随后按远端 id 回填投放缓存。
func recordMatches(ctx context.Context, orm *gorm.DB, prep *matchPrep, owner Owner, attachTo int, hits []matchedHit, matches []MatchOutcome, done []pushedOne, chs []NewChannel, results []pushedResult, poolPick []int) (CreateResult, error) {
	var proxyLine string
	if len(prep.proxyLines) == 1 {
		proxyLine = prep.proxyLines[0]
	}
	var mmOf struct {
		ModelMapping string `json:"model_mapping"`
	}
	_ = json.Unmarshal(prep.req.Extra, &mmOf) // 非 JSON 已被 ParseExtra 拒过；映射显式落主表列
	supply := models.Supply{OwnerUserId: int(owner.UserID), AdminId: int(owner.AdminID),
		Label: prep.batchLabel, Type: prep.req.Type, GroupID: prep.req.GroupID, Models: strings.Join(prep.want, ","),
		Mode: prep.mode, MultiKeyMode: prep.req.MultiKeyMode, Proxy: proxyLine,
		RpmLimit: prep.req.RpmLimit, RpmRampMinutes: prep.req.RpmRampMinutes,
		ModelMapping: mmOf.ModelMapping,
		Extra:        prep.req.Extra, KeyCount: prep.keyCount, Status: 1}
	if prep.req.RequestId != "" {
		rid := prep.req.RequestId
		supply.RequestId = &rid
	}
	ids, err := func() ([]int, error) {
		if attachTo > 0 {
			// 补齐失败命中：挂回原批次，不新建主表行；新渠道沿批次意图
			//（批次停用时新渠道也落停用意图，批次/渠道不分叉）。
			return attachChannels(ctx, orm, chs, attachTo)
		}
		return createChannels(ctx, orm, chs, &supply)
	}()
	if err != nil {
		// 落库失败：站点上的渠道成了无主孤儿，逐一补偿删除；推成功的命中
		// 一条都没记下，它们的池代理计数也还回（没成的在上面已还）。
		for _, d := range done {
			if derr := d.pool.API.DeleteChannel(ctx, d.newapiID); derr != nil {
				log.Printf("compensate: delete %s after failed record: %v", naslog.KV("pool", d.pool.ID, "site_channel", d.newapiID), derr)
			}
		}
		for i := range hits {
			if results[i].ok {
				releasePoolProxy(ctx, orm, poolPick[i])
			}
		}
		return CreateResult{}, err
	}
	for k := range ids {
		matches[done[k].pos].ChannelID = ids[k]
	}
	// 立刻回填缓存：worker 的定时快照几分钟才跑一趟，没有这份 state_json，
	// 紧跟着的第一次启停会把渠道当成「站点不可读」（t.down）而不推
	// 送。新渠道几乎总在站点列表的最新一页——按远端 id 认领，逐站点处理；
	// 不在页里的按 id 点读兜底。
	pools := runtime.Pools()
	byPool := map[int64][]int{}
	for k, d := range done {
		byPool[d.pool.ID] = append(byPool[d.pool.ID], k)
	}
	for poolID, ks := range byPool {
		newIDs := make([]int, 0, len(ks))
		localIDs := make([]int, 0, len(ks))
		for _, k := range ks {
			newIDs = append(newIDs, done[k].newapiID)
			localIDs = append(localIDs, ids[k])
		}
		backfillFreshCache(ctx, orm, pools.Get(poolID), newIDs, localIDs)
	}
	out := make([]Created, len(ids))
	for i, id := range ids {
		out[i] = Created{ID: id}
	}
	supplyID := attachTo
	if supplyID == 0 {
		supplyID = int(supply.Id)
	}
	return CreateResult{Channels: out, Label: prep.batchLabel, SupplyID: supplyID, Matches: matches}, nil
}

// backfillFreshCache 回填刚推送成功的渠道：按站点最新一页认领远端 id，把
// 读到的行写进投放缓存（state_json）并把渠道快照置为启用——上号落库后
// 调用。最新一页里没有的（推送后站点上又建了上百条，或列表读失败）按 id
// 点读兜底；读失败只留日志：worker 的下一轮快照会补上。
func backfillFreshCache(ctx context.Context, orm *gorm.DB, pool *connection.Pool, newapiIDs, channelIDs []int) {
	if pool == nil || len(newapiIDs) == 0 {
		return
	}
	cs, _, err := pool.API.RecentChannels(ctx, 1)
	if err != nil {
		log.Printf("list freshly pushed channels %s: %v", naslog.KV("pool", pool.ID), err)
	}
	byID := map[int]*newapi.Channel{}
	for i := range cs {
		row := cs[i].Channel
		byID[cs[i].ID] = &row
	}
	cache := map[int]*newapi.Channel{}
	for i, newID := range newapiIDs {
		row := byID[newID]
		if row == nil {
			ch, perr := pool.API.Channel(ctx, newID)
			if perr != nil {
				log.Printf("read back freshly pushed %s: %v", naslog.KV("pool", pool.ID, "site_channel", newID), perr)
				continue
			}
			row = &ch
		}
		cache[newID] = row
		// Models 随首轮回填：上号后 models_synced 与冻结的交集同一起点。
		WriteSnapshot(ctx, orm, channelIDs[i], Snapshot{Status: 1, Models: row.Models})
	}
	if len(cache) > 0 {
		if _, cerr := CacheStates(ctx, orm, pool.ID, cache); cerr != nil {
			log.Printf("cache freshly pushed channels %s: %v", naslog.KV("pool", pool.ID), cerr)
		}
	}
}

// Create validates a submission and records it: the matching path (see
// createMatched) is the only one. The push happens inside the request
// (方案 B): the key exists only in flight — it is never stored — so the pools
// are pushed right here and the rows are recorded created with the remote ids
// they got. The 批次名称 is required: it is the main-table's own name and the
// query key the channel list searches by. The single-template path
// (TemplateID > 0) is retired: it built channels that hang under no 上传主表
// row, and a channel without a batch has no billing or settlement to belong
// to.
func Create(ctx context.Context, orm *gorm.DB, caller int64, allData bool, req CreateRequest) (CreateResult, error) {
	if req.TemplateID != 0 {
		return CreateResult{}, errf(http.StatusBadRequest,
			"单模板上号已下线：请不传 template_id，改按渠道分组匹配上号（group_id）")
	}
	// 提交幂等：同 request_id 的重复提交（双击/网络重试）返回原批次，
	// 不再建出第二份渠道。回放只认「原提交自己的重试」：键落在别人的批次
	// 上、或内容与原提交对不上，都不是重试而是键被复用——表单不重置连贴
	// 下一批曾这样被整批吞掉（返回原批次、站点零推送）。
	if req.RequestId != "" {
		if sup := supplyByRequestID(ctx, orm, req.RequestId); sup != nil {
			if err := replayAllowed(sup, caller, allData, req); err != nil {
				return CreateResult{}, err
			}
			res, err := existingBatchResult(ctx, orm, sup)
			res.Replayed = true
			return res, err
		}
	}
	// 补齐失败命中：批次配置以主表为准（分类/分组/模型/模式/代理等），
	// 密钥来自本次提交；命中渠道挂回原批次，不新建主表行。
	attachTo := 0
	retryLabel := ""
	if req.RetryOfSupply > 0 {
		var sup models.Supply
		if err := orm.WithContext(ctx).First(&sup, "id = ?", req.RetryOfSupply).Error; err != nil {
			return CreateResult{}, errf(http.StatusNotFound, "要补齐的批次不存在")
		}
		if !allData && sup.OwnerUserId != int(caller) {
			return CreateResult{}, errf(http.StatusNotFound, "要补齐的批次不存在")
		}
		attachTo = int(sup.Id)
		retryLabel = sup.Label
		req.Type = sup.Type
		req.GroupID = sup.GroupID
		req.Models = sup.Models
		req.Mode = sup.Mode
		req.MultiKeyMode = sup.MultiKeyMode
		req.RpmLimit = sup.RpmLimit
		req.RpmRampMinutes = sup.RpmRampMinutes
		req.Proxy = sup.Proxy
		req.Extra = sup.Extra
		// 归属沿用原批次。批次是别人的（供应商的批次由管理员代补）才点名
		// 批次主人；批次就是调用者自己的——供应商补自己的批次、管理员补自己
		// 的号——留 0 按「本人」解析。此前一律填批次主人：管理员自己的批次
		// 因此被当成「代某个供应商上号」，而主人不是供应商，补齐根本走不通。
		if req.UserID == 0 && int64(sup.OwnerUserId) != caller {
			req.UserID = int64(sup.OwnerUserId)
		}
	}
	var label string
	var err error
	if attachTo > 0 && strings.TrimSpace(req.Label) == "" {
		// 补齐不重述标识：挂回原批次名，渠道家族保持一个可查询单元
		label = retryLabel
	} else {
		label, err = validLabel(req.Label)
		if err != nil {
			return CreateResult{}, err
		}
	}
	key := CleanKey(req.Key)
	if key == "" || len(key) > maxKeyBytes {
		return CreateResult{}, errf(http.StatusBadRequest, "密钥不能为空且不超过 64KB")
	}
	if err := checkMode(req, key); err != nil {
		return CreateResult{}, err
	}
	// AWS 的密钥形态（配置区胶囊二选一）：非法值或挂在非 AWS 类型上一律
	// 400（在分类/分组检查之前——请求形状问题不依赖库内状态）。
	if req.KeyMode != "" {
		if req.Type != typeAWS {
			return CreateResult{}, errf(http.StatusBadRequest, "key_mode 仅 AWS 渠道支持")
		}
		if req.KeyMode != "bedrock" && req.KeyMode != "claude_proxy" {
			return CreateResult{}, errf(http.StatusBadRequest, "key_mode 只能为 bedrock 或 claude_proxy")
		}
	}
	owner, err := resolveOwner(ctx, orm, caller, allData, req.UserID)
	if err != nil {
		return CreateResult{}, err
	}
	return createMatched(ctx, orm, req, label, key, owner, attachTo)
}

// supplyByRequestID answers the batch a previous submission with the same
// idempotency key created, nil when none (or the key is unset).
func supplyByRequestID(ctx context.Context, orm *gorm.DB, requestID string) *models.Supply {
	if requestID == "" {
		return nil
	}
	var sup models.Supply
	if err := orm.WithContext(ctx).First(&sup, "request_id = ?", requestID).Error; err != nil {
		return nil
	}
	return &sup
}

// replayAllowed decides whether a submission carrying an existing request_id
// is that batch's own retry. The batch must be in the caller's reach — its
// owner, or for an admin the chain they created (AdminId) — answered 404-
// shaped otherwise, confirming nothing about scope. What is asked must then
// be the same submission: 分类/分组/模型/模式/代理/RPM/附加配置/标识/密钥条数
// all equal to what the batch row froze. The key itself takes no part (方案 B
// stores no key and nothing derived from it), which is why a same-form second
// batch is told apart by the client's key rotation, not here; anything else
// that differs is a reused request_id, and answering with someone else's batch
// would be wrong twice.
func replayAllowed(sup *models.Supply, caller int64, allData bool, req CreateRequest) error {
	if !allData && int64(sup.OwnerUserId) != caller && int64(sup.AdminId) != caller {
		return errf(http.StatusNotFound, "要重试的提交不存在")
	}
	if !sameSubmission(sup, req) {
		return errf(http.StatusConflict, "该提交标识已被另一次内容不同的提交使用，请重新生成后再提交")
	}
	return nil
}

// sameSubmission reports whether req is the submission sup recorded, read the
// way createMatched writes the batch row (mode defaulted, models joined,
// one proxy line, key count by mode, extra normalized).
func sameSubmission(sup *models.Supply, req CreateRequest) bool {
	mode := req.Mode
	if mode == "" {
		mode = "single"
	}
	keyCount := 1
	if mode == "multi_to_single" {
		keyCount = len(strings.Split(CleanKey(req.Key), "\n"))
	}
	proxy := ""
	if lines := splitProxyLines(req.Proxy); len(lines) == 1 {
		proxy = lines[0]
	}
	stored, err := newapi.ParseExtra(sup.Extra)
	if err != nil {
		return false
	}
	sent, err := newapi.ParseExtra(req.Extra)
	if err != nil {
		return false
	}
	// Extra 带指针字段（auto_ban），结构体不能直接 ==：按规范化后的 JSON 比值。
	a, aerr := json.Marshal(stored)
	b, berr := json.Marshal(sent)
	return aerr == nil && berr == nil && string(a) == string(b) &&
		sup.Type == req.Type && sup.GroupID == req.GroupID &&
		sup.Models == strings.Join(ModelList(req.Models), ",") &&
		sup.Mode == mode && sup.MultiKeyMode == req.MultiKeyMode &&
		sup.Proxy == proxy && sup.RpmLimit == req.RpmLimit && sup.RpmRampMinutes == req.RpmRampMinutes &&
		sup.KeyCount == keyCount &&
		strings.HasPrefix(sup.Label, strings.TrimSpace(req.Label)+"-")
}

// existingBatchResult rebuilds a CreateResult for an idempotent replay: the
// original batch and its channel ids — matches are not reconstructable (the
// per-template receipts rode the first response only).
func existingBatchResult(ctx context.Context, orm *gorm.DB, sup *models.Supply) (CreateResult, error) {
	var ids []int
	if err := orm.WithContext(ctx).Model(&models.Channel{}).
		Where("supply_id = ? AND deleted_at = 0", sup.Id).Order("id").Pluck("id", &ids).Error; err != nil {
		return CreateResult{}, err
	}
	out := make([]Created, len(ids))
	for i, id := range ids {
		out[i] = Created{ID: id}
	}
	return CreateResult{Channels: out, Label: sup.Label, SupplyID: int(sup.Id)}, nil
}
