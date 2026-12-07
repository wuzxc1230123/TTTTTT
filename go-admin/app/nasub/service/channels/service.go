package channels

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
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
// Level/FamilyUserIDs carry the supplier's tier (供应商/总代/子供应商) and
// the family owner set — a master agent's scope covers its sub-suppliers'
// channels (家族经营), everyone else's is just their own.
type Caller struct {
	UserID        int64
	Username      string
	AllData       bool
	Supplier      bool
	Level         int
	FamilyUserIDs []int64
}

// scope is everything the caller may see, soft-deleted channels included: a
// supplier's channels (a master agent's = the whole family's), a scoped
// admin's own keys and their suppliers' channels, or all of them.
// Scope is the exported form of the caller's read scope (the store filter
// builders take it directly; tests outside the package assert on it).
func (c Caller) Scope() Filter {
	switch {
	case c.Supplier && len(c.FamilyUserIDs) > 0:
		return Filter{UserIDs: c.FamilyUserIDs}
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
	SettleRate    float64         `json:"settle_rate"` // 生效折扣：通过的分组折扣申请 > 分组折扣 > 1（EffectiveRates）
	TypeRate      float64         `json:"type_rate"`   // 分组折扣（渠道分组页配置；无挂模板/未入组为 1）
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
	// base_url 与覆盖/标签类基线，模型映射可看可改随回显下发）。
	// nil = 该渠道没有附加配置。
	EditExtra *newapi.Extra `json:"edit_extra,omitempty"`
	// EditSetting：spec 冻结的出口代理与 RPM（修改弹窗回填；供应商与管理
	// 员都可见）。池代理对供应商去掉凭据回显（maskPoolProxy）。nil = 未配置。
	EditSetting *SettingPublic `json:"edit_setting,omitempty"`
	// SpecMode/SpecMultiKeyMode/SpecGroup：spec 冻结的密钥模式、聚合策略与
	// 分组——表格配置详情展示用，非机密（密钥本身在密文列，永不回显）。
	SpecMode         string `json:"spec_mode,omitempty"`
	SpecMultiKeyMode string `json:"spec_multi_key_mode,omitempty"`
	SpecGroup        string `json:"spec_group,omitempty"`
	// SupplyID/SupplyCfg：所属上传主表行与其修改弹窗回填配置（提交表单
	// 原样：模型清单/模型映射/出口代理/RPM；密钥不落库所以没有密钥可带）。
	// SupplyCfg 为 nil = 批次行读不到（存量无主表渠道已由口径切换的迁移
	// 清掉，正常不该出现）。Proxy 是批次共用行的非密字段（与主表列表同一条
	// 防线），供应商可见自己的。
	SupplyID  int        `json:"supply_id"`
	SupplyCfg *SupplyCfg `json:"supply_config,omitempty"`
	// UploadedModels/SyncedModels 是两个模型口径列的读影：上传时冻结的
	// 交集（批次明细弹窗的「上传模型」列）与最近同步的现值。存量行列为
	// 空时回退 spec.models（未被改过范围的老行即真实交集）。
	UploadedModels string `json:"uploaded_models,omitempty"`
	SyncedModels   string `json:"synced_models,omitempty"`
}

// SupplyCfg is one 上传主表 row's edit-prefill config: what the channel 修改
// 弹窗 backfills（模型映射 · RPM · 代理 与模型候选）——提交时的表单原样，
// 与 SupplyRow 同一条防线（proxy 非密）。
type SupplyCfg struct {
	Models         string `json:"models"`
	ModelMapping   string `json:"model_mapping"`
	Proxy          string `json:"proxy,omitempty"`
	RpmLimit       int    `json:"rpm_limit"`
	RpmRampMinutes int    `json:"rpm_ramp_minutes"`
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

// supplyCfgs answers the batch rows' edit-prefill config by id: the 修改
// 弹窗's 模型映射 · RPM · 代理 (and model candidates) come from the 主表 —
// the submission's own form values. One query; missing rows are simply
// absent (old-path channels have no supply row).
func supplyCfgs(ctx context.Context, orm *gorm.DB, supplyIDs []int) map[int]*SupplyCfg {
	out := map[int]*SupplyCfg{}
	if len(supplyIDs) == 0 {
		return out
	}
	var rows []models.Supply
	if err := orm.WithContext(ctx).
		Select("id, models, model_mapping, proxy, rpm_limit, rpm_ramp_minutes").
		Where("id IN ?", supplyIDs).Find(&rows).Error; err != nil {
		logf("supply cfgs: %v", err)
		return out
	}
	for _, sp := range rows {
		out[sp.Id] = &SupplyCfg{Models: sp.Models, ModelMapping: sp.ModelMapping, Proxy: sp.Proxy,
			RpmLimit: sp.RpmLimit, RpmRampMinutes: sp.RpmRampMinutes}
	}
	return out
}

func item(c Caller, pools *connection.Pools, m Mapping, found map[PoolChannel]newapi.Channel, down map[PoolChannel]bool, tplNames map[int64]string, tplRates map[int64]float64, rates map[int]float64, cfgs map[int]*SupplyCfg) ListItem {
	t := resolve(m, found, down, pools)
	ch, exists := merged(pools, t)
	it := ListItem{Channel: ch, Label: m.Label, Exists: exists, DeletedAt: m.DeletedAt, TemplateID: m.TemplateID,
		PushState: pushState(m.Placements), Placements: placementsView(c, pools, m.Placements)}
	it.SupplyID = m.SupplyID
	if m.SupplyID > 0 {
		it.SupplyCfg = cfgs[m.SupplyID]
	}
	it.TypeRate = 1
	if m.TemplateID != nil {
		it.TemplateName = tplNames[*m.TemplateID]
		if r, ok := tplRates[*m.TemplateID]; ok && r > 0 {
			it.TypeRate = r
		}
	}
	// 生效折扣（通过的分组折扣申请 > 分组折扣 > 1）；解析缺席时随分组折扣显示。
	it.SettleRate = rates[m.ChannelID]
	if it.SettleRate <= 0 {
		it.SettleRate = it.TypeRate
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
	// 归属人对所有角色下发（工作台渠道列表的归属人列）；上游地址仍只对
	// 供应商隐藏（渠道 owner 自带的基础设施，供应商端永远留服务器侧）。
	it.Owner = &OwnerView{UserID: m.OwnerUserID, Username: m.OwnerUsername, AdminID: m.AdminID, AdminUsername: m.AdminUsername}
	if c.Supplier {
		it.BaseURL = nil // the channel's upstream address stays server-side
	}
	// spec 冻结的上号口径整行可读：密钥模式/聚合策略/分组是表格配置详情
	// 的非机密部分（密钥本身在密文列，永不回显）。
	sp := ParseSpec(m.Spec)
	it.SpecMode = sp.Mode
	it.SpecMultiKeyMode = sp.MultiKeyMode
	it.SpecGroup = sp.Group
	// 两个模型口径列：冻结交集为空（存量行）回退 spec.models；同步现值
	// 为空再回退冻结值——三个来源同源时字段一致，分叉只在编辑/同步之后。
	it.UploadedModels = cmp.Or(m.ModelsUpload, sp.Models)
	it.SyncedModels = cmp.Or(m.ModelsSynced, it.UploadedModels)
	// 修改弹窗的回填源：spec 里冻结的 extra（上号时的口径）。
	// 远端轻量读不带 other/settings，只有 spec 是完整的。供应商端不含
	// base_url（与 BaseURL 的隐藏同规则：留空即「不动」，编辑提交时不会
	// 带出去）；模型映射可看可改随回显带出，其余模板基线（状态码映射/
	// 覆盖/标签）不回显——那是管理员配置（header_override 可能含上游
	// 凭据），不随编辑泄漏。
	if sp.Extra != (newapi.Extra{}) {
		e := sp.Extra
		if c.Supplier {
			e = supplierEditExtra(e)
		}
		it.EditExtra = &e
		// 出口代理/RPM 对可编辑方回显。池代理的凭据在 List/Get 出口前被
		// maskPoolProxy 抹掉——它是平台的共享基础设施，不是 owner 自带的。
		if st := parseSettingPublic(sp.Extra.Setting); st != (SettingPublic{}) {
			it.EditSetting = &st
		}
	}
	return it
}

// supplierEditExtra narrows the edit prefill to the fields the supplier's
// form can set: the dynamic fields plus model_mapping（模板基线随上号冻结，
// 供应商可看可改）。其余模板基线 — status-code mapping, param/header
// overrides, tag, auto_ban — is operator-side and never echoes to a
// supplier, whatever submitted the channel.
func supplierEditExtra(e newapi.Extra) newapi.Extra {
	return newapi.Extra{Other: e.Other, Settings: e.Settings, OpenAIOrganization: e.OpenAIOrganization,
		ModelMapping: e.ModelMapping}
}

// overlayEditExtra merges an edit form's extra over the channel's frozen
// spec: the form owns the dynamic fields (other/settings/organization and
// Azure's base_url — it may clear them) and model_mapping（供应商可看可改，
// 表单值优先、空串清除）。The rest of the template baseline stays as the
// spec froze it — one key edit must not wipe the overrides the template
// configured.
func overlayEditExtra(spec, form newapi.Extra) newapi.Extra {
	form.StatusCodeMapping = spec.StatusCodeMapping
	form.HeaderOverride = spec.HeaderOverride
	form.ParamOverride = spec.ParamOverride
	form.AutoBan = spec.AutoBan
	form.Tag = spec.Tag
	// setting 归 RelayPolicy 专用字段管：extra 编辑永不携带或清掉它。
	form.Setting = spec.Setting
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
	// setting 不在 extra 编辑域（RelayPolicy 专用字段），一律保留 spec 值。
	form.Setting = spec.Setting
	return form
}

// ListQuery narrows the list: Name a fuzzy keyword match on the channel's own
// name or its batch's 名称 (主表 label — the batch is the query key, its
// channels come along through supply_id); PoolID the pool its placement sits
// in; TemplateID the shape it was submitted with; Type the channel type via
// its template (the workspace filters by type, not template); Status 1/2 the
// wanted state; UserID one supplier's channels — admins narrow freely (a
// master agent's id reads the whole family, matching the supplier page's
// family rollups), suppliers may only pick themselves or (master) a family
// member. The list is one active page (PageIndex/PageSize) — the page shows
// no deleted view.
type ListQuery struct {
	OwnerSelf  bool
	UserID     int64
	OwnerName  string
	Name       string
	PoolID     int64
	TemplateID int64
	SupplyID   int // 上传主表行：批次明细弹窗按它取子表渠道；0 = 不限
	Type       int
	Status     int
	PageIndex  int
	PageSize   int
}

// coversUser reports whether userID sits inside what the caller may already
// see: admins narrow anyone; suppliers only themselves or — for a master —
// a family member. The family set is the scope's own boundary, so a hit can
// never widen what List returns, only shrink it to one owner.
func (c Caller) coversUser(userID int64) bool {
	if !c.Supplier {
		return true
	}
	if userID == c.UserID {
		return true
	}
	return slices.Contains(c.FamilyUserIDs, userID)
}

// UsageSummary is the filter-wide 消耗合计 the page shows for settlement:
// every matching channel (all pages, not just the one shown), summed on the
// snapshot columns (cached_used_quota).
type UsageSummary struct {
	Count      int64   `json:"count"`           // channels behind the sum
	UsedDollar float64 `json:"used_dollar"`     // the sum in dollars (÷主站点 quota_per_unit)
	Stale      bool    `json:"stale,omitempty"` // true when the SUM failed: the figure is unknown, not zero
}

// List answers one page of the channels in the caller's scope, the merged
// view of each, how many there are altogether, the 消耗汇总 of the whole
// filter（结算口径，不只是本页） and the 上传主表 rows' 子表汇总（批次维度
// 的已用/已结/待结，见 SupplyRollup）。
func (s Service) List(ctx context.Context, c Caller, q ListQuery) ([]ListItem, int64, *UsageSummary, []SupplyRollup, error) {
	f := c.Scope()
	f.Name, f.ActiveOnly = strings.TrimSpace(q.Name), true
	f.PoolID = q.PoolID
	f.TemplateID = q.TemplateID
	f.SupplyID = q.SupplyID
	f.Type = q.Type
	f.Status = q.Status
	orm := runtime.Orm()
	if !c.Supplier {
		if q.OwnerSelf {
			f.OwnKeys = true
		}
		if q.UserID > 0 {
			// 总代按家族取（自己+名下子供应商）：供应商页的行合计与结账
			// 弹窗都是家族口径，渠道列表只列自有会与行上的数字自相矛盾；
			// 其余供应商仍按本人。
			f.UserIDs, f.UserID = adminOwnerSet(ctx, orm, q.UserID)
		}
		f.OwnerLike = strings.TrimSpace(q.OwnerName)
	} else if q.UserID > 0 {
		// 供应商也能按人收窄（子供应商管理页「名下渠道」弹窗），但只能在
		// 自己的可见集里挑：总代指名下家族成员，普通供应商指自己；越界
		// 直接拒绝而非静默放宽——可见范围始终由 Caller 划定。
		if !c.coversUser(q.UserID) {
			return nil, 0, nil, nil, errf(400, "user_id %d 不在可见范围", q.UserID)
		}
		f.UserID = q.UserID
	}
	var count int64
	if err := f.scope(orm.WithContext(ctx).Model(&models.Channel{})).Count(&count).Error; err != nil {
		return nil, 0, nil, nil, err
	}
	if q.PageSize > 0 {
		f.Limit = q.PageSize
		if q.PageIndex > 1 {
			f.Offset = (q.PageIndex - 1) * q.PageSize
		}
	}
	ms, err := Mappings(ctx, orm, f)
	if err != nil {
		return nil, 0, nil, nil, err
	}
	pools := runtime.Pools()
	found, down := rows(ms, pools)
	tplNames, tplRates := templateInfo(ctx, orm)
	rates := EffectiveRates(ctx, orm, ms)
	cfgs := map[int]*SupplyCfg{}
	for _, m := range ms {
		if m.SupplyID > 0 {
			cfgs[m.SupplyID] = nil
		}
	}
	ids := make([]int, 0, len(cfgs))
	for id := range cfgs {
		ids = append(ids, id)
	}
	cfgs = supplyCfgs(ctx, orm, ids)
	// 供应商不拿池代理的凭据（见 maskPoolProxy）；空表 = 不遮（管理员与非供应商）。
	proxyMask := map[string]bool{}
	if c.Supplier {
		proxyMask = supplierProxyMask(ctx, orm)
	}
	out := make([]ListItem, len(ms))
	for i, m := range ms {
		out[i] = item(c, pools, m, found, down, tplNames, tplRates, rates, cfgs)
		maskPoolProxy(&out[i], proxyMask)
	}
	// 消耗列按快照口径（同步日志聚合已下线）：渠道字段的 used_quota 由
	// new-api 批量刷盘滞后数分钟，item() 已换算美元（÷主站点
	// quota_per_unit）。个别站点部署的中继从不回写该列（恒 0，日志却照记），
	// worker 的快照轮对 0 值渠道改用站点日志汇总（/api/log/stat type=2）
	// 修正 placement 缓存行，列表/汇总/结算因此同源一致。
	// 平台管控标记：所属站点为登录凭据接入（用户名:密码）的渠道，其禁用/
	// 删除会被远端平台拒绝——与状态/连通性一样动态下发，前端状态列提示。
	managed := connection.LoginModePoolIDs(ctx, runtime.Orm(), runtime.Box())
	for i := range out {
		if managed[out[i].PoolID] {
			out[i].PlatformManaged = true
		}
	}
	return out, count, usageSummaryOf(ctx, orm, pools, f, count), supplyRollups(ctx, orm, pools, ms), nil
}

// adminOwnerSet resolves an admin-passed user_id into exactly one owner
// filter: a master agent's id reads the whole family (itself plus its
// sub-suppliers) — the supplier page's row totals and the settlement dialog
// are family-wide, so the channel list must not contradict them — anyone
// else narrows to that one account. UserIDs first, UserID second; the pair
// assigns Filter so exactly one form is ever set (see Filter's doc).
func adminOwnerSet(ctx context.Context, orm *gorm.DB, userID int64) ([]int64, int64) {
	if profileLevelOf(ctx, orm, userID) == models.LevelMaster {
		return familyUserIDs(ctx, orm, userID), 0
	}
	return nil, userID
}

// profileLevelOf reads the account's supplier tier (0 = not a supplier).
func profileLevelOf(ctx context.Context, orm *gorm.DB, userID int64) int {
	var level int
	if err := orm.WithContext(ctx).
		Raw(`SELECT level FROM nasub_portal_profile WHERE user_id = ?`, userID).
		Scan(&level).Error; err != nil {
		return 0
	}
	return level
}

// familyUserIDs answers the account's family owner set: a master agent's =
// itself plus its sub-suppliers, otherwise [self]. Same shape as
// service.familyUserIDs — that package imports this one, so the handful of
// lines are duplicated rather than reversing the dependency.
func familyUserIDs(ctx context.Context, orm *gorm.DB, userID int64) []int64 {
	out := []int64{userID}
	var ids []int
	if err := orm.WithContext(ctx).Raw(`SELECT u.user_id FROM sys_user u
		JOIN nasub_portal_profile p ON p.user_id = u.user_id
		WHERE p.level = ? AND u.create_by = ?`, models.LevelSub, userID).Scan(&ids).Error; err != nil {
		return out
	}
	for _, id := range ids {
		out = append(out, int64(id))
	}
	return out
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

// SupplyRollup is one 上传主表 (nasub_supply) row's 子表汇总 — 主表的
// 已用/已结/待结（美元），页面在渠道列表按提交批次展示。口径：
//   - 已用 used     = 子表渠道 cached_used_quota 合计 × 主站点换算（实时
//     现算，快照口径 worker 至多落后一个刷新轮）
//   - 已结 settlement = 已结算日账单面额合计（经渠道回链到批次，实时现算
//     ——金额三列都不落库，见 supplySettled/supplyAggregates）
//   - 待结 pending  = 已用 − 已结（读时计算；列表口径负残差截 0）
type SupplyRollup struct {
	ID       int     `json:"id"`
	Label    string  `json:"label"`
	Type     int     `json:"type"`
	Models   string  `json:"models"`
	KeyCount int     `json:"key_count"`
	Channels int64   `json:"channels"`   // 名下渠道数（含软删）
	Used     float64 `json:"used"`       // 已用（美元）
	Settled  float64 `json:"settlement"` // 已结（美元，账单现算）
	Pending  float64 `json:"pending"`    // 待结（美元）= 已用 − 已结
}

// supplyRollups aggregates the 上传主表 rows behind the page's channels.
// Aggregation failures degrade that rollup to zero-with-log（与 usage 的
// stale 同一哲学：列表不能因为一个统计列挂掉），not an error — the page's
// channel rows are intact.
func supplyRollups(ctx context.Context, orm *gorm.DB, pools *connection.Pools, ms []Mapping) []SupplyRollup {
	seen := map[int]struct{}{}
	ids := make([]int, 0, len(ms))
	for _, m := range ms {
		if m.SupplyID > 0 {
			if _, ok := seen[m.SupplyID]; !ok {
				seen[m.SupplyID] = struct{}{}
				ids = append(ids, m.SupplyID)
			}
		}
	}
	if len(ids) == 0 {
		return []SupplyRollup{}
	}
	var supplies []models.Supply
	if err := orm.WithContext(ctx).Where("id IN ?", ids).Order("id DESC").Find(&supplies).Error; err != nil {
		logf("supply rollups: %v", err)
		return []SupplyRollup{}
	}
	used, counts, err := supplyAggregates(ctx, orm, ids)
	if err != nil {
		logf("supply aggregates: %v", err)
	}
	settled := supplySettled(ctx, orm, ids)
	out := make([]SupplyRollup, 0, len(supplies))
	for _, sp := range supplies {
		usedUsd := snapshotDollar(pools, used[sp.Id])
		pending := usedUsd - settled[sp.Id]
		if pending < 0 { // 列表口径：预付结余不显示为负待结（工作台口径不截）
			pending = 0
		}
		out = append(out, SupplyRollup{ID: sp.Id, Label: sp.Label, Type: sp.Type, Models: sp.Models,
			KeyCount: sp.KeyCount, Channels: counts[sp.Id], Used: usedUsd,
			Settled: settled[sp.Id], Pending: pending})
	}
	return out
}

// supplyAggregates answers per-supply 消耗快照合计（含软删渠道——消耗事实
// 不随删除消失，所以 Unscoped）与渠道数，one grouped read. 子表渠道只记消耗：
// 已结不在渠道侧聚合，由 supplySettled 从账单现算（金额三列均不落库）。
func supplyAggregates(ctx context.Context, orm *gorm.DB, supplyIDs []int) (used map[int]float64, counts map[int]int64, err error) {
	used, counts = map[int]float64{}, map[int]int64{}
	var rows []struct {
		SupplyID int
		Quota    float64
		N        int64
	}
	if err = orm.WithContext(ctx).Unscoped().Model(&models.Channel{}).
		Select("supply_id, COALESCE(SUM(cached_used_quota), 0) AS quota, COUNT(*) AS n").
		Where("supply_id IN ?", supplyIDs).Group("supply_id").Scan(&rows).Error; err != nil {
		return nil, nil, err
	}
	for _, r := range rows {
		used[r.SupplyID], counts[r.SupplyID] = r.Quota, r.N
	}
	return used, counts, nil
}

// supplySettled answers each supply's 已结（美元）: the face sum of the
// SETTLED bills of the batch — 实时现算（金额三列均不落库）。批次口径的账单
// 按 supply_id 归批；口径切换前的渠道账单经渠道回链归到它所在的批次
// （渠道含软删：结算事实不随删除消失；账单即结算状态）。
func supplySettled(ctx context.Context, orm *gorm.DB, supplyIDs []int) map[int]float64 {
	out := map[int]float64{}
	if len(supplyIDs) == 0 {
		return out
	}
	var rows []struct {
		SupplyID int
		Settled  float64
	}
	// 读失败按 0 展示并留痕（与上面的聚合同一哲学：列表不能因为一个统计列
	// 挂掉）：已结显示为 0 时待结会虚高到已用全额，日志是核对时的线索。
	if err := orm.WithContext(ctx).Raw(`SELECT COALESCE(NULLIF(b.supply_id, 0), c.supply_id) AS supply_id,
			COALESCE(SUM(b.face_usd), 0) AS settled
		FROM nasub_settle_bill b LEFT JOIN nasub_channel c ON c.id = b.channel_id
		WHERE b.status = ? AND COALESCE(NULLIF(b.supply_id, 0), c.supply_id) IN ?
		GROUP BY COALESCE(NULLIF(b.supply_id, 0), c.supply_id)`,
		models.BillSettled, supplyIDs).Scan(&rows).Error; err != nil {
		logf("supply settled: %v", err)
	}
	for _, r := range rows {
		out[r.SupplyID] = r.Settled
	}
	return out
}

// templateInfo answers every template's name and its type's default settle
// rate (disabled ones too): the list shows a channel's effective rate next
// to its bound group's rate.
func templateInfo(ctx context.Context, orm *gorm.DB) (map[int64]string, map[int64]float64) {
	ts, err := ListTemplates(ctx, orm, false)
	if err != nil {
		logf("template names: %v", err)
		return map[int64]string{}, map[int64]float64{}
	}
	tplRate, err := GroupRateByTemplate(ctx, orm)
	if err != nil {
		logf("template group rates: %v", err)
		tplRate = map[int64]float64{}
	}
	names := make(map[int64]string, len(ts))
	rates := make(map[int64]float64, len(ts))
	for _, t := range ts {
		names[t.ID] = t.Name
		rates[t.ID] = tplRate[t.ID]
	}
	return names, rates
}

// channelGroupCatalog answers every 渠道分组 as one catalog row set: id →
// name、停用集合与模型范围。Types() 一次查询全要：名字/启停随模板行下发
// （查看弹窗等显示侧按 id 解析名字），范围给目录侧行级模型摘除——与匹配
// 定型（matchClaims）同口径：类型级停用与分组范围外的名字不进上号候选，
// 所见即所选；行仍按绑定分组全量展开（全量目录是显示侧的解析源）。
type groupCatalog struct {
	names    map[int]string
	disabled map[int]bool
	scope    map[int][]string
}

func channelGroupCatalog(ctx context.Context, orm *gorm.DB) groupCatalog {
	var gs []models.ChannelGroup
	if err := orm.WithContext(ctx).Select("id", "name", "enabled", "models").Find(&gs).Error; err != nil {
		logf("channel group catalog: %v", err)
		return groupCatalog{names: map[int]string{}, disabled: map[int]bool{}, scope: map[int][]string{}}
	}
	cat := groupCatalog{
		names:    make(map[int]string, len(gs)),
		disabled: make(map[int]bool),
		scope:    make(map[int][]string, len(gs)),
	}
	for _, g := range gs {
		cat.names[g.Id] = g.Name
		if !g.Enabled {
			cat.disabled[g.Id] = true
		}
		cat.scope[g.Id] = ModelList(g.Models)
	}
	return cat
}

// lookup resolves one channel in the caller's scope (ErrNotFound otherwise,
// confirming nothing about scope) as the pools have it now.
func (s Service) lookup(ctx context.Context, orm *gorm.DB, c Caller, channelID int) (target, error) {
	m, err := MappingOne(ctx, orm, channelID, c.Scope())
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
	rates := EffectiveRates(ctx, orm, []Mapping{t.m})
	var cfgs map[int]*SupplyCfg
	if t.m.SupplyID > 0 {
		cfgs = supplyCfgs(ctx, orm, []int{t.m.SupplyID})
	}
	it := item(c, pools, t.m, found, down, tplNames, tplRates, rates, cfgs)
	if c.Supplier {
		maskPoolProxy(&it, supplierProxyMask(ctx, orm))
	}
	return it, nil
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

// SetStatus sets the status the CAP way — 意图先行: want_status 与全部已建
// 投放的 status_dirty 先在同一事务里落库（本地消息表），同步推送只是其后
// 的 fast path——进程在提交后、推送前中断，worker 也会照 dirty 标志把站点
// 补到位，意图不丢。fast path 送达的站点随即撤旗（worker 不重复投递），
// 未送达的（down 池与失败池）保持 dirty 由推送服务收敛。
func (s Service) SetStatus(ctx context.Context, c Caller, channelID, status int, by int, byName string) ([]int64, error) {
	orm := runtime.Orm()
	t, err := s.operable(ctx, orm, c, channelID)
	if err != nil {
		return nil, err
	}
	if err := t.unreachable(); err != nil {
		return nil, err
	}
	if status != 1 && status != 2 {
		return nil, errf(http.StatusBadRequest, "status 只能为 1 或 2")
	}
	wctx := withoutCancel(ctx)
	if err := CommitWantStatus(wctx, orm, t.m.ChannelID, status); err != nil {
		return nil, err
	}
	var delivered []int64
	pending, err := t.fanOut(func(l live) error {
		if ferr := applyStatus(wctx, orm, l, status, t.m.ChannelID); ferr != nil {
			return ferr
		}
		delivered = append(delivered, l.pool.ID)
		return nil
	})
	if cerr := ClearDirtyPools(wctx, orm, t.m.ChannelID, delivered, true, false, false); cerr != nil {
		log.Printf("channel %d: clear status_dirty after fan-out: %v", t.m.ChannelID, cerr)
	}
	if err != nil {
		return nil, translateRemotePolicy(err)
	}
	s.audit(ctx, by, byName, "channel.status", t.m.ChannelID, audit.Detail{"to": status})
	return pending, nil
}

// SetKey replaces the channel's key on every live placement — 方案 B: the key
// is never stored, the new key exists only inside this request; a placement
// that was down at edit time keeps its old key until the key is submitted
// again while it is reachable. The SetStatus order (remote first, local
// bookkeeping after) still holds: the spec lands after the pushes.
// SetKey is the 修改：the key when one was given (empty = every site keeps
// its current credential), the type-additional config (extra) when the request carried
// any, and the test model for admins — the same rules the 上号 form
// enforces, via extraRules, so a channel edited later cannot drift past what
// onboarding allowed. An admin's edit form carries the whole extra (baseline
// fields included: present replaces, empty clears, absent keeps); a
// supplier's carries the dynamic fields only, the baseline staying whatever
// the spec froze — role is the rule, not the posted keys.
// RelayPolicy is the edit-time relay configuration patch: nil fields keep the
// channel's frozen value, provided ones replace it (empty string / 0 clears).
// The proxy and RPM ride outside extra on purpose — they are the supplier's
// relay infrastructure, composed into the channel's new-api setting by the
// service (never accepted as raw extra.setting).
// rawModels is the model-range patch（可用模型范围可改，撤销上号时的冻结
// 红线）：nil = not the form's business, keep the spec's frozen subset;
// present = validated by the same pickModels rule the 上号 form enforces
// (at least one, none outside the template, reordered by the template) and
// replaces spec.Models — the fan-out pushes it and pending placements ride
// along via the spec. The template is looked up among disabled ones too; a
// template gone entirely refuses the change (nothing left to validate
// against).
type RelayPolicy struct {
	Proxy          *string `json:"proxy,omitempty"`
	RpmLimit       *int    `json:"rpm_limit,omitempty"`
	RpmRampMinutes *int    `json:"rpm_ramp_minutes,omitempty"`
}

func (p RelayPolicy) present() bool {
	return p.Proxy != nil || p.RpmLimit != nil || p.RpmRampMinutes != nil
}

// SettingPublic is the supplier-visible slice of a channel's new-api setting:
// the egress proxy and RPM protection configured at submission (or later
// edits). It echoes only to callers allowed to edit the channel.
type SettingPublic struct {
	Proxy          string `json:"proxy,omitempty"`
	RpmLimit       int    `json:"rpm_limit,omitempty"`
	RpmRampMinutes int    `json:"rpm_ramp_minutes,omitempty"`
}

func parseSettingPublic(raw string) SettingPublic {
	var out SettingPublic
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &out)
	}
	return out
}

// poolProxyAddresses answers the addresses of every proxy in the pool as
// scheme://host[:port] — no credentials. A channel whose relay proxy is one
// of them carries the pool's credentials: 提交留空代理时平台按最少分配从池里
// 挑一台（assignPoolProxy），URL 连账号密码一起冻进渠道 setting。那是平台
// 的基础设施、全体供应商共用的一把钥匙，不是「渠道 owner 自带」的地址。
func poolProxyAddresses(ctx context.Context, orm *gorm.DB) (map[string]bool, error) {
	var rows []models.ProxyPoolItem
	if err := orm.WithContext(ctx).Select("scheme", "host").Where("deleted_at = 0").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(rows))
	for _, r := range rows {
		out[r.Scheme+"://"+r.Host] = true
	}
	return out, nil
}

// supplierProxyMask answers what a supplier's view masks against: the pool's
// addresses, or nil when they could not be read — nil masks every proxy that
// carries credentials, the closed side of a failed lookup.
func supplierProxyMask(ctx context.Context, orm *gorm.DB) map[string]bool {
	addresses, err := poolProxyAddresses(ctx, orm)
	if err != nil {
		logf("pool proxy addresses: %v", err)
		return nil
	}
	return addresses
}

// maskProxy strips the credentials off a proxy address, leaving
// scheme://host[:port]; anything without userinfo comes back as it was.
func maskProxy(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		return raw
	}
	u.User = nil
	return u.String()
}

// maskPoolProxy takes the pool's credentials out of a channel view before it
// reaches a supplier: a relay proxy with userinfo whose address is in mask
// (nil = every address) is echoed without it. The supplier still sees which
// proxy the channel uses and may replace or clear it — SetKey reads the
// masked form submitted back as "unchanged", so the round trip through the
// edit form cannot strip the credentials off the channel. An empty mask
// masks nothing (admins and non-suppliers see the full address).
func maskPoolProxy(it *ListItem, mask map[string]bool) {
	if it.EditSetting == nil || it.EditSetting.Proxy == "" {
		return
	}
	masked := maskProxy(it.EditSetting.Proxy)
	if masked != it.EditSetting.Proxy && (mask == nil || mask[masked]) {
		it.EditSetting.Proxy = masked
	}
}

func (s Service) SetKey(ctx context.Context, c Caller, channelID int, rawKey string, rawModels *string, rawExtra json.RawMessage, pol RelayPolicy, by int, byName string) ([]int64, error) {
	key := CleanKey(rawKey)
	if key == "" && rawModels == nil && len(rawExtra) == 0 && !pol.present() {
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
	if err := t.unreachable(); err != nil {
		return nil, err
	}
	sp := ParseSpec(t.m.Spec)
	// Azure 的三段式密钥（资源段|密钥|API版本）：先拆出纯密钥与渠道级的上游
	// 地址、API 版本——地址与版本随新密钥换装，是这两个字段的权威来源（编辑
	// 表单不再渲染它们，合并出的旧值以密钥覆盖）；key 为空（只改附加配置/
	// 出口/模型）时不动，留空 = 保持现值。资源段解析失败按 400 拒。
	keyBase, keyVer := "", ""
	if sp.Type == typeAzure && key != "" {
		pure, base, ver, perr := parseAzureKey(key)
		if perr != nil {
			return nil, perr
		}
		key = pure
		keyBase, keyVer = base, ver
	}
	// AWS Claude 代理形态的换密钥：密钥行含逗号即「密钥,BaseURL」——拆出纯
	// 密钥与渠道级 Base URL（白名单三个 AWS 官方地址），随密钥换装（同
	// Azure 三段式）；不含逗号按 Bedrock 形态原样（AK/SK 或 ABSK 系统探测）。
	awsKeyMode, keyBaseURL := "", ""
	if sp.Type == typeAWS && key != "" && strings.Contains(key, ",") {
		pure, base, perr := parseAwsClaudeProxyKey(key)
		if perr != nil {
			return nil, perr
		}
		key = pure
		awsKeyMode, keyBaseURL = "claude_proxy", base
	}
	extra := sp.Extra // 未提交 extra 时沿用 spec 里的现值（patch 重放无害）
	if len(rawExtra) > 0 {
		parsed, perr := newapi.ParseExtra(rawExtra)
		if perr != nil {
			return nil, errf(http.StatusBadRequest, "%s", perr)
		}
		// 与上号同一治理口径：代理/RPM 走编辑表单的专用字段（RelayPolicy），
		// 不接受客户端直接写 setting。
		if parsed.Setting != "" {
			return nil, errf(http.StatusBadRequest, "出口代理与 RPM 保护请用编辑表单的专用字段（proxy / rpm），不接受 extra.setting")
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
		// Azure：表单已不渲染地址与版本（都随三段式密钥走）。无新密钥的
		// extra 编辑按「留空 = 不动」回填渠道现值——提交里的空值是字段
		// 不存在的形状，不是要清掉；有新密钥则下面整体以密钥为准。
		if sp.Type == typeAzure && keyBase == "" {
			if strings.TrimSpace(merged.BaseURL) == "" {
				merged.BaseURL = sp.BaseURL
			}
			if strings.TrimSpace(merged.Other) == "" {
				merged.Other = sp.Extra.Other
			}
		}
		if keyBase != "" {
			merged.BaseURL, merged.Other = keyBase, keyVer
		}
		if keyBaseURL != "" {
			merged.BaseURL = keyBaseURL
		}
		out, oerr := extraRules(sp.Type, merged, sp.BaseURL, awsKeyMode)
		if oerr != nil {
			return nil, oerr
		}
		extra = out.extra
		sp.BaseURL = out.baseURL
		sp.Extra = extra
	}
	// 有新密钥：地址与版本无条件随密钥换装（覆盖上面从 spec/表单合出来的值）。
	if keyBase != "" {
		sp.BaseURL = keyBase
		sp.Extra.BaseURL = keyBase
		sp.Extra.Other = keyVer
		extra = sp.Extra
	}
	// AWS claude_proxy 换密钥：Base URL 随密钥行换装；bedrock 换密钥保持
	// 渠道级地址（sp.BaseURL 权威），只同步 extra 镜像。
	if keyBaseURL != "" {
		sp.BaseURL = keyBaseURL
		sp.Extra.BaseURL = keyBaseURL
		extra = sp.Extra
	}
	// 出口代理 / RPM：与 extra 同为 patch 语义——字段出现才改（nil = 不动），
	// 显式空 = 清除。值组合进渠道的 new-api setting（relay 出口）。
	var proxyWas, proxyNow string
	if pol.present() {
		cur := parseSettingPublic(sp.Extra.Setting)
		proxyWas = cur.Proxy
		if pol.Proxy != nil {
			// 掩码回显的往返：供应商拿到的是去掉凭据的池代理（maskPoolProxy），
			// 编辑表单原样提交回来 = 没改——照单全收会把凭据抹掉、把渠道的
			// 出口改坏。清空（空串）与换成别的地址都照常生效。
			submitted := strings.TrimSpace(*pol.Proxy)
			if cur.Proxy == "" || submitted != maskProxy(cur.Proxy) {
				cur.Proxy = submitted
			}
		}
		if pol.RpmLimit != nil {
			cur.RpmLimit = *pol.RpmLimit
		}
		if pol.RpmRampMinutes != nil {
			cur.RpmRampMinutes = *pol.RpmRampMinutes
		}
		if cur.Proxy != "" {
			if err := validRelayProxy(cur.Proxy); err != nil {
				return nil, err
			}
		}
		if cur.RpmLimit < 0 {
			return nil, errf(http.StatusBadRequest, "RPM 上限不能为负数")
		}
		if cur.RpmRampMinutes < 0 || cur.RpmRampMinutes > 60 {
			return nil, errf(http.StatusBadRequest, "RPM 爬坡时间须在 0–60 分钟")
		}
		if cur.RpmRampMinutes > 0 && cur.RpmLimit <= 0 {
			return nil, errf(http.StatusBadRequest, "配置了爬坡时间就必须启用 RPM 上限")
		}
		sp.Extra.Setting = composeSetting(cur.Proxy, cur.RpmLimit, cur.RpmRampMinutes)
		proxyNow = cur.Proxy
		// extra 是 sp.Extra 的值拷贝(上面的 rawExtra 分支),本块只改了
		// sp.Extra.Setting——不同步的话 fanOut 发的还是旧 setting:RPM/代理
		// 的修改会落本地 spec 却不推远端(reconcile 也不补,因为 config_dirty
		// 只对送达失败置位)。这里对齐,让远端与本轮落库的 spec 一致。
		extra = sp.Extra
	}
	// 可用模型范围：请求带了才改（nil = 不动）。校验与上号同一把尺子
	// （pickModels：至少一个、不出模板清单、按模板顺序回排），范围改动
	// 随 fan-out 推到全部在投站点，未送达的由 worker 按 spec 补推。
	if rawModels != nil {
		tpls, terr := ListTemplates(ctx, orm, false)
		if terr != nil {
			return nil, terr
		}
		var tplModels string
		for _, tp := range tpls {
			if t.m.TemplateID != nil && tp.ID == *t.m.TemplateID {
				tplModels = tp.Models
				break
			}
		}
		if strings.TrimSpace(tplModels) == "" {
			return nil, errf(http.StatusBadRequest, "渠道模板已删除或未配置模型，无法调整模型范围")
		}
		picked, perr := pickModels(tplModels, *rawModels)
		if perr != nil {
			return nil, perr
		}
		sp.Models = picked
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
		if err := l.pool.API.SetKey(wctx, l.p.NewAPIID, key, name, sp.Models, extra); err != nil {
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
	if err := UpdateChannelEdit(wctx, orm, t.m.ChannelID, spec, by); err != nil {
		return nil, err
	}
	// 出口换了：离开的那台池代理交回这条渠道的分配计数，接手的记上。
	movePoolProxyCount(wctx, orm, proxyWas, proxyNow)
	// 未能送达的站点标 config_dirty：reconcile 会按新 spec（附加配置与模型）
	// 重推——patch 不带 key 字段，站点保留其现有密钥（方案 B：密钥不落库，
	// 轮换的新密钥对当时离线的站点无法自动补达，恢复后需重新提交密钥）。
	if len(pending) > 0 {
		if derr := MarkDirty(wctx, orm, t.m.ChannelID, pending, false, true, false); derr != nil {
			log.Printf("channel %d: mark config_dirty for %v: %v", t.m.ChannelID, pending, derr)
		}
	}
	s.audit(ctx, by, byName, "channel.edit", t.m.ChannelID,
		audit.Detail{"pools": len(t.lives), "pending": pending, "key_changed": key != "",
			"extra_changed": len(rawExtra) > 0, "models_changed": rawModels != nil})
	// pending：未能送达的站点（down 或缓存未及），如实带回给 API 层上报，
	// 不再静默成功——密钥轮换对离线站点未生效时操作者必须知道。
	return pending, nil
}

// translateRemotePolicy maps the remote platform's supplier-policy rejection
// (its fork refuses channel disable/delete for 登录凭据 accounts, the custom
// role=5 supplier role) to a clear Chinese 403 — instead of leaking the
// remote English original. Everything else passes through untouched.
// 匹配两步走：fanOut 里的 applyStatus/SetKey 已先用 UpstreamErr 把
// *Rejected 转成了普通 502（errors.As 在这一步永远落空，英文原文直接漏给
// 操作员），所以拿到 *Rejected 用它的 Message，其余按错误文本兜底——
// UpstreamErr 的 errf 文本正是远端原话，关键字足以命中且足够特异。
func translateRemotePolicy(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	var rej *newapi.Rejected
	if errors.As(err, &rej) {
		msg = rej.Message
	}
	if strings.Contains(msg, "Suppliers cannot") || strings.Contains(msg, "manually disable") {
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
	recache(ctx, orm, l.pool, l.p.NewAPIID, l.c, func(c *newapi.Channel) { c.Status = status }, snapshotFor, nil)
	// 同步禁用 / 软删除成功后立即登记 20 分钟账单核对：同步路径不会置位
	// status_dirty，reconcile 不会触发；若不在此登记，最后几分钟延迟入账的
	// 消耗可能在下次全量扫描前就被 StaleDisabledIDs 压制而永久丢失。
	if status != 1 && snapshotFor > 0 {
		RegisterBillCheck(ctx, orm, l.pool.ID, l.p.NewAPIID, snapshotFor, "disabled", l.c.Name)
	}
	return nil
}

// SoftDelete only marks the channel, so its logs and stats stay available for
// reconciliation and an admin can restore it. It is disabled everywhere —
// new-api knows nothing of the mark and would keep routing to it; what is
// still being pushed is created disabled, and a pool not reached now is
// disabled by the push worker. It never calls new-api's DELETE.
// 与 SetStatus 同为意图先行（CAP）：want_status=2 + 全部投放 status_dirty
// 先同事务落库（软删的渠道绝不能继续在远端路由——即使进程随即中断，
// worker 也会补禁用），再落软删标记，推送只是其后的 fast path。
func (s Service) SoftDelete(ctx context.Context, c Caller, channelID int, by int, byName string) ([]int64, error) {
	orm := runtime.Orm()
	t, err := s.operable(ctx, orm, c, channelID)
	if err != nil {
		return nil, err
	}
	wctx := withoutCancel(ctx)
	if err := CommitWantStatus(wctx, orm, t.m.ChannelID, 2); err != nil {
		return nil, err
	}
	if err := SoftDeleteChannel(wctx, orm, t.m.ChannelID, by); err != nil {
		if errors.Is(err, ErrNotFound) { // lost a race with another delete
			return nil, errf(http.StatusNotFound, "渠道不存在")
		}
		return nil, err
	}
	var delivered []int64
	pending, err := t.fanOut(func(l live) error {
		if l.c.Status == 2 { // also replaces auto-disabled (3), which new-api may enable again by itself
			delivered = append(delivered, l.pool.ID)
			return nil
		}
		if ferr := applyStatus(wctx, orm, l, 2, t.m.ChannelID); ferr != nil {
			return ferr
		}
		delivered = append(delivered, l.pool.ID)
		return nil
	})
	if cerr := ClearDirtyPools(wctx, orm, t.m.ChannelID, delivered, true, false, false); cerr != nil {
		log.Printf("channel %d: clear status_dirty after delete fan-out: %v", t.m.ChannelID, cerr)
	}
	if err != nil {
		return nil, translateRemotePolicy(err)
	}
	s.audit(ctx, by, byName, "channel.delete", t.m.ChannelID, audit.Detail{"orphan": len(t.lives) == 0})
	return pending, nil
}

// RetryPlacement starts a failed create again. 站点禁用（accept_new=false）
// 时拒绝：ClaimJob 只认领 `accept_new = 1` 站点的新建投放，重试排进 disabled
// 站点会变成永远无人认领的 pending（静默死端，只有失联页可见）——宁可让
// 调用方当场拿到原因。down 站点不拦：pending 只是排队，worker 对其退避、
// 恢复后自动续推，不是死端。
func (s Service) RetryPlacement(ctx context.Context, c Caller, channelID int, poolID int64, by int, byName string) error {
	orm := runtime.Orm()
	if _, err := s.lookup(ctx, orm, c, channelID); err != nil {
		return err
	}
	if err := RetryPlacement(ctx, orm, channelID, poolID); err != nil {
		switch {
		case errors.Is(err, ErrNotFound):
			return errf(http.StatusConflict, "该投放未失败，无法重试")
		case errors.Is(err, ErrPoolNoNew):
			return errf(http.StatusConflict, "该渠道所在站点已停止接收新渠道，暂不能重试推送，请先启用站点")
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
// it never leaves the server for them. The advanced options' baselines travel
// the other way: 区域/模型映射不是机密（上号表单据此预填可编辑的默认值）。
// 模板出口代理同 base_url 一样不下发给供应商——它是运营方基础设施（可带
// 凭据），只作服务端推送/测试出口（spec.ProxySealed）；供应商表单的代理
// 从零起填自己的中继，上号时随 setting 冻结进渠道。
func (s Service) Types(ctx context.Context, c Caller) ([]map[string]any, error) {
	ts, err := ListTemplates(ctx, runtime.Orm(), true)
	if err != nil {
		return nil, err
	}
	// 站点禁用（accept_new=false）→ 其模板从上传表单的选择面整体退场：类型
	// 卡/分组/模型级联随之收窄（「站点禁用→模板不可选」）。down 站点（连接
	// 故障，瞬态）不在此列——模板仍可选，提交时有「站点暂时不可用」的重试
	// 语义；提交侧 createMatched 的按命中校验保留作竞态兜底。
	disabled, err := DisabledPoolIDs(ctx, runtime.Orm())
	if err != nil {
		return nil, err
	}
	ts = FilterTemplatesTakingNew(ts, disabled)
	// 分组级联（上传表单）：group_id/group_name 随模板行下发，前端按它把
	// 同分类的模板聚成分组选项、模型候选收窄到所选分组——匹配口径（后端
	// createMatched 的 GroupID 过滤）与此处所见一致。模板可绑多个分组（同
	// 类型集合）：每个绑定分组展开一行，同一模板在其每个分组下都可选、都
	// 参与 createMatched 的匹配；未绑定的存量行仍发一行 group_id=0。
	// group_enabled 随行标记分组启停：停用组行照发（查看弹窗按 group_id 解
	// 析分组名、渠道编辑弹窗按模板找基线，都要全量目录），上传级联按它过
	// 滤——停用组在上号页不可见亦不可选，提交侧 enabled 校验兜底竞态。
	// 行级 models 按 matchClaims 同口径摘除（类型级停用 + 该绑定分组的范围
	// 交集，停用组行不摘也无人可选）——同一模板在不同分组下候选随口径收
	// 窄，所见即所选；匹配定型侧同口径兜底存量行。
	cat := channelGroupCatalog(ctx, runtime.Orm())
	tdisabled, err := typeDisabledByType(ctx, runtime.Orm())
	if err != nil {
		// 读不到停用名单就不出目录：照发等于把停用模型当可选（提交侧同样拒）。
		return nil, err
	}
	out := make([]map[string]any, 0, len(ts))
	for _, t := range ts {
		gids := t.GroupIDs
		if len(gids) == 0 {
			gids = []int{0}
		}
		for _, gid := range gids {
			row := map[string]any{"type": t.ChannelType, "template_id": t.ID, "template_name": t.Name,
				"models":  matchClaims(t.Models, tdisabled[t.ChannelType], cat.scope[gid]),
				"pool_id": t.PoolID,
				"group":   t.Group, "group_id": gid, "group_name": cat.names[gid],
				"group_enabled": !cat.disabled[gid],
				"priority":      t.Priority, "weight": t.Weight}
			if t.Extra != nil {
				row["other"] = t.Extra.Other
				row["model_mapping"] = t.Extra.ModelMapping
			}
			if !c.Supplier {
				// 模板出口代理（socks5）：管理员侧表单才带入（解密失败按未配置
				// 处理）；供应商不下发，代理与 base_url 同一防线。
				if len(t.ProxySealed) > 0 && runtime.Box() != nil {
					if plain, perr := runtime.Box().ChannelKey.Open(ProxyField, t.ProxySealed); perr == nil {
						row["proxy"] = string(plain)
					}
				}
				row["base_url"] = t.BaseURL
			}
			out = append(out, row)
		}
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
