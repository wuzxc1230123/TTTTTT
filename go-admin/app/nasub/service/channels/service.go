package channels

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/audit"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/secret"
)

// Service is the channel domain's entry point. Its methods take a Caller, not
// a gin context (the layer rule), and answer in domain values the handler
// wraps in the framework's envelope.
type Service struct {
	Box *secret.Box
}

// Caller is who is asking: a sys_user with their reach. Supplier is the
// profile existence judgement (design doc A2); AllData is data_scope 1.
type Caller struct {
	UserID   int64
	Username string
	AllData  bool
	Supplier bool
}

// scope is everything the caller may see, soft-deleted channels included: a
// supplier's channels, a scoped admin's own keys and their suppliers'
// channels, or all of them.
func (c Caller) scope() Filter {
	switch {
	case c.Supplier:
		return Filter{UserID: c.UserID}
	case c.AllData:
		return Filter{}
	default:
		return Filter{AdminID: c.UserID}
	}
}

// OwnerView is who a channel belongs to; a supplier's own view omits it.
type OwnerView struct {
	UserID        int64  `json:"user_id"`
	Username      string `json:"username"`
	AdminID       int64  `json:"admin_id"`
	AdminUsername string `json:"admin_username"`
}

// ListItem is a channel as the pages show it: the new-api row merged over its
// pools plus what only this system knows about it. Label is the 标识 the name
// was generated from; NewAPIID is the lead placement's new-api id (0 while
// none is created). PoolID/PoolName/TemplateName are where and by what shape
// it was pushed — the pool and template it was saved with. StatusPending:
// disabled here, and some pool still has it enabled until the push worker
// gets there.
type ListItem struct {
	newapi.Channel
	Label         string          `json:"label"`
	UsedDollar    float64         `json:"used_dollar"` // UsedQuota 换算的美元（÷主站点 quota_per_unit）
	NewAPIID      int             `json:"newapi_channel_id"`
	PoolID        int64           `json:"pool_id"`
	PoolName      string          `json:"pool_name"`
	TemplateID    *int64          `json:"template_id"`
	TemplateName  string          `json:"template_name"`
	SettleRate    *float64        `json:"settle_rate,omitempty"` // 本渠道折扣覆盖；nil = 随模板
	TemplateRate  float64         `json:"template_rate"`         // 模板折扣（未挂/已删模板为 1）
	Exists        bool            `json:"exists"`
	DeletedAt     *int64          `json:"deleted_at"`
	Owner         *OwnerView      `json:"owner,omitempty"`
	PushState     string          `json:"push_state"`
	Placements    []PlacementView `json:"placements"`
	StatusPending bool            `json:"status_pending,omitempty"`
	// PlatformManaged：所属站点为登录凭据接入（用户名:密码）——该渠道的
	// 禁用/删除会被远端平台拒绝（供应商角色策略），前端状态列动态提示
	// 联系平台。与状态/连通性一样由后端实时计算下发。
	PlatformManaged bool `json:"platform_managed"`
	// EditExtra：spec 冻结的类型附加配置（修改弹窗回填用；供应商端不带
	// base_url 与模板基线字段）。nil = 该渠道没有附加配置。
	EditExtra *newapi.Extra `json:"edit_extra,omitempty"`
	// SpecTestModel：spec 冻结的测试模型（修改弹窗回填、测试弹窗标记用）。
	// 远端行存在时 test_model 与它一致；pending 渠道只有它有值。
	SpecTestModel string `json:"spec_test_model,omitempty"`
}

// placementsView shows everyone the state and pool of each placement, an
// admin also why it failed and its new-api id.
func placementsView(c Caller, pools *connection.Pools, ps []Placement) []PlacementView {
	out := make([]PlacementView, len(ps))
	for i, p := range ps {
		out[i].State, out[i].PoolID, out[i].StateAt, out[i].Stale = p.State, p.PoolID, p.CachedAt, stale(p.CachedAt)
		if pools != nil {
			if pool := pools.Get(p.PoolID); pool != nil {
				out[i].PoolName = pool.Name
			}
		}
		if !c.Supplier {
			out[i].Error, out[i].NewAPIID = p.Error, p.NewAPIID
		}
	}
	return out
}

func item(c Caller, pools *connection.Pools, m Mapping, found map[PoolChannel]newapi.Channel, down map[PoolChannel]bool, tplNames map[int64]string, tplRates map[int64]float64) ListItem {
	t := resolve(m, found, down, pools)
	ch, exists := merged(pools, t)
	it := ListItem{Channel: ch, Label: m.Label, Exists: exists, DeletedAt: m.DeletedAt, TemplateID: m.TemplateID,
		PushState: pushState(m.Placements), Placements: placementsView(c, pools, m.Placements), SettleRate: m.SettleRate}
	it.TemplateRate = 1
	if m.TemplateID != nil {
		it.TemplateName = tplNames[*m.TemplateID]
		if r, ok := tplRates[*m.TemplateID]; ok && r > 0 {
			it.TemplateRate = r
		}
	}
	if len(m.Placements) > 0 { // the pool it was saved with and pushed to
		it.PoolID = m.Placements[0].PoolID
		if pools != nil {
			if pool := pools.Get(it.PoolID); pool != nil {
				it.PoolName = pool.Name
			}
		}
	}
	for _, p := range m.Placements { // the lead placement's new-api id, for the id column
		if p.State == "created" && p.NewAPIID > 0 {
			it.NewAPIID = p.NewAPIID
			break
		}
	}
	if m.WantStatus == 2 && ch.Status == 1 && slices.ContainsFunc(m.Placements, func(p Placement) bool { return p.StatusDirty }) {
		it.Status, it.StatusPending = 2, true
	}
	if pools != nil { // 消耗美元口径（÷主站点 quota_per_unit）
		if home := pools.Home(); home != nil && home.QuotaPerUnit > 0 {
			it.UsedDollar = float64(it.UsedQuota) / home.QuotaPerUnit
		}
	}
	if !c.Supplier {
		it.Owner = &OwnerView{UserID: m.OwnerUserID, Username: m.OwnerUsername, AdminID: m.AdminID, AdminUsername: m.AdminUsername}
	} else {
		it.BaseURL = nil // the channel's upstream address stays server-side
	}
	// 修改弹窗的回填源：spec 里冻结的 extra 与测试模型（上号时的口径）。
	// 远端轻量读不带 other/settings，只有 spec 是完整的。供应商端不含
	// base_url（与 BaseURL 的隐藏同规则：留空即「不动」，编辑提交时不会
	// 带出去），也不含模板基线的映射/覆盖/标签——那是管理员配置
	// （header_override 可能含上游凭据），不随编辑回显泄漏。
	if sp := ParseSpec(m.Spec); sp.Extra != (newapi.Extra{}) || sp.TestModel != "" {
		e := sp.Extra
		if c.Supplier {
			e = supplierEditExtra(e)
		}
		if sp.Extra != (newapi.Extra{}) {
			it.EditExtra = &e
		}
		it.SpecTestModel = sp.TestModel
	}
	return it
}

// supplierEditExtra narrows the edit prefill to the fields the supplier's
// form can set (other/settings/organization/base_url was already hidden):
// the template baseline — model and status-code mappings, param/header
// overrides, tag, auto_ban — is operator-side and never echoes to a
// supplier, whatever submitted the channel.
func supplierEditExtra(e newapi.Extra) newapi.Extra {
	return newapi.Extra{Other: e.Other, Settings: e.Settings, OpenAIOrganization: e.OpenAIOrganization}
}

// overlayEditExtra merges an edit form's extra over the channel's frozen
// spec: the form owns the dynamic fields (other/settings/organization and
// Azure's base_url — it may clear them), everything else stays as the spec
// froze it. The spec carries the merged template baseline, so one key edit
// must not wipe the mappings and overrides the template configured.
func overlayEditExtra(spec, form newapi.Extra) newapi.Extra {
	form.ModelMapping = spec.ModelMapping
	form.StatusCodeMapping = spec.StatusCodeMapping
	form.HeaderOverride = spec.HeaderOverride
	form.ParamOverride = spec.ParamOverride
	form.AutoBan = spec.AutoBan
	form.Tag = spec.Tag
	return form
}

// editExtraKeys lists the top-level keys an edit request actually carried.
// An admin's form carries every managed field (prefilled, possibly empty to
// clear); a key's absence means "not the form's business this time" — keep
// the spec's frozen value.
func editExtraKeys(raw json.RawMessage) map[string]struct{} {
	var probe map[string]json.RawMessage
	if json.Unmarshal(raw, &probe) != nil {
		return nil
	}
	keys := make(map[string]struct{}, len(probe))
	for k := range probe {
		keys[k] = struct{}{}
	}
	return keys
}

// mergeEditExtra is the admin edit: a baseline field present in the request
// replaces the spec value (an empty string clears it), one absent keeps it.
// The supplier path is overlayEditExtra — a supplier's baseline is always the
// spec's, whatever they post.
func mergeEditExtra(spec, form newapi.Extra, keys map[string]struct{}) newapi.Extra {
	if _, ok := keys["model_mapping"]; !ok {
		form.ModelMapping = spec.ModelMapping
	}
	if _, ok := keys["status_code_mapping"]; !ok {
		form.StatusCodeMapping = spec.StatusCodeMapping
	}
	if _, ok := keys["header_override"]; !ok {
		form.HeaderOverride = spec.HeaderOverride
	}
	if _, ok := keys["param_override"]; !ok {
		form.ParamOverride = spec.ParamOverride
	}
	if _, ok := keys["auto_ban"]; !ok {
		form.AutoBan = spec.AutoBan
	}
	if _, ok := keys["tag"]; !ok {
		form.Tag = spec.Tag
	}
	return form
}

// ListQuery narrows the list: Name a fuzzy push-name match (a batch's 标识
// is every pushed name's prefix, so it searches labels too); PoolID the pool
// its placement sits in; TemplateID the shape it was submitted with; Type the
// channel type via its template (the workspace filters by type, not template);
// Status 1/2 the wanted state; UserID one supplier's channels (an admin
// filter, 归属). The list is one active page (PageIndex/PageSize) — the page
// shows no deleted view.
type ListQuery struct {
	OwnerSelf  bool
	UserID     int64
	OwnerName  string
	Name       string
	PoolID     int64
	TemplateID int64
	Type       int
	Status     int
	PageIndex  int
	PageSize   int
}

// UsageSummary is the filter-wide 消耗合计 the page shows for settlement:
// every matching channel (all pages, not just the one shown), summed on the
// snapshot columns (cached_used_quota).
type UsageSummary struct {
	Count      int64   `json:"count"`        // channels behind the sum
	UsedDollar float64 `json:"used_dollar"`  // the sum in dollars (÷主站点 quota_per_unit)
	Stale      bool    `json:"stale,omitempty"` // true when the SUM failed: the figure is unknown, not zero
}

// List answers one page of the channels in the caller's scope, the merged
// view of each, how many there are altogether, and the 消耗汇总 of the whole
// filter — the settlement figure, not just the page's share.
func (s Service) List(ctx context.Context, c Caller, q ListQuery) ([]ListItem, int64, *UsageSummary, error) {
	f := c.scope()
	f.Name, f.ActiveOnly = strings.TrimSpace(q.Name), true
	f.PoolID = q.PoolID
	f.TemplateID = q.TemplateID
	f.Type = q.Type
	f.Status = q.Status
	if !c.Supplier {
		if q.OwnerSelf {
			f.OwnKeys = true
		}
		if q.UserID > 0 {
			f.UserID = q.UserID
		}
		f.OwnerLike = strings.TrimSpace(q.OwnerName)
	}
	orm := runtime.Orm()
	var count int64
	if err := f.scope(orm.WithContext(ctx).Model(&models.Channel{})).Count(&count).Error; err != nil {
		return nil, 0, nil, err
	}
	if q.PageSize > 0 {
		f.Limit = q.PageSize
		if q.PageIndex > 1 {
			f.Offset = (q.PageIndex - 1) * q.PageSize
		}
	}
	ms, err := Mappings(ctx, orm, f)
	if err != nil {
		return nil, 0, nil, err
	}
	pools := runtime.Pools()
	found, down := rows(ms, pools)
	tplNames, tplRates := templateInfo(ctx, orm)
	out := make([]ListItem, len(ms))
	for i, m := range ms {
		out[i] = item(c, pools, m, found, down, tplNames, tplRates)
	}
	// 消耗列按快照口径（同步日志聚合已下线）：渠道字段的 used_quota 由
	// new-api 批量刷盘滞后数分钟，item() 已换算美元（÷主站点
	// quota_per_unit）。
	// 平台管控标记：所属站点为登录凭据接入（用户名:密码）的渠道，其禁用/
	// 删除会被远端平台拒绝——与状态/连通性一样动态下发，前端状态列提示。
	managed := connection.LoginModePoolIDs(ctx, runtime.Orm(), runtime.Box())
	for i := range out {
		if managed[out[i].PoolID] {
			out[i].PlatformManaged = true
		}
	}
	return out, count, usageSummaryOf(ctx, orm, pools, f, count), nil
}

// usageSummaryOf sums the snapshot used quota of every channel matching f —
// the whole filter, not just the page shown: one SQL SUM over the same scope
// (never a partial sum: settlement reads this figure).
func usageSummaryOf(ctx context.Context, orm *gorm.DB, pools *connection.Pools, f Filter, count int64) *UsageSummary {
	sum := UsageSummary{Count: count}
	if count == 0 {
		return &sum
	}
	var snap float64
	if err := f.scope(orm.WithContext(ctx).Model(&models.Channel{})).
		Select("COALESCE(SUM(cached_used_quota), 0)").Scan(&snap).Error; err != nil {
		// SUM 失败时计 stale 而非静默 0——这是结算读的数，0 会被当成「没有消耗」。
		logf("usage summary snapshot: %v", err)
		sum.Stale = true
		return &sum
	}
	sum.UsedDollar = snapshotDollar(pools, snap)
	return &sum
}

// snapshotDollar turns a snapshot-quota sum into the home-unit dollar figure;
// 0 when the home pool's unit is unknown (the figure is unreadable anyway).
func snapshotDollar(pools *connection.Pools, quota float64) float64 {
	if home := homePool(pools); home != nil && home.QuotaPerUnit > 0 {
		return quota / home.QuotaPerUnit
	}
	return 0
}

func homePool(pools *connection.Pools) *connection.Pool {
	if pools == nil {
		return nil
	}
	return pools.Home()
}

// templateNames answers every template's id and name, disabled ones too: a
// channel's template may have been disabled since.
func templateNames(ctx context.Context, orm *gorm.DB) map[int64]string {
	names, _ := templateInfo(ctx, orm)
	return names
}

// templateInfo answers every template's name and settle rate (disabled ones
// too): the list shows the inherited rate next to a channel's override.
func templateInfo(ctx context.Context, orm *gorm.DB) (map[int64]string, map[int64]float64) {
	ts, err := ListTemplates(ctx, orm, false)
	if err != nil {
		logf("template names: %v", err)
		return map[int64]string{}, map[int64]float64{}
	}
	names := make(map[int64]string, len(ts))
	rates := make(map[int64]float64, len(ts))
	for _, t := range ts {
		names[t.ID] = t.Name
		rates[t.ID] = t.SettleRate
	}
	return names, rates
}

// lookup resolves one channel in the caller's scope (ErrNotFound otherwise,
// confirming nothing about scope) as the pools have it now.
func (s Service) lookup(ctx context.Context, orm *gorm.DB, c Caller, channelID int) (target, error) {
	m, err := MappingOne(ctx, orm, channelID, c.scope())
	if errors.Is(err, ErrNotFound) {
		return target{}, errf(http.StatusNotFound, "渠道不存在")
	}
	if err != nil {
		return target{}, err
	}
	pools := runtime.Pools()
	found, down := rows([]Mapping{m}, pools)
	return resolve(m, found, down, pools), nil
}

// operable is lookup for operations on active channels: a soft-deleted channel
// is 404 even to admins, who must restore it first.
func (s Service) operable(ctx context.Context, orm *gorm.DB, c Caller, channelID int) (target, error) {
	t, err := s.lookup(ctx, orm, c, channelID)
	if err == nil && t.m.DeletedAt != nil {
		err = errf(http.StatusNotFound, "渠道不存在")
	}
	return t, err
}

// Get is one channel's full view.
func (s Service) Get(ctx context.Context, c Caller, channelID int) (ListItem, error) {
	orm := runtime.Orm()
	t, err := s.lookup(ctx, orm, c, channelID)
	if err != nil {
		return ListItem{}, err
	}
	pools := runtime.Pools()
	found, down := rows([]Mapping{t.m}, pools)
	tplNames, tplRates := templateInfo(ctx, orm)
	return item(c, pools, t.m, found, down, tplNames, tplRates), nil
}

// Test runs new-api's channel test on the lead pool. When the channel's spec
// carries a template egress proxy, the test rides it too — the operator then
// tests through the same route the traffic will take.
func (s Service) Test(ctx context.Context, c Caller, channelID, poolID int, opts newapi.TestOptions, by int, byName string) (ok bool, msg string, secs float64, err error) {
	orm := runtime.Orm()
	t, err := s.operable(ctx, orm, c, channelID)
	if err != nil {
		return false, "", 0, err
	}
	l, err := lead(t, int64(poolID))
	if err != nil {
		return false, "", 0, err
	}
	if sp := parseSpec(t.m.Spec); len(sp.ProxySealed) > 0 && runtime.Box() != nil {
		if plain, perr := runtime.Box().ChannelKey.Open(ProxyField, sp.ProxySealed); perr == nil {
			if withCtx, werr := newapi.WithProxy(ctx, string(plain)); werr == nil {
				ctx = withCtx
			}
		}
		// 解密或解析失败不拦测试：代理只是路由偏好，测试本身照常直连，
		// 出口有问题时结果会自己说话。
	}
	ok, msg, secs, err = l.pool.API.TestChannel(ctx, l.p.NewAPIID, opts)
	if err != nil {
		return false, "", 0, UpstreamErr(err)
	}
	s.audit(ctx, by, byName, "channel.test", t.m.ChannelID, audit.Detail{
		"pool_id": l.pool.ID, "model": opts.Model, "result": ok, "message": msg, "time": secs, "failed": !ok})
	return ok, msg, secs, nil
}

// SetRate sets one channel's 结算折扣 override, or clears it back to the
// template's (rate nil). Pricing answers 渠道覆盖 > 模板 > 1 at bill time;
// the bills freeze whatever rate they were priced with. Admin-side config:
// a supplier caller is refused — pricing is the operator's call, and the
// proof on the route already checked the admin's password.
func (s Service) SetRate(ctx context.Context, c Caller, channelID int, rate *float64, by int, byName string) error {
	if c.Supplier {
		return errf(http.StatusForbidden, "仅管理员可设置渠道结算折扣")
	}
	if rate != nil && (*rate <= 0 || *rate > 1000) {
		return errf(http.StatusBadRequest, "结算折扣须在 0 至 1000 之间（1 = 按面额结算）")
	}
	orm := runtime.Orm()
	t, err := s.operable(ctx, orm, c, channelID)
	if err != nil {
		return err
	}
	if err := orm.WithContext(ctx).Model(&models.Channel{}).Where("id = ?", t.m.ChannelID).
		Updates(map[string]any{"settle_rate": rate, "update_by": by}).Error; err != nil {
		return err
	}
	s.audit(ctx, by, byName, "channel.rate", t.m.ChannelID, audit.Detail{
		"rate": rate, "template_id": t.m.TemplateID})
	return nil
}

// SetStatus sets the status in the pools that have the channel, then records
// it as what every placement is to have: pushes still to come create it so,
// and the push worker sets it where it did not go through.
func (s Service) SetStatus(ctx context.Context, c Caller, channelID, status int, by int, byName string) ([]int64, error) {
	orm := runtime.Orm()
	t, err := s.operable(ctx, orm, c, channelID)
	if err != nil {
		return nil, err
	}
	if t.gone() {
		return nil, errGone
	}
	if status != 1 && status != 2 {
		return nil, errf(http.StatusBadRequest, "status 只能为 1 或 2")
	}
	wctx := withoutCancel(ctx)
	pending, err := t.fanOut(func(l live) error { return applyStatus(wctx, orm, l, status, t.m.ChannelID) })
	// 部分失败也落 want_status + status_dirty：未送达的站点由 worker 补推，
	// 而不是让意图丢失（旧行为直接返回错误，want_status 不落库）。
	if werr := SetWantStatus(wctx, orm, t.m.ChannelID, status, pending); werr != nil {
		log.Printf("channel %d: persist want_status after fan-out: %v", t.m.ChannelID, werr)
	}
	if err != nil {
		return nil, translateRemotePolicy(err)
	}
	s.audit(ctx, by, byName, "channel.status", t.m.ChannelID, audit.Detail{"to": status})
	return pending, nil
}

// SetKey replaces the channel's key everywhere it is live, then reseals the
// stored one — the SetStatus order (remote first, local bookkeeping after), so
// a failure leaves the old key sealed and the caller free to retry. Pending
// placements need no work here: the push worker reads the sealed column when
// it creates, so the new key rides the next attempt.
// SetKey is the 修改：the key when one was given (empty = keep the sealed
// credential), the type-additional config (extra) when the request carried
// any, and the test model for admins — the same rules the 上号 form
// enforces, via extraRules, so a channel edited later cannot drift past what
// onboarding allowed. An admin's edit form carries the whole extra (baseline
// fields included: present replaces, empty clears, absent keeps); a
// supplier's carries the dynamic fields only, the baseline staying whatever
// the spec froze — role is the rule, not the posted keys.
func (s Service) SetKey(ctx context.Context, c Caller, channelID int, rawKey string, rawExtra json.RawMessage, testModel string, by int, byName string) ([]int64, error) {
	key := CleanKey(rawKey)
	if key == "" && len(rawExtra) == 0 && strings.TrimSpace(testModel) == "" {
		return nil, errf(http.StatusBadRequest, "没有可修改的内容（密钥与上号配置均为空）")
	}
	if len(key) > maxKeyBytes { // 与上号同一上限：多密钥渠道的 key 是整段多行文本
		return nil, errf(http.StatusBadRequest, "密钥过长（最多 64KB）")
	}
	orm := runtime.Orm()
	t, err := s.operable(ctx, orm, c, channelID)
	if err != nil {
		return nil, err
	}
	if t.gone() {
		return nil, errGone
	}
	sp := ParseSpec(t.m.Spec)
	// 测试模型：空 = 保持；非空须在渠道模型清单内（new-api 定时测试用它，
	// 指到渠道没有的模型只会白白失败）。
	if tm := strings.TrimSpace(testModel); tm != "" {
		if !slices.Contains(ModelList(sp.Models), tm) {
			return nil, errf(http.StatusBadRequest, "测试模型须在渠道的模型清单内")
		}
		sp.TestModel = tm
	}
	extra := sp.Extra // 未提交 extra 时沿用 spec 里的现值（patch 重放无害）
	if len(rawExtra) > 0 {
		parsed, perr := newapi.ParseExtra(rawExtra)
		if perr != nil {
			return nil, errf(http.StatusBadRequest, "%s", perr)
		}
		// Azure 的地址对供应商端是隐藏的（EditExtra 不回传），留空提交时
		// 回填 spec 里的现值——「留空 = 不动」；管理员清空则按必填报错。
		if sp.Type == typeAzure && strings.TrimSpace(parsed.BaseURL) == "" {
			parsed.BaseURL = sp.BaseURL
		}
		// 动态字段（other/settings/组织/地址）以提交为准（可清空）；
		// 基线字段（映射/覆盖/标签）——管理员按请求键替换，供应商一律保留
		// spec 冻结值（模板基线不能被供应商改掉或抹掉）。
		merged := overlayEditExtra(sp.Extra, parsed)
		if !c.Supplier {
			merged = mergeEditExtra(sp.Extra, parsed, editExtraKeys(rawExtra))
		}
		out, oerr := extraRules(sp.Type, merged, sp.BaseURL)
		if oerr != nil {
			return nil, oerr
		}
		extra = out.extra
		sp.BaseURL = out.baseURL
		sp.Extra = extra
	}
	wctx := withoutCancel(ctx)
	pending, err := t.fanOut(func(l live) error {
		// 名字必须用站点上的真名（pushName 的 前缀-label-时间戳 形态），不是
		// 本地 label：传本地名会被把名字当改动而拒绝「名称创建后不可修改」。
		name := l.c.Name
		if name == "" {
			name = t.m.Name
		}
		// key 为空串时 new-api 的 patch 不带 key 字段：只改附加配置。
		if err := l.pool.API.SetKey(wctx, l.p.NewAPIID, key, name, sp.Models, sp.TestModel, extra); err != nil {
			return UpstreamErr(err) // UpstreamErr 读 err.Error()：nil 也会进，成功时必须跳过
		}
		return nil
	})
	if err != nil {
		return nil, translateRemotePolicy(err)
	}
	spec, merr := json.Marshal(sp)
	if merr != nil {
		return nil, merr
	}
	if err := UpdateChannelEdit(wctx, orm, runtime.Box(), t.m.ChannelID, spec, key, by); err != nil {
		return nil, err
	}
	// 未能送达的站点标 config_dirty：reconcile 会按新 spec（密钥+附加配置）
	// 重推——密钥轮换不再静默丢失于离线站点。
	if len(pending) > 0 {
		if derr := MarkDirty(wctx, orm, t.m.ChannelID, pending, false, true, false); derr != nil {
			log.Printf("channel %d: mark config_dirty for %v: %v", t.m.ChannelID, pending, derr)
		}
	}
	s.audit(ctx, by, byName, "channel.edit", t.m.ChannelID,
		audit.Detail{"pools": len(t.lives), "pending": pending, "key_changed": key != "",
			"extra_changed": len(rawExtra) > 0, "test_model_changed": strings.TrimSpace(testModel) != ""})
	// pending：未能送达的站点（down 或缓存未及），如实带回给 API 层上报，
	// 不再静默成功——密钥轮换对离线站点未生效时操作者必须知道。
	return pending, nil
}

// translateRemotePolicy maps the remote platform's supplier-policy rejection
// (its fork refuses channel disable/delete for 登录凭据 accounts, the custom
// role=5 supplier role) to a clear Chinese 403 — instead of leaking the
// remote English original. Everything else passes through untouched.
func translateRemotePolicy(err error) error {
	var rej *newapi.Rejected
	if errors.As(err, &rej) && (strings.Contains(rej.Message, "Suppliers cannot") || strings.Contains(rej.Message, "manually disable")) {
		return errf(http.StatusForbidden, "远端平台不允许自助禁用/删除该渠道（供应商账号权限限制），请联系平台管理员处理")
	}
	return err
}

// applyStatus sets the status in one pool and confirms it took effect: new-api
// reports success without doing anything for a channel its memory cache has
// not learned yet (SYNC_FREQUENCY). l.c is the row read before the call.
func applyStatus(ctx context.Context, orm *gorm.DB, l live, status int, snapshotFor int) error {
	changed, err := l.pool.API.SetStatus(ctx, l.p.NewAPIID, status)
	if err != nil {
		return UpstreamErr(err)
	}
	if !changed && l.c.Status != status {
		return errf(http.StatusConflict, "渠道刚创建，new-api 尚未同步，请稍后再试")
	}
	recache(ctx, orm, l.pool, l.p.NewAPIID, l.c, func(c *newapi.Channel) { c.Status = status }, snapshotFor)
	return nil
}

// SoftDelete only marks the channel, so its logs and stats stay available for
// reconciliation and an admin can restore it. It is disabled everywhere first
// because new-api knows nothing of the mark and would keep routing to it; what
// is still being pushed is created disabled, and a pool not reached now is
// disabled by the push worker. It never calls new-api's DELETE.
func (s Service) SoftDelete(ctx context.Context, c Caller, channelID int, by int, byName string) ([]int64, error) {
	orm := runtime.Orm()
	t, err := s.operable(ctx, orm, c, channelID)
	if err != nil {
		return nil, err
	}
	wctx := withoutCancel(ctx)
	pending, err := t.fanOut(func(l live) error {
		if l.c.Status == 2 { // also replaces auto-disabled (3), which new-api may enable again by itself
			return nil
		}
		return applyStatus(wctx, orm, l, 2, t.m.ChannelID)
	})
	// 同 SetStatus：部分失败也先落 want_status=2 + status_dirty（未送达站点
	// 由 worker 补禁用——软删的渠道绝不能继续在远端路由）。
	if werr := SetWantStatus(wctx, orm, t.m.ChannelID, 2, pending); werr != nil {
		log.Printf("channel %d: persist want_status=2 after fan-out: %v", t.m.ChannelID, werr)
	}
	if err != nil {
		return nil, translateRemotePolicy(err)
	}
	if err := SoftDeleteChannel(wctx, orm, t.m.ChannelID, by); err != nil {
		if errors.Is(err, ErrNotFound) { // lost a race with another delete
			return nil, errf(http.StatusNotFound, "渠道不存在")
		}
		return nil, err
	}
	s.audit(ctx, by, byName, "channel.delete", t.m.ChannelID, audit.Detail{"orphan": len(t.lives) == 0})
	return pending, nil
}

// RetryPlacement starts a failed create again.
func (s Service) RetryPlacement(ctx context.Context, c Caller, channelID int, poolID int64, by int, byName string) error {
	orm := runtime.Orm()
	if _, err := s.lookup(ctx, orm, c, channelID); err != nil {
		return err
	}
	if err := RetryPlacement(ctx, orm, channelID, poolID); err != nil {
		if errors.Is(err, ErrNotFound) {
			return errf(http.StatusConflict, "该投放未失败，无法重试")
		}
		return err
	}
	s.audit(ctx, by, byName, "channel.placement_retry", channelID, audit.Detail{"pool_id": poolID})
	return nil
}

// Types lists what each enabled template fixes, so a channel type with several
// appears as many times. The channel always uses the template's own base URL.
// PoolID is the pool the template pushes to: the form picks the pool first and
// narrows this list by it. The template's upstream address (base_url) is an
// admin-side field: suppliers submit their own where the type demands one, so
// it never leaves the server for them.
func (s Service) Types(ctx context.Context, c Caller) ([]map[string]any, error) {
	ts, err := ListTemplates(ctx, runtime.Orm(), true)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, len(ts))
	for i, t := range ts {
		row := map[string]any{"type": t.ChannelType, "template_id": t.ID, "template_name": t.Name,
			"models": t.Models, "pool_id": t.PoolID,
			"group": t.Group, "priority": t.Priority, "weight": t.Weight}
		if t.Extra != nil {
			// 区域/版本不是机密，供应商需要它判断「模板已提供 other，区域
			// 可以不填」；其余 extra（请求头覆盖等）不出去。
			row["other"] = t.Extra.Other
		}
		if !c.Supplier {
			row["base_url"] = t.BaseURL
		}
		out[i] = row
	}
	return out, nil
}

// PoolNames lists every pool by id, name, whether it takes new channels and
// whether it is enabled (usable: no Reason), for the pool filters of any role
// (the portal has no /pools read; the channel form's pool select is this too).
func (s Service) PoolNames(ctx context.Context) []map[string]any {
	pools := runtime.Pools()
	out := []map[string]any{}
	if pools == nil {
		return out
	}
	// login-mode 站点标记（凭据为 用户名:密码）：其渠道受远端平台管控，
	// 禁用/删除会被远端拒绝——前端据此在渠道行上提示联系平台。
	loginPools := connection.LoginModePoolIDs(ctx, runtime.Orm(), runtime.Box())
	for _, p := range pools.List() {
		out = append(out, map[string]any{"id": p.ID, "name": p.Name, "accept_new": p.AcceptNew,
			"enabled": p.Reason == "", "login_mode": loginPools[p.ID]})
	}
	return out
}

func (s Service) audit(ctx context.Context, by int, byName, action string, target int, d audit.Detail) {
	if err := audit.Write(ctx, runtime.Orm(), audit.Record{ActorID: by, ActorName: byName, Action: action,
		Target: "channel", TargetID: itoa(target), Success: true, Detail: d}); err != nil {
		logf("audit %s: %v", action, err)
	}
}

func withoutCancel(ctx context.Context) context.Context { return context.WithoutCancel(ctx) }

func itoa(n int) string { return fmt.Sprintf("%d", n) }

func logf(format string, args ...any) { log.Printf(format, args...) }
