package channels

import (
	"context"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
)

// 折扣解析。渠道表不再保存折扣列：生效价 = 该渠道 owner 对其模板的最新
// 一条「已通过」特殊折扣申请（nasub_rate_apply，供应商发起、管理员审批）
// > 其总代的同模板申请（总代的折扣覆盖家族——子代理无需重复申请）>
// 模板价 > 1。每日账单在记账时点冻结生效价（worker/daily.go），结算的
// 一切数字都来自冻结值，这里只服务列表展示与记账两处。

// EffectiveRates answers each mapping's channel's effective settle rate.
// One read of the templates and one of the approved applications covers the
// whole set; rows come back in id order so the last write per (owner,
// template) pair is the latest approved application — the one that wins.
func EffectiveRates(ctx context.Context, orm *gorm.DB, ms []Mapping) map[int]float64 {
	out := make(map[int]float64, len(ms))
	if len(ms) == 0 {
		return out
	}
	tplRates := map[int64]float64{}
	if ts, err := ListTemplates(ctx, orm, false); err != nil {
		logf("effective rates templates: %v", err)
	} else {
		for _, t := range ts {
			tplRates[t.ID] = t.SettleRate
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
		Owner    int
		Template int64
		Rate     float64
	}
	if err := orm.WithContext(ctx).Raw(`SELECT owner_user_id AS owner, template_id AS template, rate
		FROM nasub_rate_apply WHERE status = ? AND owner_user_id IN ? ORDER BY id`,
		models.RateApplyApproved, owners).Scan(&rows).Error; err != nil {
		logf("effective rates applies: %v", err)
	}
	type ownerTpl struct {
		owner    int
		template int64
	}
	approved := make(map[ownerTpl]float64, len(rows))
	for _, r := range rows { // id 序：后写覆盖 = 最新通过的申请生效
		approved[ownerTpl{r.Owner, r.Template}] = r.Rate
	}
	for _, m := range ms {
		rate := 1.0
		if m.TemplateID != nil {
			if r, ok := tplRates[*m.TemplateID]; ok && r > 0 {
				rate = r
			}
			// 子代理自己的申请优先（更贴近自己的渠道），否则总代的家族折扣。
			if v, ok := approved[ownerTpl{int(m.OwnerUserID), *m.TemplateID}]; ok && v > 0 {
				rate = v
			} else if m.AdminID > 0 && m.AdminID != m.OwnerUserID {
				if v, ok := approved[ownerTpl{int(m.AdminID), *m.TemplateID}]; ok && v > 0 {
					rate = v
				}
			}
		}
		out[m.ChannelID] = rate
	}
	return out
}
