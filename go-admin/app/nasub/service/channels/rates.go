package channels

import (
	"context"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
)

// 折扣解析。折扣不落在渠道上：模板绑定「渠道分组」（nasub_channel_group，
// 可多个、同类型），结算价随**渠道的批次分组**走——提交时选定一个分组，
// 只在该分组的绑定模板里匹配，折扣与模型范围按该分组计；模板多绑定时渠
// 道折扣也跟提交所选分组，与账单口径一致。批次分组停用/悬空（分组已删）
// 或未绑定 = 面额 1。生效价 = 该渠道 owner 对其分组的最新一条「已通过」
// 特殊折扣申请（nasub_rate_apply，供应商发起、管理员审批，按分组）> 其
// 总代（create_by）的同分组申请（总代的折扣覆盖家族——子代理无需重复申
// 请）> 分组折扣 > 1。每日账单在记账时点冻结生效价（worker/daily.go），
// 结算的一切数字都来自冻结值，这里只服务列表展示与记账两处。

// GroupRateByTemplate answers each template's settle rate via its bound
// groups（渠道分组）。键 = 模板 id，值 = 绑定集合中首个**启用**分组的折扣
// （列表展示的默认口径；渠道实际生效价按其批次分组解析，见 EffectiveRates）。
// 未绑定、绑定全部停用或悬空（分组已删）的模板缺席 = 面额 1，由调用方兜
// 底。停用的分组视同未分组，与 checkTypeModels / 工作台折扣信息同规则。
func GroupRateByTemplate(ctx context.Context, orm *gorm.DB) (map[int64]float64, error) {
	var groups []models.ChannelGroup
	if err := orm.WithContext(ctx).Where("enabled = ?", true).Find(&groups).Error; err != nil {
		return nil, err
	}
	rate := make(map[int]float64, len(groups))
	for _, g := range groups {
		rate[g.Id] = g.SettleRate
	}
	var tpls []models.Template
	if err := orm.WithContext(ctx).Select("id", "group_ids").Find(&tpls).Error; err != nil {
		return nil, err
	}
	out := make(map[int64]float64, len(tpls))
	for _, t := range tpls {
		for _, gid := range GroupIdList(t.GroupIds) { // rate 只装启用分组：首个命中即首个启用绑定
			if r, ok := rate[gid]; ok {
				out[int64(t.Id)] = r
				break
			}
		}
	}
	return out, nil
}

// RateIndex is everything the batch-grain settle rate reads, loaded once per
// billing round: the enabled groups (rate and name) and, per (owner, group),
// the latest approved application — the same precedence EffectiveRates
// applies to a channel (owner's own approved application > its master
// agent's > the group's rate > 1), keyed by the batch's group instead of a
// template's. Unlike EffectiveRates, a display read that falls back to the
// face rate when a query fails, a failure here is returned: a bill priced at
// a fallback rate is a wrong bill. pending 记录冻结时点待审批的申请（owner
// 或其总代）——本张账单按现价冻结但现价可能变，结算弹窗据此标记。
type RateIndex struct {
	groups   map[int]models.ChannelGroup
	approved map[[2]int]float64
	pending  map[[2]int]bool
}

// LoadRateIndex reads the index a round resolves its rates against.
func LoadRateIndex(ctx context.Context, orm *gorm.DB) (*RateIndex, error) {
	var groups []models.ChannelGroup
	if err := orm.WithContext(ctx).Where("enabled = ?", true).Find(&groups).Error; err != nil {
		return nil, err
	}
	idx := &RateIndex{groups: make(map[int]models.ChannelGroup, len(groups)), approved: map[[2]int]float64{}, pending: map[[2]int]bool{}}
	for _, g := range groups {
		idx.groups[g.Id] = g
	}
	var rows []struct {
		Owner int
		Group int `gorm:"column:c_group"`
		Rate  float64
	}
	if err := orm.WithContext(ctx).Raw(`SELECT owner_user_id AS owner, channel_group_id AS c_group, rate
		FROM nasub_rate_apply WHERE status = ? ORDER BY id`, models.RateApplyApproved).Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, r := range rows { // id 序：后写覆盖 = 最新通过的申请生效
		idx.approved[[2]int{r.Owner, r.Group}] = r.Rate
	}
	var prows []struct {
		Owner int
		Group int `gorm:"column:c_group"`
	}
	if err := orm.WithContext(ctx).Raw(`SELECT owner_user_id AS owner, channel_group_id AS c_group
		FROM nasub_rate_apply WHERE status = ?`, models.RateApplyPending).Scan(&prows).Error; err != nil {
		return nil, err
	}
	for _, r := range prows {
		idx.pending[[2]int{r.Owner, r.Group}] = true
	}
	return idx, nil
}

// Of answers the effective settle rate of the group groupID for a batch of
// owner (admin is the owner's creator — its master agent, or itself), with
// the group's name. A group that is missing or disabled reads as ungrouped:
// the face rate, no name.
func (x *RateIndex) Of(owner, admin, groupID int) (rate float64, name string) {
	g, ok := x.groups[groupID]
	if !ok {
		return 1, ""
	}
	return approvedRate(x.approved, owner, admin, groupID, g.SettleRate), g.Name
}

// approvedRate is the one statement of the settle-rate precedence, shared by
// the bills' read (RateIndex.Of) and the lists' (EffectiveRates): the owner's
// own latest approved application for the group, else its master agent's when
// that is somebody else, else the group's own rate. A zero application is no
// application — rates are positive.
func approvedRate(approved map[[2]int]float64, owner, admin, groupID int, groupRate float64) float64 {
	if v, ok := approved[[2]int{owner, groupID}]; ok && v > 0 {
		return v
	}
	if admin > 0 && admin != owner {
		if v, ok := approved[[2]int{admin, groupID}]; ok && v > 0 {
			return v
		}
	}
	return groupRate
}

// HasPending answers whether the group groupID carried a pending rate
// application (owner's or its master agent's) at freeze time: the bill above
// was priced at the then-current rate, and an approval changes the NEXT bill,
// not this one — the settle dialog marks the row so nobody reads the old rate
// as final.
func (x *RateIndex) HasPending(owner, admin, groupID int) bool {
	if x == nil {
		return false
	}
	if _, ok := x.groups[groupID]; !ok {
		return false // 停用/悬空分组视同未分组：面价 1，其上的申请一并失效
	}
	if x.pending[[2]int{owner, groupID}] {
		return true
	}
	if admin > 0 && admin != owner {
		return x.pending[[2]int{admin, groupID}]
	}
	return false
}

// EffectiveRates answers each mapping's channel's effective settle rate.
// One read of the supply batches (the group each submission matched under),
// the templates (binding sets), the enabled groups' rates and the approved
// applications covers the whole set. It is a display read: a query that fails
// is logged and reads as nothing known, so the list still answers (at the
// face rate where it lacks a rate) — unlike LoadRateIndex, which prices
// bills and returns the failure.
func EffectiveRates(ctx context.Context, orm *gorm.DB, ms []Mapping) map[int]float64 {
	out := make(map[int]float64, len(ms))
	if len(ms) == 0 {
		return out
	}
	rc := rateContext{
		tplGroups:   templateGroups(ctx, orm),
		supplyGroup: supplyGroups(ctx, orm, ms),
		groupRate:   enabledGroupRates(ctx, orm),
		approved:    approvedRatesOf(ctx, orm, rateApplicants(ms)),
	}
	for _, m := range ms {
		out[m.ChannelID] = rc.of(m)
	}
	return out
}

// rateContext is what one EffectiveRates read gathered.
type rateContext struct {
	tplGroups   map[int64][]int    // 模板 → 绑定的分组集合
	supplyGroup map[int]int        // 批次 → 提交时选定的分组
	groupRate   map[int]float64    // 启用分组 → 折扣（停用组缺席 = 未分组）
	approved    map[[2]int]float64 // (申请人, 分组) → 最新通过的申请折扣
}

// templateGroups answers each template's binding groups. A failed read leaves
// the rows from before batches ungrouped.
func templateGroups(ctx context.Context, orm *gorm.DB) map[int64][]int {
	out := map[int64][]int{}
	ts, err := ListTemplates(ctx, orm, false)
	if err != nil {
		logf("effective rates templates: %v", err)
		return out
	}
	for _, t := range ts {
		out[t.ID] = t.GroupIDs
	}
	return out
}

// supplyGroups answers, for the batches among ms, the group each submission
// matched under.
func supplyGroups(ctx context.Context, orm *gorm.DB, ms []Mapping) map[int]int {
	out := map[int]int{}
	ids := make([]int, 0, len(ms))
	seen := map[int]bool{}
	for _, m := range ms {
		if m.SupplyID > 0 && !seen[m.SupplyID] {
			seen[m.SupplyID] = true
			ids = append(ids, m.SupplyID)
		}
	}
	if len(ids) == 0 {
		return out
	}
	var rows []struct {
		ID    int
		Group int `gorm:"column:group_id"`
	}
	if err := orm.WithContext(ctx).Model(&models.Supply{}).Select("id", "group_id").
		Where("id IN ?", ids).Scan(&rows).Error; err != nil {
		logf("effective rates supply groups: %v", err)
		return out
	}
	for _, r := range rows {
		out[r.ID] = r.Group
	}
	return out
}

// enabledGroupRates answers the enabled groups' rates. A disabled group is
// ungrouped — the whole group, the special applications on it included,
// stays out of pricing at the face rate (as in GroupRateByTemplate).
func enabledGroupRates(ctx context.Context, orm *gorm.DB) map[int]float64 {
	out := map[int]float64{}
	var groups []models.ChannelGroup
	if err := orm.WithContext(ctx).Where("enabled = ?", true).Find(&groups).Error; err != nil {
		logf("effective rates group rates: %v", err)
		return out
	}
	for _, g := range groups {
		out[g.Id] = g.SettleRate
	}
	return out
}

// rateApplicants lists the owners and master agents (the owner's creator;
// itself for a channel it uploaded) among ms — one query then covers both
// levels of a family.
func rateApplicants(ms []Mapping) []int64 {
	out := make([]int64, 0, len(ms))
	seen := map[int64]bool{}
	add := func(id int64) {
		if id > 0 && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	for _, m := range ms {
		add(m.OwnerUserID)
		add(m.AdminID)
	}
	return out
}

// approvedRatesOf answers, per (applicant, channel group), the latest
// approved application of the given owners: rows come back in id order, so
// the last write per pair is the latest — the one that wins.
func approvedRatesOf(ctx context.Context, orm *gorm.DB, owners []int64) map[[2]int]float64 {
	out := map[[2]int]float64{}
	if len(owners) == 0 {
		return out
	}
	var rows []struct {
		Owner int
		Group int `gorm:"column:c_group"`
		Rate  float64
	}
	if err := orm.WithContext(ctx).Raw(`SELECT owner_user_id AS owner, channel_group_id AS c_group, rate
		FROM nasub_rate_apply WHERE status = ? AND owner_user_id IN ? ORDER BY id`,
		models.RateApplyApproved, owners).Scan(&rows).Error; err != nil {
		logf("effective rates applies: %v", err)
		return out
	}
	for _, r := range rows { // id 序：后写覆盖 = 最新通过的申请生效
		out[[2]int{r.Owner, r.Group}] = r.Rate
	}
	return out
}

// of answers one channel's rate. It goes by the group its batch was submitted
// under (chosen at submission — the same basis as its bills); a row from
// before batches falls back to the first enabled group its template binds.
// No group, or a disabled or dangling one, is ungrouped: the face rate, and
// the applications on that group lapse with it.
func (rc rateContext) of(m Mapping) float64 {
	gid := 0
	if m.SupplyID > 0 {
		gid = rc.supplyGroup[m.SupplyID]
	}
	if gid <= 0 && m.TemplateID != nil {
		for _, id := range rc.tplGroups[*m.TemplateID] { // groupRate 只装启用分组：首个命中即首个启用绑定
			if _, ok := rc.groupRate[id]; ok {
				gid = id
				break
			}
		}
	}
	groupRate, ok := rc.groupRate[gid]
	if !ok {
		return 1
	}
	return approvedRate(rc.approved, int(m.OwnerUserID), int(m.AdminID), gid, groupRate)
}
