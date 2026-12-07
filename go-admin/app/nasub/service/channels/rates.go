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
	if v, ok := x.approved[[2]int{owner, groupID}]; ok && v > 0 {
		return v, g.Name
	}
	if admin > 0 && admin != owner {
		if v, ok := x.approved[[2]int{admin, groupID}]; ok && v > 0 {
			return v, g.Name
		}
	}
	return g.SettleRate, g.Name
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
// applications covers the whole set; rows come back in id order so the last
// write per (owner, channel group) pair is the latest approved application —
// the one that wins.
func EffectiveRates(ctx context.Context, orm *gorm.DB, ms []Mapping) map[int]float64 {
	out := make(map[int]float64, len(ms))
	if len(ms) == 0 {
		return out
	}
	// 渠道折扣按其批次的分组计（提交时选定，多绑定模板下与账单同口径）；
	// 无批次的存量行落回模板绑定集合的首个启用分组。
	tplGroups := map[int64][]int{}
	if ts, err := ListTemplates(ctx, orm, false); err != nil {
		logf("effective rates templates: %v", err)
	} else {
		for _, t := range ts {
			tplGroups[t.ID] = t.GroupIDs
		}
	}
	supplyGroup := map[int]int{}
	supplyIDs := make([]int, 0, len(ms))
	seenSupply := map[int]bool{}
	for _, m := range ms {
		if m.SupplyID > 0 && !seenSupply[m.SupplyID] {
			seenSupply[m.SupplyID] = true
			supplyIDs = append(supplyIDs, m.SupplyID)
		}
	}
	if len(supplyIDs) > 0 {
		var srows []struct {
			ID    int
			Group int `gorm:"column:group_id"`
		}
		if err := orm.WithContext(ctx).Model(&models.Supply{}).Select("id", "group_id").
			Where("id IN ?", supplyIDs).Scan(&srows).Error; err != nil {
			logf("effective rates supply groups: %v", err)
		} else {
			for _, r := range srows {
				supplyGroup[r.ID] = r.Group
			}
		}
	}
	// 启用分组的折扣：停用组视同未分组——整组（含其上的特殊折扣申请）
	// 不参与计价，面价 1（与 GroupRateByTemplate 同规则）
	groupRate := map[int]float64{}
	var groups []models.ChannelGroup
	if err := orm.WithContext(ctx).Where("enabled = ?", true).Find(&groups).Error; err != nil {
		logf("effective rates group rates: %v", err)
	} else {
		for _, g := range groups {
			groupRate[g.Id] = g.SettleRate
		}
	}
	// 候选申请人 = 渠道 owner ∪ 其 AdminID（=owner 的 create_by，即总代；
	// 自上号渠道两者相等）——一次查询覆盖家族两个层级。
	owners := make([]int64, 0, len(ms))
	seen := map[int64]bool{}
	add := func(id int64) {
		if id > 0 && !seen[id] {
			seen[id] = true
			owners = append(owners, id)
		}
	}
	for _, m := range ms {
		add(m.OwnerUserID)
		add(m.AdminID)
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
	}
	type ownerGroup struct {
		owner int
		group int
	}
	approved := make(map[ownerGroup]float64, len(rows))
	for _, r := range rows { // id 序：后写覆盖 = 最新通过的申请生效
		approved[ownerGroup{r.Owner, r.Group}] = r.Rate
	}
	for _, m := range ms {
		rate := 1.0
		gid := 0
		if m.SupplyID > 0 {
			gid = supplyGroup[m.SupplyID]
		}
		if gid <= 0 && m.TemplateID != nil {
			for _, id := range tplGroups[*m.TemplateID] { // groupRate 只装启用分组：首个命中即首个启用绑定
				if _, ok := groupRate[id]; ok {
					gid = id
					break
				}
			}
		}
		if gid > 0 {
			// 分组停用/绑定悬空 = 未分组：面价 1，其上的申请折扣一并失效
			if r, ok := groupRate[gid]; ok {
				rate = r
				// 子代理自己的申请优先（更贴近自己的渠道），否则总代的家族折扣。
				if v, ok := approved[ownerGroup{int(m.OwnerUserID), gid}]; ok && v > 0 {
					rate = v
				} else if m.AdminID > 0 && m.AdminID != m.OwnerUserID {
					if v, ok := approved[ownerGroup{int(m.AdminID), gid}]; ok && v > 0 {
						rate = v
					}
				}
			}
		}
		out[m.ChannelID] = rate
	}
	return out
}
