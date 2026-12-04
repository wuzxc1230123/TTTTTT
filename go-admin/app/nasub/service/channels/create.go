package channels

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
)

const (
	maxKeyBytes = 64 << 10
	typeCodex   = 57
	typeAzure   = 3
	typeVertex  = 41
)

// CreateRequest is the body of a channel submission; anything else in it is
// ignored. UserID counts for admins only (a key on behalf of one of their
// suppliers). The channel always uses its template's base URL — BaseURL in a
// submission is ignored for every caller (an address the operator did not
// choose is an attack surface). Label is the supplier-chosen 标识 the pushed
// name is generated from; the name itself is no longer the caller's. Extra
// holds the new-api fields the type needs — Azure's default API version
// (other) and Vertex AI's key format / project id (settings) and deployment
// region (other) — validated by ParseExtra.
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
}

func errf(status int, format string, args ...any) error {
	return &connection.Error{Status: status, Msg: fmt.Sprintf(format, args...)}
}

// UpdateRequest is the body of a 批次修改 (supply edit): the same form a
// matching submission takes — 分类/分组/模型是主键，密钥模式与中继随表单。
// 提交后按所选分组的启用模板重跑交集匹配，子表渠道三态同步：仍匹配的原位
// 改（新配置随推送下发），不再匹配的停用（意图先行，worker 收敛远端），新
// 命中的新建并同步推送。Key 可选（密钥不落库）：留空保持各站点现有密钥——
// 但新增渠道必须有密钥（随请求飞行），改密钥模式也必须连同新密钥。
type UpdateRequest struct {
	Type           int             `json:"type"`
	Label          string          `json:"label"`
	GroupID        int             `json:"group_id"`
	Models         string          `json:"models"`
	Mode           string          `json:"mode"`
	MultiKeyMode   string          `json:"multi_key_mode"`
	Key            string          `json:"key"`
	Proxy          string          `json:"proxy"`
	RpmLimit       int             `json:"rpm_limit"`
	RpmRampMinutes int             `json:"rpm_ramp_minutes"`
	Extra          json.RawMessage `json:"extra"`
}

// asCreate widens the edit body into the submission shape the shared helpers
// take（shapeMatched / relayPolicyOf / checkMode 与上号同一把尺子，两条入口
// 不能漂移）。
func (u UpdateRequest) asCreate() CreateRequest {
	return CreateRequest{Type: u.Type, Label: u.Label, Proxy: u.Proxy, RpmLimit: u.RpmLimit,
		RpmRampMinutes: u.RpmRampMinutes, Key: u.Key, Mode: u.Mode, MultiKeyMode: u.MultiKeyMode,
		Models: u.Models, GroupID: u.GroupID, Extra: u.Extra}
}

// validLabel trims and checks a channel 标识: 1-40 characters, no control
// characters. Empty is allowed — Create fills it with an auto- label, so a
// supplier never has to invent one (the batch shares it, which makes it the
// batch key in the grouped view). The pushed name appends 21 more (17-digit
// timestamp + 4 random), well inside new-api's 128.
func validLabel(label string) (string, error) {
	label = strings.TrimSpace(label)
	if label == "" {
		return "", nil
	}
	n := utf8.RuneCountInString(label)
	if n > 40 || !utf8.ValidString(label) || strings.ContainsFunc(label, unicode.IsControl) {
		return "", errf(http.StatusBadRequest, "渠道标识须为 1–40 个字符且不含控制字符")
	}
	return label, nil
}

// autoLabel replaces a blank 标识: auto-YYYYMMDD-HHMMSS-xxxx. The four random
// chars (PushName's alphabet) keep two submissions in the same second apart;
// the pushed name stays unique regardless, so no uniqueness is claimed here.
func autoLabel() string {
	now := time.Now()
	suffix := make([]byte, 4)
	for i := range suffix {
		n, _ := rand.Int(rand.Reader, big.NewInt(int64(len(nameAlphabet))))
		suffix[i] = nameAlphabet[n.Int64()]
	}
	return fmt.Sprintf("auto-%s-%s", now.Format("20060102-150405"), string(suffix))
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

// templatesOfGroup keeps a type's enabled templates of one 渠道分组 only —
// 分组限定匹配：跨组的模板即使模型有交集也不命中（分组是一次提交的分流
// 边界：结算折扣与模型范围按组计）。
func templatesOfGroup(tpls []Template, groupID int) []Template {
	return slices.DeleteFunc(slices.Clone(tpls), func(t Template) bool { return t.GroupID != groupID })
}

// assignPoolProxy 提交留空代理时的分配器：按「最少分配优先」（平手随机）
// 从可用代理里挑一台并原子 +1 计数——全局负载均衡的保证：任何时刻各代理
// 的 assigned_count 差 ≤1，与提交是否并发无关。池子空/查询失败返回 ""
// （渠道直连，现行为兜底）。
func assignPoolProxy(ctx context.Context, orm *gorm.DB) string {
	var pick models.ProxyPoolItem
	err := orm.WithContext(ctx).
		Where("status = 1 AND deleted_at = 0").
		Order("assigned_count ASC, RAND()").
		First(&pick).Error
	if err != nil {
		return "" // 池子空或查询失败：渠道直连
	}
	res := orm.WithContext(ctx).Model(&models.ProxyPoolItem{}).
		Where("id = ?", pick.Id).
		UpdateColumn("assigned_count", gorm.Expr("assigned_count + 1"))
	if res.Error != nil {
		logf("proxy pool assign: %v", res.Error)
	}
	return pick.URL()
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
// relay dials. Credentials are allowed: the proxy is the supplier's own
// infrastructure, and it is echoed back only to that supplier.
func validRelayProxy(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || !slices.Contains([]string{"http", "https", "socks5", "socks5h"}, u.Scheme) {
		return errf(http.StatusBadRequest, "代理只支持 http/https/socks5/socks5h 地址，如 socks5://user:pass@host:1080")
	}
	return nil
}

// composeSetting builds the channel's new-api `setting` JSON — the relay
// egress proxy and RPM protection, keys matching new-api's ChannelSettings
// dto. Empty when nothing is configured, so Extra.Setting stays omitted.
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
//     template when the caller left it out);
//   - Azure's endpoint is channel-level (extra.base_url, required); every
//     other type's address stays template-governed, so a base_url there is
//     refused (SSRF: no pointing channels at hosts the operator did not
//     choose) — changing it goes through template editing;
//   - Vertex's region is wrapped into the JSON object new-api demands.
func extraRules(channelType int, extra newapi.Extra, tplBase string) (extraOutcome, error) {
	if extra.MissingOther(channelType) {
		return extraOutcome{}, errf(http.StatusBadRequest, "该渠道类型需要填写版本/区域等配置（extra.other）")
	}
	base := tplBase
	if channelType == typeAzure {
		base = strings.TrimSpace(extra.BaseURL)
		if base == "" {
			return extraOutcome{}, errf(http.StatusBadRequest, "Azure 渠道需要填写资源地址（extra.base_url）")
		}
	} else if strings.TrimSpace(extra.BaseURL) != "" {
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
		return Owner{UserID: caller, AdminID: admin}, nil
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
// hit template), the 标识 they share (the submitted one or the generated
// auto-…), its 上传主表 row and the per-template outcomes (Matches): one
// channel per hit, the intersection as its models.
type CreateResult struct {
	Channels []Created
	Label    string
	SupplyID int // 上传主表 (nasub_supply) 行
	Matches  []MatchOutcome
}

// MatchOutcome is one template a matching submission hit: the intersection
// pushed as the channel's models and where the channel landed — or why this
// template failed while its siblings went through. Action marks what the
// 批次修改 (UpdateSupply) did with this template: "add"（新命中，渠道新建）
// or "update"（仍匹配，渠道原位改）——上号回执不带它。
type MatchOutcome struct {
	TemplateID   int64  `json:"template_id"`
	TemplateName string `json:"template_name"`
	PoolID       int64  `json:"pool_id"`
	Models       string `json:"models"`
	OK           bool   `json:"ok"`
	Action       string `json:"action,omitempty"`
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
// the channel's models. A shape error fails this template only; its
// siblings go on.
func shapeMatched(req CreateRequest, tpl Template, reqExtra newapi.Extra, want []string) (newapi.ChannelInput, relayPolicy, error) {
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
	base, err := extraRules(tpl.ChannelType, extra, tpl.BaseURL)
	if err != nil {
		return newapi.ChannelInput{}, policy, err
	}
	models := intersectModels(tpl.Models, want)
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
func createMatched(ctx context.Context, orm *gorm.DB, req CreateRequest, label, key string, owner Owner) (CreateResult, error) {
	if err := checkMatchMode(req); err != nil {
		return CreateResult{}, err
	}
	want := ModelList(req.Models)
	if len(want) == 0 {
		return CreateResult{}, errf(http.StatusBadRequest, "至少选择一个模型")
	}
	enabled, err := EnabledTemplates(ctx, orm, req.Type)
	if err != nil {
		return CreateResult{}, err
	}
	if len(enabled) == 0 {
		return CreateResult{}, errf(http.StatusBadRequest, "该分类未开放")
	}
	// 分组限定（上传表单「分类→分组→模型」级联的落点）：只匹配所选渠道
	// 分组的启用模板——同一分组的模板共享运营口径（结算折扣/模型范围），
	// 跨组的模板即使模型有交集也不命中。分组必选、须属于该分类且启用。
	if req.GroupID <= 0 {
		return CreateResult{}, errf(http.StatusBadRequest, "请选择渠道分组")
	}
	var group models.ChannelGroup
	if err := orm.WithContext(ctx).First(&group, "id = ? AND enabled = ?", req.GroupID, true).Error; err != nil {
		return CreateResult{}, errf(http.StatusBadRequest, "所选渠道分组不存在或已停用，请重新选择")
	}
	if group.ChannelType != req.Type {
		return CreateResult{}, errf(http.StatusBadRequest, "渠道分组 %s 不属于所选分类，请重新选择", group.Name)
	}
	enabled = templatesOfGroup(enabled, req.GroupID)
	if len(enabled) == 0 {
		return CreateResult{}, errf(http.StatusBadRequest, "渠道分组 %s 下没有启用的模板，请联系管理员", group.Name)
	}
	reqExtra, err := newapi.ParseExtra(req.Extra)
	if err != nil {
		return CreateResult{}, errf(http.StatusBadRequest, "%s", err) // 客户端的 extra 问题，按 400 报
	}
	if reqExtra.Setting != "" {
		return CreateResult{}, errf(http.StatusBadRequest, "出口代理与 RPM 保护请用上号表单的专用字段（proxy / rpm），不接受 extra.setting")
	}
	// 代理在匹配口径下只有共用一行：填一行 = 全部命中共用；留空 = 直连
	// （不走代理）。逐行对应的用法留在老的单模板路径。
	proxyLines := splitProxyLines(req.Proxy)
	if len(proxyLines) > 1 {
		return CreateResult{}, errf(http.StatusBadRequest, "匹配上号的代理只支持填一行（全部命中共用），留空则直连")
	}
	mode := req.Mode
	if mode == "" {
		mode = "single"
	}
	keyCount := 1
	if mode == "multi_to_single" {
		keyCount = len(strings.Split(key, "\n")) // 聚合：多行并成一把多密钥
	}

	// 第一遍逐命中定型（含站点可达性），全部完成后才开始推送：定型阶段
	// 不碰站点，推出去的渠道才需要补偿。
	pools := runtime.Pools()
	type hit struct {
		tpl    Template
		ch     newapi.ChannelInput
		policy relayPolicy
		pool   *connection.Pool
	}
	hits := make([]hit, 0, len(enabled))
	pos := make([]int, 0, len(enabled)) // hits[i] 的结果写在 matches[pos[i]]
	matches := make([]MatchOutcome, 0, len(enabled))
	for _, tpl := range enabled {
		inter := intersectModels(tpl.Models, want)
		if inter == "" { // 无交集：既非命中也非失败
			continue
		}
		pos = append(pos, len(matches))
		matches = append(matches, MatchOutcome{TemplateID: tpl.ID, TemplateName: tpl.Name,
			PoolID: tpl.PoolID, Models: inter})
		ch, policy, err := shapeMatched(req, tpl, reqExtra, want)
		if err != nil {
			matches[len(matches)-1].Msg = err.Error()
			continue
		}
		pool := pools.Get(tpl.PoolID)
		if pool == nil || pool.Reason != "" {
			matches[len(matches)-1].Msg = "站点暂时不可用，请稍后再试"
			continue
		}
		var takesNew int64
		if err := orm.WithContext(ctx).Model(&models.Pool{}).Where("id = ? AND accept_new = ?", tpl.PoolID, true).Count(&takesNew).Error; err != nil {
			return CreateResult{}, err
		}
		if takesNew == 0 {
			matches[len(matches)-1].Msg = "该模板的站点已停止接收新渠道，请联系管理员"
			continue
		}
		hits = append(hits, hit{tpl: tpl, ch: ch, policy: policy, pool: pool})
	}
	if len(matches) == 0 {
		return CreateResult{}, errf(http.StatusBadRequest, "所选模型与该分类的启用模板无交集")
	}
	// 代理：填一行 = 全部命中共用；留空 = 平台从代理池按最少分配优先分配
	// （全局负载均衡），池子为空则渠道直连（现行为兜底）。
	proxyForHit := func(i int) string {
		if len(proxyLines) == 1 {
			return proxyLines[0]
		}
		return assignPoolProxy(ctx, orm)
	}

	// 上号（方案 B）：密钥只随请求飞行，逐命中并行推送、逐命中补偿——一个
	// 命中失败只回滚它自己，兄弟命中照常落库。每个命中恰好一条渠道（聚合
	// 模式整把多密钥并成一条），站点上按 remark 幂等。有界并发：整体
	// pushMaxParallel、每站点 ≤ pushPerPoolParallel（多命中同站点时排队，
	// 不超发）——一次提交扇出 N 个平台时，时延从 Σ命中 降到 ≈最慢命中。
	// spec/名字/出口上下文先串行定型（无共享写），只有 CreateChannel 并行；
	// 结果落 results[i] 各自独占一格，汇合后按命中顺序拼装 done/chs。
	ctx = context.WithoutCancel(ctx)
	type pushedOne struct {
		pool     *connection.Pool
		newapiID int
		pos      int
	}
	const pushMaxParallel, pushPerPoolParallel = 4, 2
	type preparedPush struct {
		chIn   newapi.ChannelInput
		mode   string
		mkm    string
		raw    []byte
		name   string
		remark string
		pctx   context.Context
	}
	prepared := make([]preparedPush, len(hits))
	poolSlots := map[int64]chan struct{}{}
	for i, h := range hits {
		sp := Spec{ChannelInput: h.ch, Mode: mode, ProxySealed: h.tpl.ProxySealed}
		if mode == "multi_to_single" {
			sp.MultiKeyMode = req.MultiKeyMode
		}
		// 出口代理：共用行或池子分配，RPM 随 setting 冻进渠道。
		sp.Extra.Setting = composeSetting(proxyForHit(i), h.policy.rpmLimit, h.policy.rpmRampMinutes)
		raw, err := json.Marshal(sp)
		if err != nil {
			return CreateResult{}, err
		}
		// 模板出口代理（提交时快照进 spec）：创建请求经它发出；解密失败按
		// 未配置处理，直连的创建请求会自己说话。
		pctx := ctx
		if len(sp.ProxySealed) > 0 && runtime.Box() != nil {
			if plain, perr := runtime.Box().ChannelKey.Open(ProxyField, sp.ProxySealed); perr == nil {
				if wctx, werr := newapi.WithProxy(ctx, string(plain)); werr == nil {
					pctx = wctx
				}
			}
		}
		chIn := h.ch
		chIn.Name, chIn.Key, chIn.Remark, chIn.Status = PushName(label), key, newRemark(owner.UserID, owner.AdminID), 1
		prepared[i] = preparedPush{chIn: chIn, mode: sp.Mode, mkm: sp.MultiKeyMode, raw: raw,
			name: chIn.Name, remark: chIn.Remark, pctx: pctx}
		if _, ok := poolSlots[h.pool.ID]; !ok {
			poolSlots[h.pool.ID] = make(chan struct{}, pushPerPoolParallel)
		}
	}
	type pushedResult struct {
		ok       bool
		newapiID int
		msg      string
	}
	results := make([]pushedResult, len(hits))
	var wg sync.WaitGroup
	for i, h := range hits {
		wg.Add(1)
		go func(i int, h hit, p preparedPush) {
			defer wg.Done()
			slot := poolSlots[h.pool.ID]
			slot <- struct{}{}
			defer func() { <-slot }()
			newIDs, err := h.pool.API.CreateChannel(p.pctx, newapi.CreateRequest{Mode: p.mode, MultiKeyMode: p.mkm, Channel: p.chIn})
			if err != nil {
				results[i] = pushedResult{msg: UpstreamErr(err).Error()}
				return
			}
			if len(newIDs) != 1 {
				results[i] = pushedResult{msg: "new-api 响应缺少渠道 id，请稍后重试"}
				return
			}
			results[i] = pushedResult{ok: true, newapiID: newIDs[0]}
		}(i, h, prepared[i])
	}
	wg.Wait()
	done := make([]pushedOne, 0, len(hits))
	chs := make([]NewChannel, 0, len(hits))
	for i, h := range hits {
		m := &matches[pos[i]]
		if !results[i].ok {
			m.Msg = results[i].msg
			continue
		}
		m.OK, m.NewAPIID = true, results[i].newapiID
		done = append(done, pushedOne{pool: h.pool, newapiID: results[i].newapiID, pos: pos[i]})
		chs = append(chs, NewChannel{OwnerUserID: owner.UserID, AdminID: owner.AdminID,
			TemplateID: h.tpl.ID, Label: label, Name: prepared[i].name, Spec: prepared[i].raw,
			PoolID: h.tpl.PoolID, NewAPIID: results[i].newapiID, Remark: prepared[i].remark})
	}
	if len(done) == 0 {
		msgs := make([]string, 0, len(matches))
		for _, m := range matches {
			msgs = append(msgs, m.TemplateName+"："+m.Msg)
		}
		return CreateResult{}, errf(http.StatusBadGateway, "全部命中推送失败：%s", strings.Join(msgs, "；"))
	}

	// 落库：主表一行（提交的配置：分类/模型/模式/RPM/代理/模型映射），命中
	// 的渠道挂 supply_id 作子表行。
	var proxyLine string
	if len(proxyLines) == 1 {
		proxyLine = proxyLines[0]
	}
	var mmOf struct {
		ModelMapping string `json:"model_mapping"`
	}
	_ = json.Unmarshal(req.Extra, &mmOf) // 非 JSON 已被 ParseExtra 拒过；映射显式落主表列
	supply := models.Supply{OwnerUserId: int(owner.UserID), AdminId: int(owner.AdminID),
		Label: label, Type: req.Type, GroupID: req.GroupID, Models: strings.Join(want, ","),
		Mode: mode, MultiKeyMode: req.MultiKeyMode, Proxy: proxyLine,
		RpmLimit: req.RpmLimit, RpmRampMinutes: req.RpmRampMinutes,
		ModelMapping: mmOf.ModelMapping,
		Extra:        req.Extra, KeyCount: keyCount, Status: 1}
	ids, err := createChannels(ctx, orm, chs, &supply)
	if err != nil {
		// 落库失败：站点上的渠道成了无主孤儿，逐一补偿删除。
		for _, d := range done {
			if derr := d.pool.API.DeleteChannel(ctx, d.newapiID); derr != nil {
				log.Printf("compensate: delete new-api channel %d after failed record: %v", d.newapiID, derr)
			}
		}
		return CreateResult{}, err
	}
	for k := range ids {
		matches[done[k].pos].ChannelID = ids[k]
	}
	// 立刻回填缓存：worker 的定时快照几分钟才跑一趟，没有这份 state_json，
	// 紧跟着的第一次修改/启停会把渠道当成「站点不可读」（t.down）而不推
	// 送。新渠道必在站点列表的最新一页——按远端 id 认领，逐站点处理。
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
	return CreateResult{Channels: out, Label: label, SupplyID: int(supply.Id), Matches: matches}, nil
}

// backfillFreshCache 回填刚推送成功的渠道：按站点最新一页认领远端 id，把
// 读到的行写进投放缓存（state_json）并把渠道快照置为启用——上号与批次修改
// 的新增共用。读失败只留日志：worker 的下一轮快照会补上。
func backfillFreshCache(ctx context.Context, orm *gorm.DB, pool *connection.Pool, newapiIDs, channelIDs []int) {
	if pool == nil || len(newapiIDs) == 0 {
		return
	}
	cs, _, err := pool.API.RecentChannels(ctx, 1)
	if err != nil {
		log.Printf("read back freshly pushed channels of pool %d: %v", pool.ID, err)
		return
	}
	byID := map[int]*newapi.Channel{}
	for i := range cs {
		row := cs[i].Channel
		byID[cs[i].ID] = &row
	}
	cache := map[int]*newapi.Channel{}
	for i, newID := range newapiIDs {
		if row := byID[newID]; row != nil {
			cache[newID] = row
			WriteSnapshot(ctx, orm, channelIDs[i], Snapshot{Status: 1})
		}
	}
	if len(cache) > 0 {
		if cerr := CacheStates(ctx, orm, pool.ID, cache); cerr != nil {
			log.Printf("cache freshly pushed channels of pool %d: %v", pool.ID, cerr)
		}
	}
}

// Create validates a submission and records it: the matching path (see
// createMatched) is the only one. The push happens inside the request
// (方案 B): the key exists only in flight — it is never stored — so the pools
// are pushed right here and the rows are recorded created with the remote ids
// they got. A blank 标识 becomes an auto- label shared by the whole
// submission. The single-template path (TemplateID > 0) is retired: it built
// channels that hang under no 上传主表 row, and a channel without a batch has
// no billing or settlement to belong to.
func Create(ctx context.Context, orm *gorm.DB, caller int64, allData bool, req CreateRequest) (CreateResult, error) {
	if req.TemplateID != 0 {
		return CreateResult{}, errf(http.StatusBadRequest,
			"单模板上号已下线：请不传 template_id，改按渠道分组匹配上号（group_id）")
	}
	label, err := validLabel(req.Label)
	if err != nil {
		return CreateResult{}, err
	}
	if label == "" {
		label = autoLabel()
	}
	key := CleanKey(req.Key)
	if key == "" || len(key) > maxKeyBytes {
		return CreateResult{}, errf(http.StatusBadRequest, "密钥不能为空且不超过 64KB")
	}
	if err := checkMode(req, key); err != nil {
		return CreateResult{}, err
	}
	owner, err := resolveOwner(ctx, orm, caller, allData, req.UserID)
	if err != nil {
		return CreateResult{}, err
	}
	return createMatched(ctx, orm, req, label, key, owner)
}

var _ = gorm.ErrRecordNotFound
var _ = models.Channel{}
