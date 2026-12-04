package channels

import (
	"context"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
)

// 折扣解析。折扣不落在渠道上：模板绑定「渠道分组」（nasub_channel_group），
// 结算价随绑定走——一个渠道类型可挂多个分组（多套口径），折扣按各自绑定
// 计；未绑定分组（存量行）或绑定了停用分组 = 面额 1。生效价 = 该渠道
// owner 对其绑定分组的最新一条「已通过」特殊折扣申请（nasub_rate_apply，
// 供应商发起、管理员审批，按分组）> 其总代（create_by）的同分组申请
//（总代的折扣覆盖家族——子代理无需重复申请）> 绑定分组折扣 > 1。每日账单
// 在记账时点冻结生效价（worker/daily.go），结算的一切数字都来自冻结值，
// 这里只服务列表展示与记账两处。

// GroupRateByTemplate answers each template's settle rate via its bound
// group（渠道分组）。键 = 模板 id；未绑定分组、绑定了停用分组或绑定悬空
// （分组已删）的模板缺席 = 面额 1，由调用方兜底。停用的分组视同未分组，
// 与 checkTypeModels / 工作台折扣信息同规则。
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
	if err := orm.WithContext(ctx).Select("id", "group_id").Find(&tpls).Error; err != nil {
		return nil, err
	}
	out := make(map[int64]float64, len(tpls))
	for _, t := range tpls {
		if t.GroupId > 0 {
			if r, ok := rate[t.GroupId]; ok {
				out[int64(t.Id)] = r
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
// a fallback rate is a wrong bill.
type RateIndex struct {
	groups   map[int]models.ChannelGroup
	approved map[[2]int]float64
}

// LoadRateIndex reads the index a round resolves its rates against.
func LoadRateIndex(ctx context.Context, orm *gorm.DB) (*RateIndex, error) {
	var groups []models.ChannelGroup
	if err := orm.WithContext(ctx).Where("enabled = ?", true).Find(&groups).Error; err != nil {
		return nil, err
	}
	idx := &RateIndex{groups: make(map[int]models.ChannelGroup, len(groups)), approved: map[[2]int]float64{}}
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

// EffectiveRates answers each mapping's channel's effective settle rate.
// One read of the templates (bound group), the enabled groups' rates and the
// approved applications covers the whole set; rows come back in id order so
// the last write per (owner, channel group) pair is the latest approved
// application — the one that wins.
func EffectiveRates(ctx context.Context, orm *gorm.DB, ms []Mapping) map[int]float64 {
	out := make(map[int]float64, len(ms))
	if len(ms) == 0 {
		return out
	}
	tplGroup := map[int64]int{}
	if ts, err := ListTemplates(ctx, orm, false); err != nil {
		logf("effective rates templates: %v", err)
	} else {
		for _, t := range ts {
			tplGroup[t.ID] = t.GroupID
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
		if m.TemplateID != nil {
			// 分组停用/绑定悬空 = 未分组：面价 1，其上的申请折扣一并失效
			if gid := tplGroup[*m.TemplateID]; gid > 0 {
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
		}
		out[m.ChannelID] = rate
	}
	return out
}
