package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	mrand "math/rand"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	plog "github.com/go-admin-team/go-admin-core/v2/logger"
	"github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"gorm.io/gorm"

	"go-admin/app/nasub/dbx"
	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/dto"
	"go-admin/app/nasub/service/secret"
	"go-admin/app/nasub/service/syncinfra"
)

// keys.go —— 上传密钥（供应商工作台「上传密钥」页）。一次提交 = 一个标签
// + N 把密钥；推送面在提交那一刻展开：每把密钥 × 每条「启用站点 × 启用
// 规则 × 有可推模型」一行渠道任务（nasub_supply_key_channel），落库即排队，
// 推送由 keys_push 的 worker 异步完成——本服务只管受理与回执。
//
// 启用的三方过滤都在这里收口：站点 enabled、规则 enabled、模型 = 规则明细
// 启用行 ∩ 分类目录启用名单（明细为空 = 面值推送整张目录；明细只管折扣与
// 停推，EffectiveRate 的面值兜底同源）。分组与分流不来自上传人——分组是
// 规则的上游分组，分流是规则的聚批阈值，上传人只给标签（可空，自动生成）
// 与密钥。

// nameAlphabet 是推送名随机段（rand6）与空标签随机前缀（rand4）的字母表：
// 去掉 i/l/o/0/1 的易混字符，32 个。
const nameAlphabet = "abcdefghjkmnpqrstuvwxyz23456789"

// Keys 上传密钥（工作台路由组，WorkbenchGuard 在路由层挡无档案账号）。
type Keys struct {
	service.Service
	// kicker 覆写分流计数/触发端口（测试注入桩；nil = runtime.Queue 的
	// Redis 队列，未配 Redis 时其 nil 接收者方法全部安全退位走 sweep）
	kicker syncinfra.PushKicker
}

// pushKicker 取分流计数/触发端口：测试注入优先，缺省走进程级 Redis 队列
// （未配 Redis 返回 nil 接口——直接跳过计数循环，避免类型化 nil 接口绕过
// 调用方的 nil 判断）。
func (e *Keys) pushKicker() syncinfra.PushKicker {
	if e.kicker != nil {
		return e.kicker
	}
	if q := runtime.Queue(); q != nil {
		return q
	}
	return nil
}

// UploadOptions 上号选项：上传页的分类候选——只有「启用站点 × 启用规则 ×
// 有可推模型 × 有类型码」的分类（供应商在这里只能看到接得了单的分类，
// 不是管理目录），groups/models 是命中并集（分组胶囊与模型范围的候选源，
// 只能从启用站点启用的渠道里选的口径由这份数据本身保证）。逻辑复用
// ChannelTypes.UploadList，这里只是把它从管理面搬到工作台面并收窄成
// 上传页需要的形状。
func (e *Keys) UploadOptions(ctx context.Context, list *[]dto.SupplyKeyUploadOption) error {
	ct := ChannelTypes{Service: e.Service}
	views := make([]dto.ChannelTypeView, 0)
	if err := ct.UploadList(ctx, &views); err != nil {
		return err
	}
	out := make([]dto.SupplyKeyUploadOption, 0, len(views))
	for _, v := range views {
		out = append(out, dto.SupplyKeyUploadOption{
			Value: v.Value, Name: v.Name,
			Groups: v.Groups, Models: v.Models,
		})
	}
	*list = out
	return nil
}

// Create 受理一次上传：校验分类（启用）→ 解析密钥 → 匹配启用站点规则 →
// 单事务落密钥主表与渠道子表 → 提交后尽力投递推送 kick。回执只说「排了
// 哪些任务」，渠道在各站点陆续建成是 worker 的事。
func (e *Keys) Create(ctx context.Context, callerId int, req dto.SupplyKeyCreateReq) (*dto.SupplyKeyCreateResult, error) {
	// ---- 1. 分类：启用目录 ----
	var ct models.ChannelType
	if err := e.Orm.WithContext(ctx).Where("value = ?", strings.TrimSpace(req.ChannelType)).
		First(&ct).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, verrf("渠道分类不存在或已停用")
		}
		e.Log.Errorf("nasub supply key catalog: %s", err)
		return nil, err
	}
	if !ct.Enabled {
		return nil, verrf("渠道分类不存在或已停用")
	}

	// ---- 2. 标签：留空自动生成（PushName 口径）----
	label, err := validSubmitLabel(req.Label)
	if err != nil {
		return nil, err
	}

	// ---- 3. 密钥解析 ----
	keys, err := parseSubmitKeys(req.Mode, ct.Value, req.Key)
	if err != nil {
		return nil, err
	}

	// ---- 4. 幂等：同 SubmitId 已受理过 = 回放，不重复建行 ----
	submitId := strings.TrimSpace(req.RequestID)
	if len(submitId) > 64 {
		return nil, verrf("幂等键过长（最多 64 个字符）")
	}
	if submitId == "" {
		// 没带幂等键的提交也必须有行键（(submit_id, line_no) 唯一索引的
		// 一半）——服务端补一个随机键，等效于放弃回放保护。
		submitId = "svr-" + randHex(12)
	}
	if res, ok, err := e.replay(ctx, submitId); err != nil {
		return nil, err
	} else if ok {
		return res, nil
	}

	// ---- 5. 匹配：启用站点 × 启用规则 × 可推模型 ----
	matches, skipped, err := e.matchRules(ctx, ct.Value, len(keys))
	if err != nil {
		return nil, err
	}

	if req.Tpm < 0 || req.Tpm > models.SupplyKeyTpmMax ||
		req.Rpm < 0 || req.Rpm > models.SupplyKeyRpmMax ||
		utf8.RuneCountInString(req.Remark) > models.SupplyKeyRemarkMax {
		return nil, verrf("高级选项超出允许范围")
	}
	// 部署地区：仅 Vertex 分类接受；纯区域字符串原样冻结，JSON 形态须是
	// 「区域名 → 区域」的对象（值全为字符串）。
	region := strings.TrimSpace(req.Region)
	if region == "" && isVertexCategory(ct.Value) {
		region = "global"
	}
	if region != "" {
		if !isVertexCategory(ct.Value) {
			return nil, verrf("该分类不支持部署地区")
		}
		if len(region) > models.SupplyKeyRegionMax {
			return nil, verrf("部署地区配置过长")
		}
		if strings.HasPrefix(region, "{") {
			var m map[string]string
			var values map[string]interface{}
			if err := json.Unmarshal([]byte(region), &values); err != nil {
				return nil, verrf("部署地区 JSON 格式不正确")
			}
			m = map[string]string{"default": "global"}
			for k, v := range values {
				name, ok := v.(string)
				if !ok || strings.TrimSpace(name) == "" {
					return nil, verrf("部署地区 JSON 的值须为区域字符串（%s）", k)
				}
				m[k] = strings.TrimSpace(name)
			}
			raw, _ := json.Marshal(m)
			region = string(raw)
			if len(region) > models.SupplyKeyRegionMax {
				return nil, verrf("部署地区配置过长")
			}
		}
	}
	// 渠道外呼代理：textarea 多行口径（对齐 tokenrio 上传页）——填 1 行 =
	// 所有密钥共用；填多行 = 与密钥逐行对应（行数须与密钥一致）；留空 =
	// 全部不带（站点默认直连）。每行是 http(s):// 或 socks5(h)://host[:port]
	// （可含账号密码）——站点侧对 setting.proxy 严格校验，这里同口径先拦
	// （行格式文案与站点页同串，错误码反查共享 site.proxy_invalid）。
	proxyLines := make([]string, 0, len(keys))
	for _, line := range strings.Split(req.Proxy, "\n") {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		u, perr := url.Parse(line)
		if perr != nil || u.Host == "" ||
			(u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "socks5" && u.Scheme != "socks5h") {
			return nil, verrf("代理地址须为 http(s):// 或 socks5(h)://host[:port]（可含账号密码）")
		}
		if len(line) > models.SupplyKeyProxyMax {
			return nil, verrf("代理地址过长")
		}
		proxyLines = append(proxyLines, line)
	}
	switch {
	case len(proxyLines) == 0 || len(proxyLines) == 1:
	case len(proxyLines) == len(keys):
	default:
		return nil, verrf("代理行数须为 1 或与密钥行数一致")
	}
	proxyFor := func(i int) string {
		if len(proxyLines) == 1 {
			return proxyLines[0]
		}
		if len(proxyLines) == len(keys) {
			return proxyLines[i]
		}
		return ""
	}
	if len(matches) > 0 && len(req.Models) == 0 {
		return nil, verrf("请至少选择一个模型")
	}
	allowed := map[string]bool{}
	for _, m := range matches {
		var names []string
		_ = json.Unmarshal([]byte(m.modelsJSON), &names)
		for _, name := range names {
			allowed[name] = true
		}
	}
	selected := map[string]bool{}
	selectedNames := make([]string, 0, len(req.Models))
	for _, name := range req.Models {
		if !allowed[name] {
			return nil, verrf("所选模型不可用")
		}
		if !selected[name] {
			selected[name] = true
			selectedNames = append(selectedNames, name)
		}
	}
	selectedJSON, _ := json.Marshal(selectedNames)
	filtered := make([]matchRuleMatch, 0, len(matches))
	for _, m := range matches {
		if req.Group != "" {
			found := false
			for _, group := range strings.Split(m.group, ",") {
				if strings.TrimSpace(group) == req.Group {
					found = true
				}
			}
			if !found {
				continue
			}
			m.group = req.Group
		}
		var names []string
		_ = json.Unmarshal([]byte(m.modelsJSON), &names)
		keep := []string{}
		for _, name := range names {
			if selected[name] {
				keep = append(keep, name)
			}
		}
		if len(keep) == 0 {
			continue
		}
		raw, _ := json.Marshal(keep)
		m.modelsJSON = string(raw)
		m.modelCount = len(keep)
		filtered = append(filtered, m)
	}
	matches = filtered
	if len(matches) == 0 {
		// 一条命中的都没有：不落库——本设计在上传那一刻物化推送面，没有
		// 子表行的密钥永远不会被推（之后启用规则不追溯存量），受理它只会
		// 造死行。拒绝并把原因带回给提交人。
		if len(skipped) == 0 {
			return nil, verrf("没有启用的站点规则可推送该分类")
		}
		reasons := make([]string, 0, len(skipped))
		for i := range skipped {
			reasons = append(reasons, skipped[i].SiteName+"："+skipped[i].Reason)
		}
		return nil, verrf("没有站点接单：%s", strings.Join(reasons, "；"))
	}

	// ---- 6. 落库：主表一把一行，子表每命中规则一行 ----
	box, err := requireMasterBox()
	if err != nil {
		return nil, err
	}
	// 带 BaseURL 的 AWS 密钥：聚批会让多把密钥共享同一外呼地址——强制
	// 一把一渠道（回执按 split=1 如实显示）。
	if slices.ContainsFunc(keys, func(key submitKey) bool { return key.BaseURL != "" }) {
		for i := range matches {
			matches[i].split = 1
		}
	}
	tag := PushName(label)
	err = e.Orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 提交者折扣分组的路由快照：优先级与权重都在上传那一刻冻结——之后
		// 改分组不追溯已落库的行，推送按冻结值下发。
		var routing struct {
			DiscountGroupId int
			Priority        int
			Weight          int
		}
		if err := tx.Table("nasub_portal_profile AS profile").
			Select("profile.discount_group_id, COALESCE(discount.priority, 0) AS priority, COALESCE(discount.weight, 0) AS weight").
			Joins("LEFT JOIN nasub_discount_group AS discount ON discount.id = profile.discount_group_id AND discount.deleted_at = 0").
			Where("profile.user_id = ?", callerId).Scan(&routing).Error; err != nil {
			return err
		}
		rows := make([]*models.SupplyKey, len(keys))
		for i := range keys {
			row := &models.SupplyKey{
				OwnerUserId: callerId, Label: tag, ChannelType: ct.Value,
				Remark: strings.TrimSpace(req.Remark), Tpm: req.Tpm, Rpm: req.Rpm,
				Models: string(selectedJSON), BaseURL: keys[i].BaseURL, VertexRegion: region,
				Proxy: proxyFor(i),
				Mode:  req.Mode, GroupName: req.Group,
				DiscountGroupId: routing.DiscountGroupId, Priority: routing.Priority, Weight: routing.Weight,
				KeySealed: box.Seal("supply_key", []byte(keys[i].Key)),
				SubmitId:  submitId, LineNo: i, Status: models.SupplyKeyStatusOn,
			}
			row.CreateBy = callerId
			if err := tx.Create(row).Error; err != nil {
				return err
			}
			rows[i] = row
		}
		for _, m := range matches {
			for i := range keys {
				sub := &models.SupplyKeyChannel{
					SupplyKeyId: rows[i].Id, SiteId: m.siteId, RuleId: m.ruleId,
					ChannelType: ct.Value, GroupName: m.group, Models: m.modelsJSON,
					Priority: &routing.Priority, Weight: &routing.Weight,
					Split: m.split, State: models.SupplyKeyChannelPending,
					Tpm: req.Tpm, Rpm: req.Rpm, BaseURL: keys[i].BaseURL,
					VertexRegion:  region,
					Proxy:         proxyFor(i),
					ChannelName:   PushName(label),
					Remark:        fmt.Sprintf("portal:u%d:%s", callerId, randHex(8)),
					NextAttemptAt: time.Now().Unix(),
				}
				if err := tx.Create(sub).Error; err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		// 并发重发撞了唯一索引：再查一次，命中即按回放口径答复——重复提交
		// 不是错误，是网络抖动后的重试。
		if res, ok, rerr := e.replay(ctx, submitId); rerr == nil && ok {
			return res, nil
		}
		e.Log.Errorf("nasub supply key create: %s", err)
		return nil, err
	}

	// ---- 7. 提交后：分流计数与触发 kick（sweep 是兜底，投递失败只慢不丢）----
	if q := e.pushKicker(); q != nil {
		for _, m := range matches {
			// 攒批计数（Redis 原子 INCRBY，高并发提交不丢数）：本提交为该
			// 组记 N 把（命中即记，与提交次数无关）；到阈值的那次 kick
			// worker 立即冲刷并清零计数。计数只是触发时机——攒批事实在 DB
			// 行上，worker 只冲凑满冻结阈值的整块，不足的攒着等。
			n, err := q.IncrPushBatch(ctx, m.siteId, m.ruleId, int64(len(keys)))
			if err != nil {
				e.Log.Warnf("nasub push batch incr site=%d rule=%d: %s", m.siteId, m.ruleId, err)
				continue
			}
			if n >= int64(max(1, m.split)) {
				if err := q.ResetPushBatch(ctx, m.siteId, m.ruleId); err != nil {
					e.Log.Warnf("nasub push batch reset site=%d rule=%d: %s", m.siteId, m.ruleId, err)
				}
				if err := q.EnqueueKeyPush(ctx, syncinfra.KeyPushPayload{SiteId: m.siteId, RuleId: m.ruleId}); err != nil {
					e.Log.Warnf("nasub supply key kick site=%d rule=%d: %s", m.siteId, m.ruleId, err)
				}
			}
		}
	}

	tasks := len(matches) * len(keys)
	out := &dto.SupplyKeyCreateResult{
		Label: tag, KeyCount: len(keys), Tasks: tasks,
		Matches: make([]dto.SupplyKeyMatch, 0, len(matches)),
		Skipped: skipped,
	}
	for _, m := range matches {
		out.Matches = append(out.Matches, dto.SupplyKeyMatch{
			SiteId: m.siteId, SiteName: m.siteName, Group: m.group,
			Split: m.split, Models: m.modelCount, Keys: len(keys),
		})
	}
	return out, nil
}

// ---- 查询：只查自己的提交（owner_user_id = 调用者），密钥明文永不回显 ----

// List 我提交的密钥清单（服务端分页，按 submit_id 聚合）：一行一次提交
// ——标签、分类、密钥数与渠道任务的推进计数（待推/已建成/失败现查现算，
// 不落冗余列）。label 模糊、分类精确过滤；默认只查自己的提交，family=true
// 才放开到家族（自己 + 名下子供应商，子供应商管理弹窗用），owner/ownerName
// 在家族内按 id 精确/用户名模糊收窄。最新提交排最前。
func (e *Keys) List(ctx context.Context, callerId int, req dto.SupplyKeyGetPageReq,
	list *[]dto.SupplyKeyItem, count *int64) error {
	scope := []int{callerId}
	if req.Family {
		scope = e.ownerScope(ctx, callerId)
	}
	if name := strings.TrimSpace(req.OwnerName); name != "" {
		var matched []int
		if err := e.Orm.WithContext(ctx).Table("sys_user").Where("user_id IN ? AND username LIKE ?"+dbx.LikeEscape(e.Orm)+" AND deleted_at = 0", scope, "%"+dbx.EscapeLike(name)+"%").Pluck("user_id", &matched).Error; err != nil {
			return err
		}
		if len(matched) == 0 {
			*list = []dto.SupplyKeyItem{}
			*count = 0
			return nil
		}
		scope = matched
	}
	if err := e.listSubmits(ctx, scope, req.Pagination, req.Label, req.ChannelType, req.Owner, list, count, req); err != nil {
		return err
	}
	return nil
}

// AdminList 后台「密钥管理」清单：全部供应商的提交（归属人随行——用户
// 名在 listSubmits 里统一回填），label 模糊、分类精确、提交人用户名模糊
// 过滤；状态（批内任一停用即整批停用）与时间范围（批次最后更新）经
// option 走 listSubmits 的工作台同款口径。可见域在路由层（SupplierGuard
// 挡供应商，admin 专用），服务层不再做可见域过滤。
func (e *Keys) AdminList(ctx context.Context, req dto.AdminSupplyKeyGetPageReq,
	list *[]dto.AdminSupplyKeyItem, count *int64) error {
	var ownerIds []int
	if owner := strings.TrimSpace(req.Owner); owner != "" {
		if err := e.Orm.WithContext(ctx).Table("sys_user").
			Where("username LIKE ?"+dbx.LikeEscape(e.Orm)+" AND deleted_at = 0", "%"+dbx.EscapeLike(owner)+"%").
			Pluck("user_id", &ownerIds).Error; err != nil {
			e.Log.Errorf("nasub admin keys owners: %s", err)
			return err
		}
		if len(ownerIds) == 0 {
			*list = []dto.AdminSupplyKeyItem{}
			*count = 0
			return nil
		}
	}
	base := make([]dto.SupplyKeyItem, 0)
	option := dto.SupplyKeyGetPageReq{Status: req.Status, Start: req.Start, End: req.End}
	if err := e.listSubmits(ctx, ownerIds, req.Pagination, req.Label, req.ChannelType, req.OwnerId, &base, count, option); err != nil {
		return err
	}
	out := make([]dto.AdminSupplyKeyItem, 0, len(base))
	for i := range base {
		out = append(out, dto.AdminSupplyKeyItem{SupplyKeyItem: base[i]})
	}
	*list = out
	return nil
}

// listSubmits 清单核心：按提交聚合的分页行 + 现查的推进计数/用量/状态聚
// 合。ownerIds nil = 后台全量（路由层 SupplierGuard 挡供应商）；非 nil =
// 工作台可见域。owner > 0 在可见域内按提交人收窄（工作台「密钥管理」的
// 提交人筛选项）。归属人 id/用户名随行（MIN(owner_user_id)：一次提交单
// 一归属）。
func (e *Keys) listSubmits(ctx context.Context, ownerIds []int, page dto.Pagination,
	label, channelType string, owner int, list *[]dto.SupplyKeyItem, count *int64, options ...dto.SupplyKeyGetPageReq) error {
	var option dto.SupplyKeyGetPageReq
	if len(options) > 0 {
		option = options[0]
	}
	cond := func(q *gorm.DB) *gorm.DB {
		// 批次中任一密钥停用则整批显示停用，与返回行的聚合状态一致。
		if option.Status == models.SupplyKeyStatusOn || option.Status == models.SupplyKeyStatusOff {
			off := e.Orm.WithContext(ctx).Model(&models.SupplyKey{}).Select("submit_id").Where("status = ?", models.SupplyKeyStatusOff)
			if option.Status == models.SupplyKeyStatusOn {
				q = q.Where("submit_id NOT IN (?)", off)
			} else {
				q = q.Where("submit_id IN (?)", off)
			}
		}
		if ownerIds != nil {
			q = q.Where("owner_user_id IN ?", ownerIds)
		}
		if owner > 0 {
			q = q.Where("owner_user_id = ?", owner)
		}
		if ct := strings.TrimSpace(channelType); ct != "" {
			q = q.Where("channel_type = ?", ct)
		}
		if l := dbx.EscapeLike(strings.TrimSpace(label)); l != "" {
			q = q.Where("label LIKE ?", "%"+l+"%")
		}
		return q
	}
	// grouped 按 submit_id 聚合的分组查询：count 与取页共用同一副骨架。
	// 给了时间窗口时补渠道侧每提交的 updated_at 取大（推进/对账/停启都落
	// 子表——批次任何一动都算），折成 last_at 再 HAVING 裁窗，与行上显示
	// 的「最后更新时间」同源；CASE 写法是 MySQL/SQLite 公用口径（SQLite
	// 没有 GREATEST），HAVING 引 Select 别名两边方言都放行。cm.chan_max 每
	// 提交恒定（子查询已按提交聚合），但仍须包进 MAX()——MySQL 的
	// only_full_group_by 只认聚合列，SQLite 则无所谓。
	ranged := option.Start > 0 || option.End > 0
	folded := "CASE WHEN MAX(cm.chan_max) IS NOT NULL AND MAX(cm.chan_max) > MAX(nasub_supply_key.updated_at) " +
		"THEN MAX(cm.chan_max) ELSE MAX(nasub_supply_key.updated_at) END"
	grouped := func() *gorm.DB {
		q := cond(e.Orm.WithContext(ctx).Model(&models.SupplyKey{})).
			Select("submit_id, label, channel_type, MIN(owner_user_id) AS owner_user_id, COUNT(*) AS key_count").
			Group("submit_id, label, channel_type")
		if !ranged {
			return q
		}
		chanMax := e.Orm.WithContext(ctx).
			Table("nasub_supply_key_channel AS c").
			Joins("JOIN nasub_supply_key AS k ON k.id = c.supply_key_id").
			Select("k.submit_id AS jid, MAX(c.updated_at) AS chan_max").
			Group("k.submit_id")
		q = q.Joins("LEFT JOIN (?) AS cm ON cm.jid = nasub_supply_key.submit_id", chanMax).
			Select("submit_id, label, channel_type, MIN(owner_user_id) AS owner_user_id, COUNT(*) AS key_count, " + folded + " AS last_at")
		var bounds []string
		var args []interface{}
		if option.Start > 0 {
			bounds = append(bounds, "last_at >= ?")
			args = append(args, time.Unix(option.Start, 0))
		}
		if option.End > 0 {
			bounds = append(bounds, "last_at < ?")
			args = append(args, time.Unix(option.End, 0))
		}
		return q.Having("("+strings.Join(bounds, " AND ")+")", args...)
	}
	// 提交总数：DISTINCT submit_id——同一提交的 N 把密钥在表里就是 N 行；
	// 裁窗时聚合条件在 HAVING 里，包一层子查询再数
	var cerr error
	if ranged {
		cerr = e.Orm.WithContext(ctx).Table("(?) AS g", grouped()).Count(count).Error
	} else {
		cerr = grouped().Distinct("submit_id").Count(count).Error
	}
	if cerr != nil {
		e.Log.Errorf("nasub supply key list count: %s", cerr)
		return cerr
	}

	var rows []struct {
		SubmitId    string
		Label       string
		ChannelType string
		OwnerUserId int
		KeyCount    int
	}
	order := "MIN(id) DESC"
	if option.TimeDesc {
		order = "MAX(updated_at) DESC, MIN(id) DESC"
	}
	q := grouped().Order(order)
	if err := dbx.PageScope(q, page.GetPageIndex(), page.GetPageSize()).Scan(&rows).Error; err != nil {
		e.Log.Errorf("nasub supply key list: %s", err)
		return err
	}

	out := make([]dto.SupplyKeyItem, 0, len(rows))
	if len(rows) > 0 {
		submitIds := make([]string, 0, len(rows))
		for i := range rows {
			submitIds = append(submitIds, rows[i].SubmitId)
		}
		// 提交时间：按 id 序取每个提交的首行 created_at（MIN(datetime) 的
		// 返回形态随驱动漂移，直接取列最稳）
		var keyRows []struct {
			SubmitId  string
			CreatedAt time.Time
		}
		if err := e.Orm.WithContext(ctx).Model(&models.SupplyKey{}).
			Where("submit_id IN ?", submitIds).Order("id ASC").
			Scan(&keyRows).Error; err != nil {
			e.Log.Errorf("nasub supply key list times: %s", err)
			return err
		}
		firstAt := make(map[string]time.Time, len(rows))
		keyIdsBySubmit := make(map[string][]int, len(rows))
		statusBySubmit := make(map[string]int, len(rows))
		updatedBySubmit := make(map[string]int64, len(rows))
		// lastAtBySubmit 是本批最后更新时间的候选（密钥行侧）——渠道子表
		// 行的 updated_at 随后并入取大
		lastAtBySubmit := make(map[string]time.Time, len(rows))
		for i := range keyRows {
			if _, ok := firstAt[keyRows[i].SubmitId]; !ok {
				firstAt[keyRows[i].SubmitId] = keyRows[i].CreatedAt
			}
		}
		// 状态/换钥时间/行 id：主表行整批取（清单的 lifecycle 面）
		var metaRows []models.SupplyKey
		if err := e.Orm.WithContext(ctx).Where("submit_id IN ?", submitIds).
			Order("id ASC").Find(&metaRows).Error; err != nil {
			e.Log.Errorf("nasub supply key list meta: %s", err)
			return err
		}
		maskedBySubmit := make(map[string][]string)
		modelsBySubmit := make(map[string][]string)
		box, _ := runtime.MasterBox()
		for _, key := range metaRows {
			maskedBySubmit[key.SubmitId] = append(maskedBySubmit[key.SubmitId], maskSecret(box, key.KeySealed))
		}
		var pushed []struct {
			SubmitId string
			Models   string
		}
		if err := e.Orm.WithContext(ctx).Table("nasub_supply_key_channel AS c").Select("k.submit_id, c.models").Joins("JOIN nasub_supply_key AS k ON k.id = c.supply_key_id").Where("k.submit_id IN ?", submitIds).Scan(&pushed).Error; err != nil {
			return err
		}
		for _, channel := range pushed {
			var names []string
			if json.Unmarshal([]byte(channel.Models), &names) != nil {
				continue
			}
			for _, name := range names {
				found := false
				for _, existing := range modelsBySubmit[channel.SubmitId] {
					if existing == name {
						found = true
						break
					}
				}
				if !found {
					modelsBySubmit[channel.SubmitId] = append(modelsBySubmit[channel.SubmitId], name)
				}
			}
		}
		for i := range metaRows {
			keyIdsBySubmit[metaRows[i].SubmitId] = append(keyIdsBySubmit[metaRows[i].SubmitId], metaRows[i].Id)
			// 状态聚合保守口径：一行停用整批算停用——前端按提交整批下发启停，
			// 混合批次只可能来自历史局部失败；显示停用不撒谎，开关一开即整批启用
			if _, ok := statusBySubmit[metaRows[i].SubmitId]; !ok {
				statusBySubmit[metaRows[i].SubmitId] = models.SupplyKeyStatusOn
			}
			if metaRows[i].Status == models.SupplyKeyStatusOff {
				statusBySubmit[metaRows[i].SubmitId] = models.SupplyKeyStatusOff
			}
			if u := metaRows[i].KeyUpdatedAt; u > updatedBySubmit[metaRows[i].SubmitId] {
				updatedBySubmit[metaRows[i].SubmitId] = u
			}
			if metaRows[i].UpdatedAt.After(lastAtBySubmit[metaRows[i].SubmitId]) {
				lastAtBySubmit[metaRows[i].SubmitId] = metaRows[i].UpdatedAt
			}
		}
		// 最后更新时间的渠道侧：子表行整批取 updated_at 列（推进/对账/停启
		// 都落这张表——批次任何一动都算）。列直取不聚合：MIN/MAX 的返回形
		// 态随驱动漂移，与首行 created_at 同一口径，大小在 Go 里比
		var chanTimes []struct {
			SubmitId  string
			UpdatedAt time.Time
		}
		if err := e.Orm.WithContext(ctx).
			Table("nasub_supply_key_channel AS c").
			Joins("JOIN nasub_supply_key AS k ON k.id = c.supply_key_id").
			Where("k.submit_id IN ?", submitIds).
			Select("k.submit_id AS submit_id, c.updated_at AS updated_at").
			Scan(&chanTimes).Error; err != nil {
			e.Log.Errorf("nasub supply key list channel times: %s", err)
			return err
		}
		for i := range chanTimes {
			if chanTimes[i].UpdatedAt.After(lastAtBySubmit[chanTimes[i].SubmitId]) {
				lastAtBySubmit[chanTimes[i].SubmitId] = chanTimes[i].UpdatedAt
			}
		}
		// 推进计数：子表按 (提交, 状态) 一把抓——不逐行 N+1
		var counts []struct {
			SubmitId string
			State    string
			N        int
		}
		if err := e.Orm.WithContext(ctx).
			Table("nasub_supply_key_channel AS c").
			Joins("JOIN nasub_supply_key AS k ON k.id = c.supply_key_id").
			Select("k.submit_id AS submit_id, c.state AS state, COUNT(*) AS n").
			Where("k.submit_id IN ?", submitIds).
			Group("k.submit_id, c.state").Scan(&counts).Error; err != nil {
			e.Log.Errorf("nasub supply key list counts: %s", err)
			return err
		}
		type tally struct{ tasks, pending, pushed, failed int }
		tallies := make(map[string]*tally, len(rows))
		for i := range counts {
			t, ok := tallies[counts[i].SubmitId]
			if !ok {
				t = &tally{}
				tallies[counts[i].SubmitId] = t
			}
			t.tasks += counts[i].N
			switch counts[i].State {
			case models.SupplyKeyChannelPending, models.SupplyKeyChannelPushing:
				t.pending += counts[i].N
			case models.SupplyKeyChannelCreated:
				t.pushed += counts[i].N
			case models.SupplyKeyChannelFailed:
				t.failed += counts[i].N
			}
		}
		// 用量聚合：同步抄回的消费日志按提交汇总（数据源 = key_request_log）
		var sums []struct {
			SubmitId   string
			Logs       int64
			Prompt     int64
			Completion int64
			Quota      int64
		}
		if err := e.Orm.WithContext(ctx).
			Table("nasub_key_request_log AS l").
			Joins("JOIN nasub_supply_key AS k ON k.id = l.supply_key_id").
			Select("k.submit_id AS submit_id, COUNT(*) AS logs, "+
				"COALESCE(SUM(l.prompt_tokens),0) AS prompt, "+
				"COALESCE(SUM(l.completion_tokens),0) AS completion, "+
				"COALESCE(SUM(l.quota),0) AS quota").
			Where("k.submit_id IN ?", submitIds).
			Group("k.submit_id").Scan(&sums).Error; err != nil {
			e.Log.Errorf("nasub supply key list sums: %s", err)
			return err
		}
		type usage struct{ logs, prompt, completion, quota int64 }
		usages := make(map[string]*usage, len(rows))
		for i := range sums {
			usages[sums[i].SubmitId] = &usage{
				logs: sums[i].Logs, prompt: sums[i].Prompt,
				completion: sums[i].Completion, quota: sums[i].Quota,
			}
		}
		// 渠道消耗汇总（日志口径，与结算账单同源）：名下请求日志按站点聚合
		// 折美元合计——日志同步每 180 秒一轮；聚批渠道的用量在日志里按渠道
		// 归属，天然不按行重复累计（快照口径的 channels.used_quota 站点侧
		// 不一定维护，已弃用）
		var siteSums []struct {
			SubmitId string
			SiteId   int64
			Quota    int64
		}
		if err := e.Orm.WithContext(ctx).
			Table("nasub_key_request_log AS l").
			Joins("JOIN nasub_supply_key AS k ON k.id = l.supply_key_id").
			Select("k.submit_id AS submit_id, l.site_id, SUM(l.quota) AS quota").
			Where("k.submit_id IN ?", submitIds).
			Group("k.submit_id, l.site_id").Scan(&siteSums).Error; err != nil {
			e.Log.Errorf("nasub supply key list channel sums: %s", err)
			return err
		}
		units := e.siteUnits(ctx)
		chanUsed := make(map[string]float64, len(rows))
		for i := range siteSums {
			chanUsed[siteSums[i].SubmitId] += usedUsd(siteSums[i].Quota, units[siteSums[i].SiteId])
		}
		// 提交人用户名：批内归属人一把查（用户已删给 u<id>，行不空）——
		// 后台「密钥管理」与工作台「密钥管理」两面的行都要带
		userIds := make([]int, 0, len(rows))
		seenOwner := make(map[int]bool, len(rows))
		for i := range rows {
			if !seenOwner[rows[i].OwnerUserId] {
				seenOwner[rows[i].OwnerUserId] = true
				userIds = append(userIds, rows[i].OwnerUserId)
			}
		}
		ownerNames := make(map[int]string, len(userIds))
		if len(userIds) > 0 {
			var users []struct {
				UserId   int
				Username string
			}
			if err := e.Orm.WithContext(ctx).Table("sys_user").
				Where("user_id IN ?", userIds).Select("user_id, username").
				Scan(&users).Error; err != nil {
				e.Log.Errorf("nasub supply key list owner names: %s", err)
				return err
			}
			for i := range users {
				ownerNames[users[i].UserId] = users[i].Username
			}
		}
		for i := range rows {
			ownerName := ownerNames[rows[i].OwnerUserId]
			if ownerName == "" {
				ownerName = fmt.Sprintf("u%d", rows[i].OwnerUserId)
			}
			item := dto.SupplyKeyItem{
				KeysMasked: maskedBySubmit[rows[i].SubmitId], PushModels: modelsBySubmit[rows[i].SubmitId],
				SubmitId: rows[i].SubmitId, Label: rows[i].Label,
				ChannelType: rows[i].ChannelType, KeyCount: rows[i].KeyCount,
				Status:      statusBySubmit[rows[i].SubmitId],
				KeyIds:      keyIdsBySubmit[rows[i].SubmitId],
				OwnerUserId: rows[i].OwnerUserId, OwnerName: ownerName,
			}
			if at := firstAt[rows[i].SubmitId]; !at.IsZero() {
				item.CreatedAt = at.Unix()
			}
			if at := lastAtBySubmit[rows[i].SubmitId]; !at.IsZero() {
				item.UpdatedAt = at.Unix()
			}
			if u := updatedBySubmit[rows[i].SubmitId]; u > 0 {
				item.KeyUpdatedAt = u
			}
			if t := tallies[rows[i].SubmitId]; t != nil {
				item.Tasks, item.Pending, item.Pushed, item.Failed = t.tasks, t.pending, t.pushed, t.failed
			}
			if u := usages[rows[i].SubmitId]; u != nil {
				item.LogCount = u.logs
				item.UsedPromptTokens, item.UsedCompletionTokens, item.UsedQuota = u.prompt, u.completion, u.quota
			}
			item.ChannelUsedUsd = chanUsed[rows[i].SubmitId]
			out = append(out, item)
		}
	}
	*list = out
	return nil
}

// KeyChannels 一次提交的渠道子表明细（服务端分页）：站点名实时 join，
// state 过滤（pending/pushing/created/failed；空 = 全部）。提交须属于
// 调用者——越权与不存在同一口径 404 式拒绝。
func (e *Keys) KeyChannels(ctx context.Context, callerId int, req dto.SupplyKeyChannelGetReq,
	list *[]dto.SupplyKeyChannelItem, count *int64) error {
	scope := e.ownerScope(ctx, callerId)
	var owned int64
	if err := e.Orm.WithContext(ctx).Model(&models.SupplyKey{}).
		Where("submit_id = ? AND owner_user_id IN ?", req.SubmitId, scope).
		Count(&owned).Error; err != nil {
		e.Log.Errorf("nasub key channels owner: %s", err)
		return err
	}
	if owned == 0 {
		return verrf("提交不存在")
	}
	return e.keyChannelsCore(ctx, req, list, count)
}

// AdminKeyChannels 后台「密钥管理」的渠道明细：同核心，无可见域过滤
// （路由层 SupplierGuard 挡供应商）。提交不存在同一口径拒绝。
func (e *Keys) AdminKeyChannels(ctx context.Context, req dto.SupplyKeyChannelGetReq,
	list *[]dto.SupplyKeyChannelItem, count *int64) error {
	var owned int64
	if err := e.Orm.WithContext(ctx).Model(&models.SupplyKey{}).
		Where("submit_id = ?", req.SubmitId).Count(&owned).Error; err != nil {
		e.Log.Errorf("nasub admin key channels owner: %s", err)
		return err
	}
	if owned == 0 {
		return verrf("提交不存在")
	}
	return e.keyChannelsCore(ctx, req, list, count)
}

// keyChannelsCore 渠道明细查询主体（可见域由调用方把关）。
func (e *Keys) keyChannelsCore(ctx context.Context, req dto.SupplyKeyChannelGetReq,
	list *[]dto.SupplyKeyChannelItem, count *int64) error {
	q := e.Orm.WithContext(ctx).
		Table("nasub_supply_key_channel AS c").
		Joins("JOIN nasub_supply_key AS k ON k.id = c.supply_key_id").
		Joins("JOIN nasub_site AS s ON s.id = c.site_id").
		Where("k.submit_id = ?", req.SubmitId)
	switch strings.TrimSpace(req.State) {
	case models.SupplyKeyChannelPending, models.SupplyKeyChannelPushing,
		models.SupplyKeyChannelCreated, models.SupplyKeyChannelFailed, models.SupplyKeyChannelRemoved:
		q = q.Where("c.state = ?", strings.TrimSpace(req.State))
	}
	if name := dbx.EscapeLike(strings.TrimSpace(req.ChannelName)); name != "" {
		q = q.Where("c.channel_name LIKE ?", "%"+name+"%")
	}
	if name := dbx.EscapeLike(strings.TrimSpace(req.SiteName)); name != "" {
		q = q.Where("s.name LIKE ?", "%"+name+"%")
	}
	if owner := dbx.EscapeLike(strings.TrimSpace(req.Owner)); owner != "" {
		q = q.Where("k.owner_user_id IN (SELECT user_id FROM sys_user WHERE username LIKE ?)", "%"+owner+"%")
	}
	// 状态筛选（站点侧现状口径，与渠道管理同款）：启用 = 已建成且在场、
	// 干净、快照启用；禁用 = 已建成且在场，摘出或快照手动禁用（自动禁用
	// 归「禁用」侧不加区分；未建成/已删的行两个口径都不点名）
	switch strings.TrimSpace(req.Status) {
	case "1":
		q = q.Where("c.state = ? AND c.remote_deleted = ? AND c.excluded = ? AND c.cached_status = ?", models.SupplyKeyChannelCreated, false, false, 1)
	case "2":
		q = q.Where("c.state = ? AND c.remote_deleted = ? AND (c.excluded = ? OR c.cached_status = ?)", models.SupplyKeyChannelCreated, false, true, 2)
	}
	if req.Start > 0 {
		q = q.Where("c.updated_at >= ?", time.Unix(req.Start, 0))
	}
	if req.End > 0 {
		q = q.Where("c.updated_at < ?", time.Unix(req.End, 0))
	}
	if err := q.Count(count).Error; err != nil {
		e.Log.Errorf("nasub key channels count: %s", err)
		return err
	}
	var rows []struct {
		SiteId          int
		Id              int
		SupplyKeyId     int
		State           string
		GroupName       string
		Models          string
		Split           int
		NewapiChannelId *int
		ChannelName     string
		Attempts        int
		LastError       string
		UpdatedAt       time.Time
		SiteName        string
		KeySealed       []byte
		WantStatus      int
		StatusDirty     bool
		Excluded        bool
		KeysDirty       bool
		ConfigDirty     bool
		CachedStatus    int
		CachedUsedQuota int64
		StateReadStatus string
		RemoteDeleted   bool
	}
	if err := dbx.PageScope(q.Select("c.id, c.supply_key_id, c.state, c.group_name, c.models, "+
		"c.split, c.newapi_channel_id, c.channel_name, c.attempts, c.last_error, c.updated_at, c.site_id, "+
		"k.key_sealed, "+
		"c.want_status, c.status_dirty, c.excluded, c.keys_dirty, c.config_dirty, "+
		"c.cached_status, c.cached_used_quota, c.state_read_status, c.remote_deleted, s.name AS site_name").
		Order("c.id ASC"), req.GetPageIndex(), req.GetPageSize()).
		Scan(&rows).Error; err != nil {
		e.Log.Errorf("nasub key channels: %s", err)
		return err
	}
	out := make([]dto.SupplyKeyChannelItem, 0, len(rows))
	siteSet := make(map[int64]bool, len(rows))
	chIds := make([]int64, 0, len(rows))
	for i := range rows {
		if rows[i].NewapiChannelId != nil {
			siteSet[int64(rows[i].SiteId)] = true
			chIds = append(chIds, int64(*rows[i].NewapiChannelId))
		}
	}
	siteIds := make([]int64, 0, len(siteSet))
	for id := range siteSet {
		siteIds = append(siteIds, id)
	}
	usedOf := e.channelUsedOf(ctx, siteIds, chIds)
	statOf := e.channelReqStatOf(ctx, siteIds, chIds)
	// 密钥盒不在场（未配置）脱敏列全空：展示列不该让坏数据炸掉清单
	box, boxErr := runtime.MasterBox()
	if boxErr != nil {
		box = nil
	}
	for i := range rows {
		var used float64
		var st reqStat
		if rows[i].NewapiChannelId != nil {
			used = usedOf[int64(rows[i].SiteId)][int64(*rows[i].NewapiChannelId)]
			st = statOf[int64(rows[i].SiteId)][int64(*rows[i].NewapiChannelId)]
		}
		out = append(out, dto.SupplyKeyChannelItem{
			Id: rows[i].Id, SupplyKeyId: rows[i].SupplyKeyId,
			SiteId: rows[i].SiteId, SiteName: rows[i].SiteName, State: rows[i].State,
			GroupName: rows[i].GroupName, Models: frozenModelsCount(rows[i].Models),
			ModelNames: frozenModelNames(rows[i].Models),
			Split:      rows[i].Split, NewapiChannelId: rows[i].NewapiChannelId,
			ChannelName: rows[i].ChannelName, Attempts: rows[i].Attempts,
			LastError: rows[i].LastError, UpdatedAt: rows[i].UpdatedAt.Unix(),
			KeyMasked:  maskSecret(box, rows[i].KeySealed),
			ReqSuccess: st.ok, ReqFailed: st.fail,
			SuccessRate: st.rate(),
			WantStatus:  rows[i].WantStatus, StatusDirty: rows[i].StatusDirty,
			Excluded: rows[i].Excluded, KeysDirty: rows[i].KeysDirty,
			ConfigDirty:  rows[i].ConfigDirty,
			CachedStatus: rows[i].CachedStatus, CachedUsedQuota: rows[i].CachedUsedQuota,
			StateReadStatus: rows[i].StateReadStatus,
			UsedUsd:         used,
			RemoteDeleted:   rows[i].RemoteDeleted,
		})
	}
	*list = out
	return nil
}

// reqStat 是一个站点渠道的请求成败计数（日志口径）：ok 数消费日志（一次
// 成功请求一行），fail 数错误日志（站点记下的一次失败请求）——成功率 =
// ok/(ok+fail)，保留期 30 天即统计窗口。聚批渠道共享站点渠道，行上的数
// 与同伴行同值。
type reqStat struct {
	ok, fail int64
}

// total 是成败合计（0 = 该渠道还没有任何请求可谈成功率）。
func (s reqStat) total() int64 { return s.ok + s.fail }

// rate 是百分数 0~100；无请求为 0（调用方按 total 显示 —）。
func (s reqStat) rate() float64 {
	if s.total() == 0 {
		return 0
	}
	return float64(s.ok) / float64(s.total()) * 100
}

// maskSecret 把密钥密文解封成脱敏展示（首 4 + **** + 尾 4）：明文只在解
// 封的那一眼存在，页面永远只见打码值。密钥盒不在场或解不开留空——明细
// 列不因坏数据炸掉清单。
func maskSecret(box *secret.Key, sealed []byte) string {
	if box == nil || len(sealed) == 0 {
		return ""
	}
	plain, err := box.Open("supply_key", sealed)
	if err != nil {
		return ""
	}
	r := []rune(strings.TrimSpace(string(plain)))
	if len(r) <= 8 {
		return "****"
	}
	return string(r[:4]) + "****" + string(r[len(r)-4:])
}

// channelReqStatOf 渠道请求成败查表（日志口径）：(站点, 渠道) → 成败计数。
// 成功数来自消费日志、失败数来自错误日志（同步 worker 同一趟窗口抄回），
// 两表同构、同幂等键、同保留期。一把抓涉及的站点号与渠道号（跨方言写不
// 出元组 IN），Go 里按对配回。
func (e *Keys) channelReqStatOf(ctx context.Context, siteIds, chIds []int64) map[int64]map[int64]reqStat {
	out := map[int64]map[int64]reqStat{}
	if len(siteIds) == 0 || len(chIds) == 0 {
		return out
	}
	count := func(model interface{}) map[int64]map[int64]int64 {
		m := map[int64]map[int64]int64{}
		var rows []struct {
			SiteId          int64
			NewapiChannelId int64
			N               int64
		}
		if err := e.Orm.WithContext(ctx).Model(model).
			Select("site_id, newapi_channel_id, COUNT(*) AS n").
			Where("site_id IN ? AND newapi_channel_id IN ?", siteIds, chIds).
			Group("site_id, newapi_channel_id").Scan(&rows).Error; err != nil {
			e.Log.Errorf("nasub channel req stat: %s", err)
			return m
		}
		for i := range rows {
			s := rows[i].SiteId
			if m[s] == nil {
				m[s] = map[int64]int64{}
			}
			m[s][rows[i].NewapiChannelId] = rows[i].N
		}
		return m
	}
	ok := count(&models.KeyRequestLog{})
	fail := count(&models.KeyErrorLog{})
	for i := range ok {
		for ch, n := range ok[i] {
			s := out[i]
			if s == nil {
				s = map[int64]reqStat{}
				out[i] = s
			}
			s[ch] = reqStat{ok: n}
		}
	}
	for i := range fail {
		for ch, n := range fail[i] {
			s := out[i]
			if s == nil {
				s = map[int64]reqStat{}
				out[i] = s
			}
			cur := s[ch]
			cur.fail = n
			s[ch] = cur
		}
	}
	return out
}

// AdminChannels 后台「渠道管理」的全局渠道清单：跨提交跨站点看所有渠道
// 行，每行带所属提交（submitId/label/ownerName）指回密钥管理页。可见域
// 在路由层（SupplierGuard 挡供应商），服务层不再过滤。
func (e *Keys) AdminChannels(ctx context.Context, req dto.AdminSupplyKeyChannelGetReq,
	list *[]dto.AdminSupplyKeyChannelItem, count *int64) error {
	q := e.Orm.WithContext(ctx).
		Table("nasub_supply_key_channel AS c").
		Joins("JOIN nasub_supply_key AS k ON k.id = c.supply_key_id").
		Joins("JOIN nasub_site AS s ON s.id = c.site_id")
	if name := dbx.EscapeLike(strings.TrimSpace(req.SiteName)); name != "" {
		q = q.Where("s.name LIKE ?", "%"+name+"%")
	}
	if identifier := dbx.EscapeLike(strings.TrimSpace(req.Identifier)); identifier != "" {
		q = q.Where("k.submit_id LIKE ?", "%"+identifier+"%")
	}

	switch strings.TrimSpace(req.Status) {
	case "1":
		q = q.Where("c.state = ? AND c.remote_deleted = ? AND c.excluded = ? AND c.cached_status = ?", models.SupplyKeyChannelCreated, false, false, 1)
	case "2":
		q = q.Where("c.state = ? AND c.remote_deleted = ? AND (c.excluded = ? OR c.cached_status = ?)", models.SupplyKeyChannelCreated, false, true, 2)
	case "3":
		q = q.Where("c.state = ? AND c.remote_deleted = ? AND c.excluded = ? AND c.cached_status = ?", models.SupplyKeyChannelCreated, false, false, 3)
	case "pending", "pushing", "created", "failed", "removed":
		q = q.Where("c.state = ?", strings.TrimSpace(req.Status))
	}

	switch strings.TrimSpace(req.State) {
	case models.SupplyKeyChannelPending, models.SupplyKeyChannelPushing,
		models.SupplyKeyChannelCreated, models.SupplyKeyChannelFailed, models.SupplyKeyChannelRemoved:
		q = q.Where("c.state = ?", strings.TrimSpace(req.State))
	}
	if req.SiteId > 0 {
		q = q.Where("c.site_id = ?", req.SiteId)
	}
	if ct := strings.TrimSpace(req.ChannelType); ct != "" {
		q = q.Where("c.channel_type = ?", ct)
	}
	if l := dbx.EscapeLike(strings.TrimSpace(req.Label)); l != "" {
		q = q.Where("k.label LIKE ?", "%"+l+"%")
	}
	if name := dbx.EscapeLike(strings.TrimSpace(req.ChannelName)); name != "" {
		q = q.Where("c.channel_name LIKE ?", "%"+name+"%")
	}
	if owner := dbx.EscapeLike(strings.TrimSpace(req.Owner)); owner != "" {
		q = q.Where("k.owner_user_id IN (SELECT user_id FROM sys_user WHERE username LIKE ?)", "%"+owner+"%")
	}
	if req.Start > 0 {
		q = q.Where("c.updated_at >= ?", time.Unix(req.Start, 0))
	}
	if req.End > 0 {
		q = q.Where("c.updated_at < ?", time.Unix(req.End, 0))
	}
	if err := q.Count(count).Error; err != nil {
		e.Log.Errorf("nasub admin channels count: %s", err)
		return err
	}
	var rows []struct {
		SiteId          int
		Id              int
		SupplyKeyId     int
		SubmitId        string
		Label           string
		OwnerUserId     int
		State           string
		GroupName       string
		Models          string
		Split           int
		NewapiChannelId *int
		ChannelName     string
		Attempts        int
		LastError       string
		UpdatedAt       time.Time
		SiteName        string
		WantStatus      int
		StatusDirty     bool
		Excluded        bool
		KeysDirty       bool
		ConfigDirty     bool
		CachedStatus    int
		CachedUsedQuota int64
		StateReadStatus string
		RemoteDeleted   bool
	}
	if err := dbx.PageScope(q.Select("c.id, c.supply_key_id, k.submit_id, k.label, k.owner_user_id, "+
		"c.state, c.group_name, c.models, c.split, c.newapi_channel_id, c.channel_name, c.attempts, "+
		"c.last_error, c.updated_at, c.site_id, c.want_status, c.status_dirty, c.excluded, "+
		"c.keys_dirty, c.config_dirty, c.cached_status, c.cached_used_quota, c.state_read_status, c.remote_deleted, "+
		"s.name AS site_name").
		Order("c.id DESC"), req.GetPageIndex(), req.GetPageSize()).
		Scan(&rows).Error; err != nil {
		e.Log.Errorf("nasub admin channels: %s", err)
		return err
	}
	// 提交人用户名：批内归属人一把查（用户已删给 u<id>，行不空）
	userIds := make([]int, 0, len(rows))
	seen := make(map[int]bool, len(rows))
	for i := range rows {
		if !seen[rows[i].OwnerUserId] {
			seen[rows[i].OwnerUserId] = true
			userIds = append(userIds, rows[i].OwnerUserId)
		}
	}
	names := make(map[int]string, len(userIds))
	if len(userIds) > 0 {
		var users []struct {
			UserId   int
			Username string
		}
		if err := e.Orm.WithContext(ctx).Table("sys_user").
			Where("user_id IN ?", userIds).Select("user_id, username").
			Scan(&users).Error; err != nil {
			e.Log.Errorf("nasub admin channels owner names: %s", err)
			return err
		}
		for i := range users {
			names[users[i].UserId] = users[i].Username
		}
	}
	out := make([]dto.AdminSupplyKeyChannelItem, 0, len(rows))
	siteSet := make(map[int64]bool, len(rows))
	chIds := make([]int64, 0, len(rows))
	for i := range rows {
		if rows[i].NewapiChannelId != nil {
			siteSet[int64(rows[i].SiteId)] = true
			chIds = append(chIds, int64(*rows[i].NewapiChannelId))
		}
	}
	siteIds := make([]int64, 0, len(siteSet))
	for id := range siteSet {
		siteIds = append(siteIds, id)
	}
	usedOf := e.channelUsedOf(ctx, siteIds, chIds)
	for i := range rows {
		name := names[rows[i].OwnerUserId]
		if name == "" {
			name = fmt.Sprintf("u%d", rows[i].OwnerUserId)
		}
		var used float64
		if rows[i].NewapiChannelId != nil {
			used = usedOf[int64(rows[i].SiteId)][int64(*rows[i].NewapiChannelId)]
		}
		out = append(out, dto.AdminSupplyKeyChannelItem{
			SupplyKeyChannelItem: dto.SupplyKeyChannelItem{
				Id: rows[i].Id, SupplyKeyId: rows[i].SupplyKeyId,
				SiteId: rows[i].SiteId, SiteName: rows[i].SiteName, State: rows[i].State,
				GroupName: rows[i].GroupName, Models: frozenModelsCount(rows[i].Models),
				ModelNames: frozenModelNames(rows[i].Models),
				Split:      rows[i].Split, NewapiChannelId: rows[i].NewapiChannelId,
				ChannelName: rows[i].ChannelName, Attempts: rows[i].Attempts,
				LastError: rows[i].LastError, UpdatedAt: rows[i].UpdatedAt.Unix(),
				WantStatus: rows[i].WantStatus, StatusDirty: rows[i].StatusDirty,
				Excluded: rows[i].Excluded, KeysDirty: rows[i].KeysDirty,
				ConfigDirty:  rows[i].ConfigDirty,
				CachedStatus: rows[i].CachedStatus, CachedUsedQuota: rows[i].CachedUsedQuota,
				StateReadStatus: rows[i].StateReadStatus,
				UsedUsd:         used,
				RemoteDeleted:   rows[i].RemoteDeleted,
			},
			SubmitId: rows[i].SubmitId, Label: rows[i].Label, OwnerName: name,
		})
	}
	*list = out
	return nil
}

// channelUsedOf 渠道消耗查表（日志口径）：(站点, 渠道) → 该站点渠道的
// 请求日志配额合计折美元——日志同步每 180 秒一轮且与结算账单同源，消耗列
// 因此永远对得上账单（站点自报的 channels.used_quota 不被所有 new-api
// 版本维护，不作口径）。一把抓涉及的站点号与渠道号（跨方言写不出元组
// IN），多聚合几组无关 (站点, 渠道) 的行无伤——行数是渠道数级别，Go 里
// 按对配回。
func (e *Keys) channelUsedOf(ctx context.Context, siteIds, chIds []int64) map[int64]map[int64]float64 {
	out := map[int64]map[int64]float64{}
	if len(siteIds) == 0 || len(chIds) == 0 {
		return out
	}
	var rows []struct {
		SiteId          int64
		NewapiChannelId int64
		Quota           int64
	}
	if err := e.Orm.WithContext(ctx).Model(&models.KeyRequestLog{}).
		Select("site_id, newapi_channel_id, SUM(quota) AS quota").
		Where("site_id IN ? AND newapi_channel_id IN ?", siteIds, chIds).
		Group("site_id, newapi_channel_id").Scan(&rows).Error; err != nil {
		e.Log.Errorf("nasub channel used: %s", err)
		return out
	}
	units := e.siteUnits(ctx)
	for i := range rows {
		s := rows[i].SiteId
		if out[s] == nil {
			out[s] = map[int64]float64{}
		}
		out[s][rows[i].NewapiChannelId] = usedUsd(rows[i].Quota, units[s])
	}
	return out
}

// frozenModelsCount 冻结名单是 JSON 字符串数组，取元素个数；损坏当 0
// ——展示列不该让坏数据炸掉。
func frozenModelsCount(raw string) int {
	var names []string
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &names)
	}
	return len(names)
}

// frozenModelNames 冻结名单 JSON → 模型名数组（模型测试弹窗的清单源）；
// 损坏当空，与 frozenModelsCount 同口径。
func frozenModelNames(raw string) []string {
	var names []string
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &names)
	}
	return names
}

// siteUnits 站点换算单位查表（site_id → 每美元配额数）：quota_per_unit
// 未取过或 ≤0 按 new-api 默认 500000 兜底——与请求日志页同口径；查表失
// 败回空表，折算按默认兜底，消耗列不至于让清单整个挂掉。
func (e *Keys) siteUnits(ctx context.Context) map[int64]float64 {
	var sites []models.Site
	if err := e.Orm.WithContext(ctx).Find(&sites).Error; err != nil {
		e.Log.Errorf("nasub site units: %s", err)
		return map[int64]float64{}
	}
	units := make(map[int64]float64, len(sites))
	for i := range sites {
		u := sites[i].QuotaPerUnit
		if u <= 0 {
			u = 500000
		}
		units[int64(sites[i].Id)] = u
	}
	return units
}

// usedUsd 站点原始配额整数折美元：单位 ≤0（查表缺行）按默认 500000 兜底。
func usedUsd(quota int64, unit float64) float64 {
	if unit <= 0 {
		unit = 500000
	}
	return float64(quota) / unit
}

// KeyLogs 一次提交的请求日志（服务端分页，最新在前）：同步 worker 抄回的
// 有归属消费日志——每把密钥（经渠道）在各站点上的用量明细。提交须属于
// 调用者；可选模型名精确过滤。聚批渠道的用量整批记在批次首行。
func (e *Keys) KeyLogs(ctx context.Context, callerId int, req dto.SupplyKeyLogGetReq,
	list *[]dto.SupplyKeyLogItem, count *int64) error {
	scope := e.ownerScope(ctx, callerId)
	var owned int64
	if err := e.Orm.WithContext(ctx).Model(&models.SupplyKey{}).
		Where("submit_id = ? AND owner_user_id IN ?", req.SubmitId, scope).
		Count(&owned).Error; err != nil {
		e.Log.Errorf("nasub key logs owner: %s", err)
		return err
	}
	if owned == 0 {
		return verrf("提交不存在")
	}
	return e.keyLogsCore(ctx, req, list, count)
}

// AdminKeyLogs 后台「密钥管理」的请求日志：同核心，无可见域过滤。
func (e *Keys) AdminKeyLogs(ctx context.Context, req dto.SupplyKeyLogGetReq,
	list *[]dto.SupplyKeyLogItem, count *int64) error {
	var owned int64
	if err := e.Orm.WithContext(ctx).Model(&models.SupplyKey{}).
		Where("submit_id = ?", req.SubmitId).Count(&owned).Error; err != nil {
		e.Log.Errorf("nasub admin key logs owner: %s", err)
		return err
	}
	if owned == 0 {
		return verrf("提交不存在")
	}
	return e.keyLogsCore(ctx, req, list, count)
}

// keyLogsCore 日志查询主体（可见域由调用方把关）。
func (e *Keys) keyLogsCore(ctx context.Context, req dto.SupplyKeyLogGetReq,
	list *[]dto.SupplyKeyLogItem, count *int64) error {
	q := e.Orm.WithContext(ctx).
		Table("nasub_key_request_log AS l").
		Joins("JOIN nasub_site AS s ON s.id = l.site_id").
		Where("l.supply_key_id IN (?)", e.Orm.Model(&models.SupplyKey{}).
			Select("id").Where("submit_id = ?", req.SubmitId))
	if mn := strings.TrimSpace(req.ModelName); mn != "" {
		q = q.Where("l.model_name = ?", mn)
	}
	if req.SiteId > 0 {
		q = q.Where("l.site_id = ?", req.SiteId)
	}
	if err := q.Count(count).Error; err != nil {
		e.Log.Errorf("nasub key logs count: %s", err)
		return err
	}
	var rows []struct {
		SiteId           int
		CreatedAt        int64
		ModelName        string
		PromptTokens     int64
		CompletionTokens int64
		Quota            int64
		UseTime          int64
		SiteName         string
	}
	if err := dbx.PageScope(q.Select("l.created_at, l.model_name, l.prompt_tokens, "+
		"l.completion_tokens, l.quota, l.use_time, s.name AS site_name").
		Order("l.created_at DESC, l.log_id DESC"), req.GetPageIndex(), req.GetPageSize()).
		Scan(&rows).Error; err != nil {
		e.Log.Errorf("nasub key logs: %s", err)
		return err
	}
	// 站点换算单位：quota_per_unit 未取过的按 new-api 默认 500000 兜底
	var siteRows []models.Site
	if err := e.Orm.WithContext(ctx).Find(&siteRows).Error; err != nil {
		// 行里只有站点名：按名反查单位（站点名唯一索引保证一对一）——查
		// 不到就回退默认，但取站点清单的 DB 错误必须上抛，不然 count 已
		// 出而列表为空，页面呈现「有 N 条却什么都没有」的假象
		e.Log.Errorf("nasub key logs sites: %s", err)
		return err
	}
	unitOf := func(siteName string) float64 {
		for i := range siteRows {
			if siteRows[i].Name == siteName {
				u := siteRows[i].QuotaPerUnit
				if u <= 0 {
					return 500000
				}
				return u
			}
		}
		return 500000
	}
	out := make([]dto.SupplyKeyLogItem, 0, len(rows))
	for i := range rows {
		u := unitOf(rows[i].SiteName)
		out = append(out, dto.SupplyKeyLogItem{
			SiteName: rows[i].SiteName, ModelName: rows[i].ModelName,
			PromptTokens: rows[i].PromptTokens, CompletionTokens: rows[i].CompletionTokens,
			Quota: rows[i].Quota, UseTime: rows[i].UseTime, CreatedAt: rows[i].CreatedAt,
			QuotaUsd: float64(rows[i].Quota) / u,
		})
	}
	*list = out
	return nil
}

// matchRuleMatch 是一条命中规则的展开面：子表行按它成批生成。
type matchRuleMatch struct {
	siteId, ruleId, split, modelCount int
	siteName, group, modelsJSON       string
}

// matchRules 载入该分类的全部规则行（含停用——回执要说明为什么没接单），
// 逐条判「启用站点 × 启用规则 × 可推模型」：可推模型 = 规则明细启用行 ∩
// 分类目录启用名单，明细为空的规则按面值推送整张目录。停用站点不计入任何
// 一边（它从来不在推送目标里，回执不提）。
func (e *Keys) matchRules(ctx context.Context, channelType string, keyCount int) (
	[]matchRuleMatch, []dto.SupplyKeySkip, error) {
	var rules []models.SitePushRule
	if err := e.Orm.WithContext(ctx).Where("channel_type = ?", channelType).
		Order("id ASC").Find(&rules).Error; err != nil {
		e.Log.Errorf("nasub supply key rules: %s", err)
		return nil, nil, err
	}
	if len(rules) == 0 {
		return nil, nil, nil
	}
	siteIds := make([]int, 0, len(rules))
	for i := range rules {
		siteIds = append(siteIds, rules[i].SiteId)
	}
	var sites []models.Site
	if err := e.Orm.WithContext(ctx).Where("id IN ?", siteIds).Find(&sites).Error; err != nil {
		e.Log.Errorf("nasub supply key sites: %s", err)
		return nil, nil, err
	}
	siteName := make(map[int]string, len(sites))
	siteEnabled := make(map[int]bool, len(sites))
	for i := range sites {
		siteName[sites[i].Id] = sites[i].Name
		siteEnabled[sites[i].Id] = sites[i].Enabled
	}

	// 目录启用名单：本分类的可选模型面（顺序稳定：id ASC）。
	var dirModels []string
	if err := e.Orm.WithContext(ctx).Model(&models.ModelConfig{}).
		Where("channel_type = ? AND enabled = ?", channelType, true).
		Order("id ASC").Pluck("model", &dirModels).Error; err != nil {
		e.Log.Errorf("nasub supply key models: %s", err)
		return nil, nil, err
	}

	matches := make([]matchRuleMatch, 0, len(rules))
	skipped := make([]dto.SupplyKeySkip, 0)
	for i := range rules {
		rule := rules[i]
		if !siteEnabled[rule.SiteId] {
			continue // 停用站点：不在目标清单，回执不提
		}
		name := siteName[rule.SiteId]
		if !rule.Enabled {
			skipped = append(skipped, dto.SupplyKeySkip{SiteId: rule.SiteId, SiteName: name, Reason: "推送规则未启用"})
			continue
		}
		// 可推模型 = 明细启用行 ∩ 目录名单（目录仍是主面，顺序跟目录走）；
		// 明细为空 = 面值推送整张启用目录（明细只管折扣与停推，加了行才是
		// 白名单）。明细全停 → 该规则不接单。
		lines := parseRuleModels(rule.Models)
		enabledLine := make(map[string]bool, len(lines))
		for _, line := range lines {
			if line.Enabled {
				enabledLine[line.Model] = true
			}
		}
		var push []string
		if len(lines) == 0 {
			push = dirModels
		} else {
			push = make([]string, 0, len(dirModels))
			for _, m := range dirModels {
				if enabledLine[m] {
					push = append(push, m)
				}
			}
		}
		if len(push) == 0 {
			reason := "该分类无可推模型（模型明细无启用行）"
			if len(lines) == 0 {
				reason = "该分类无可推模型（目录无启用模型）"
			}
			skipped = append(skipped, dto.SupplyKeySkip{SiteId: rule.SiteId, SiteName: name, Reason: reason})
			continue
		}
		raw, err := json.Marshal(push)
		if err != nil {
			return nil, nil, err
		}
		split := rule.Split
		if split < models.SiteRuleSplitMin || split > models.SiteRuleSplitMax {
			split = models.SiteRuleSplitMin // 存量脏值兜底：按一把一推
		}
		matches = append(matches, matchRuleMatch{
			siteId: rule.SiteId, ruleId: rule.Id, split: split,
			siteName: name, group: rule.GroupName, modelsJSON: string(raw),
			modelCount: len(push),
		})
	}
	return matches, skipped, nil
}

// replay 查同 SubmitId 的既有提交：命中即按回放口径答复（replayed=true，
// 计划面板按现存子表现状重排），调用方不再落任何行。
func (e *Keys) replay(ctx context.Context, submitId string) (*dto.SupplyKeyCreateResult, bool, error) {
	var rows []models.SupplyKey
	if err := e.Orm.WithContext(ctx).Where("submit_id = ?", submitId).
		Order("line_no ASC").Find(&rows).Error; err != nil {
		e.Log.Errorf("nasub supply key replay: %s", err)
		return nil, false, err
	}
	if len(rows) == 0 {
		return nil, false, nil
	}
	keyIds := make([]int, 0, len(rows))
	for i := range rows {
		keyIds = append(keyIds, rows[i].Id)
	}
	var subs []models.SupplyKeyChannel
	if err := e.Orm.WithContext(ctx).Where("supply_key_id IN ?", keyIds).
		Order("id ASC").Find(&subs).Error; err != nil {
		e.Log.Errorf("nasub supply key replay subs: %s", err)
		return nil, false, err
	}
	var siteIds []int
	bySiteRule := make(map[[2]int]*dto.SupplyKeyMatch)
	keysPerRule := make(map[[2]int]int)
	for i := range subs {
		sr := [2]int{subs[i].SiteId, subs[i].RuleId}
		if _, ok := bySiteRule[sr]; !ok {
			siteIds = append(siteIds, subs[i].SiteId)
			bySiteRule[sr] = &dto.SupplyKeyMatch{
				SiteId: subs[i].SiteId, Group: subs[i].GroupName, Split: subs[i].Split,
				Models: frozenModelsCount(subs[i].Models),
			}
		}
		keysPerRule[sr]++
	}
	var sites []models.Site
	if len(siteIds) > 0 {
		if err := e.Orm.WithContext(ctx).Where("id IN ?", siteIds).Find(&sites).Error; err != nil {
			e.Log.Errorf("nasub supply key replay sites: %s", err)
			return nil, false, err
		}
	}
	names := make(map[int]string, len(sites))
	for i := range sites {
		names[sites[i].Id] = sites[i].Name
	}
	out := &dto.SupplyKeyCreateResult{
		Label: rows[0].Label, Replayed: true, KeyCount: len(rows), Tasks: len(subs),
		Matches: make([]dto.SupplyKeyMatch, 0, len(bySiteRule)), Skipped: []dto.SupplyKeySkip{},
	}
	for sr, m := range bySiteRule {
		m.SiteName = names[sr[0]]
		m.Keys = keysPerRule[sr]
		out.Matches = append(out.Matches, *m)
	}
	return out, true, nil
}

// validSubmitLabel 校验提交标签：可空（自动生成）；非空 1-40 字符、无控制
// 字符——生成的推送名 ≤63 字符，落 new-api 的 128 与本列 64 之内。
func validSubmitLabel(label string) (string, error) {
	label = strings.TrimSpace(label)
	if label == "" {
		return "", nil
	}
	n := utf8.RuneCountInString(label)
	if n > models.SupplyKeyLabelMax || !utf8.ValidString(label) || strings.ContainsFunc(label, unicode.IsControl) {
		return "", verrf("标签须为 1–40 个字符且不含控制字符（留空则自动生成）")
	}
	return label, nil
}

// submitKey 是解析后的一个密钥单元：Key 是封进主表的密钥原文；BaseURL
// AWS 带地址形式落值；普通 AK/SK、ABSK 和其它分类留空。
type submitKey struct {
	Key     string
	BaseURL string
}

// ChannelValueAwsbProxy 是「Claude 代理 (api.aws) · 新版」分类：密钥行内联
// 「APIKey<空格|逗号>BaseURL」，BaseURL 白名单限定 AWS 官方地址格式
// （tokenrio 同款口径）；该分类上传后强制一把一渠道（split=1），BaseURL
// 冻结进渠道子表随建渠道下发。
const ChannelValueAwsbProxy = "awsb_proxy"

// Vertex 两分类：上传时接受「部署地区」配置（region），随渠道 other 下发
// ——new-api 的 vertex 适配器按 GetModelRegion(other, model) 解析：纯字符
// 串 = 全模型默认区域，JSON 形态 {"default":...,"模型":...} = 按模型专用。
const (
	ChannelValueVertexGemini = "vertexai"
	ChannelValueVertexClaude = "vertexai_claude"
)

// isVertexCategory 报告分类是否接受部署地区配置。
func isVertexCategory(value string) bool {
	return value == ChannelValueVertexGemini || value == ChannelValueVertexClaude
}

// awsbProxyBaseURLRE 官方地址白名单：bedrock-mantle.{region}.api.aws、
// bedrock-runtime.{region}.amazonaws.com、aws-external-anthropic.{region}.api.aws
// （{region} 填 AWS 地区，如 us-east-1）。其它网址一律拒收。
var awsbProxyBaseURLRE = regexp.MustCompile(
	`^https://(?:bedrock-mantle|aws-external-anthropic)\.[a-z0-9-]+\.api\.aws/?$` +
		`|^https://bedrock-runtime\.[a-z0-9-]+\.amazonaws\.com/?$`)

// parseSubmitKeys 解析密钥文本：single 整段一把（多行仅当 JSON 凭据——
// Vertex 的服务账号缩进不是多把；awsb_proxy 无此例外，它的密钥是单行）；
// batch 逐行拆、去空行、保序去重。awsb_proxy 每行再拆「APIKey<空格|逗号>
// BaseURL」并过官方域白名单，不符整单拒绝。
func parseSubmitKeys(mode, channelValue, raw string) ([]submitKey, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, verrf("请粘贴密钥")
	}
	if len(raw) > models.SupplyKeyMaxBytes {
		return nil, verrf("密钥文本过大（上限 64KB）")
	}
	proxy := channelValue == ChannelValueAwsbProxy
	var units []string
	switch mode {
	case models.SupplyKeyModeSingle:
		if strings.Contains(raw, "\n") {
			// 多行放行的唯一口子：整体是一份 JSON 凭据。Vertex 分类从紧——
			// 必须整体解析成 JSON 对象才算一把（逐行多个服务账号、多行
			// AIza 都是「多把」，去批量上传）；其余分类沿用旧的 { / [ 前缀
			// 口径（缩进美化的整段凭据）。
			one := false
			if isVertexCategory(channelValue) {
				var doc map[string]interface{}
				if json.Unmarshal([]byte(raw), &doc) == nil && doc != nil {
					one = true
				}
			} else if strings.HasPrefix(raw, "{") || strings.HasPrefix(raw, "[") {
				one = true
			}
			if !one {
				return nil, verrf("单个上传只能填一个密钥（多把密钥请用批量上传，多行 JSON 凭据除外）")
			}
		}
		units = []string{raw}
	case models.SupplyKeyModeBatch:
		seen := make(map[string]bool)
		for line := range strings.Lines(raw) {
			if line = strings.TrimSpace(line); line != "" && !seen[line] {
				seen[line] = true
				units = append(units, line)
			}
		}
		if len(units) == 0 {
			return nil, verrf("请粘贴密钥")
		}
		if len(units) > models.SupplyKeyMaxLines {
			return nil, verrf("一次最多上传 50 把密钥")
		}
	default:
		return nil, verrf("mode 只能为 single 或 batch")
	}
	keys := make([]submitKey, 0, len(units))
	for _, unit := range units {
		// AWS 统一分类也接受同行 BaseURL；普通 AK/SK 和 ABSK 保持原样。
		inlineURL := channelValue == "awsb" && strings.ContainsAny(unit, " \t,")
		if !proxy && !inlineURL {
			keys = append(keys, submitKey{Key: unit})
			continue
		}
		parts := strings.FieldsFunc(unit, func(r rune) bool { return r == ' ' || r == '\t' || r == ',' })
		if len(parts) != 2 {
			return nil, verrf("AWS 代理密钥每行须为「APIKey<空格或逗号>BaseURL」，例如：sk-ant-xxx https://bedrock-mantle.us-east-1.api.aws")
		}
		if !awsbProxyBaseURLRE.MatchString(parts[1]) {
			return nil, verrf("BaseURL 只能是 AWS 官方地址：bedrock-mantle.{region}.api.aws、bedrock-runtime.{region}.amazonaws.com、aws-external-anthropic.{region}.api.aws")
		}
		keys = append(keys, submitKey{Key: parts[0], BaseURL: strings.TrimSuffix(parts[1], "/")})
	}
	return keys, nil
}

// PushName 生成推送名「标签-YYYYMMDD-HHMMSS-rand6」；标签留空即随机四位
// 前缀顶上——推送名永远带标签段，不出现裸「日期-时间」形态。随机段是站
// 点侧按名找回的唯一锚（CreateChannel 的 id-less 兜底），每次调用独立取
// 随机——同一提交的每把密钥每个站点各有自己的推送名；6 位随机把同秒撞
// 名压到十亿分之一量级（找回按包含匹配，撞名会张冠李戴）。
func PushName(label string) string {
	now := time.Now()
	if label == "" {
		label = randName(4)
	}
	return label + "-" + now.Format("20060102-150405") + "-" + randName(6)
}

// randName 取 n 位 nameAlphabet 随机串（推送名随机段与空标签随机前缀共用）。
// crypto/rand 故障（熵源耗尽等）极罕见，但 rand.Int 的 nil 返回落在上传主
// 路径上是 panic 整个请求事务回退——退化到 math/rand 兜底并记日志：推送
// 名本就带秒级时间戳段，随机段退化的碰撞代价远小于 panic 的代价。
func randName(n int) string {
	out := make([]byte, n)
	for i := range out {
		c, err := rand.Int(rand.Reader, big.NewInt(int64(len(nameAlphabet))))
		if err != nil {
			plog.Errorf("nasub randName crypto rand: %s", err)
			c = big.NewInt(mrand.Int63n(int64(len(nameAlphabet))))
		}
		out[i] = nameAlphabet[c.Int64()]
	}
	return string(out)
}

// randHex 取 n 字节的十六进制随机串（幂等键补充、站点侧备注 nonce）。同
// randName 的退化口径：crypto/rand 失败记日志后 math/rand 兜底——全零串
// 是可预测的 nonce，比弱随机更糟。
func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		plog.Errorf("nasub randHex crypto rand: %s", err)
		// math/rand 的包级 Read（全局源）自 Go 1.20 弃用；退化兜底要的只是
		// 非零可变字节，按时间播种的私有源足够。
		_, _ = mrand.New(mrand.NewSource(time.Now().UnixNano())).Read(b)
	}
	return hex.EncodeToString(b)
}
