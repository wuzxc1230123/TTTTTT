package service

import (
	"context"
	"errors"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/dto"
)

// reconciliationOf answers one supplier's settlement figures. The admin-side
// dialog and the statement export run on it, so they can never disagree.
// 已用 includes soft-deleted channels (their usage still
// owes) and is one SQL aggregate over the family's snapshots — never a load
// of every channel row; 已结 is the settled-consumption 口径 — the face sum of
// the family's SETTLED bills, not the payments' money sum; 待结 = 已用 − 已结
// （面额口径，含当日未出账尾差）——恒等式：待结 + 已结 = 累计消耗。
// 家族口径：账单按 familyUserIDs 展开（总代名下含其子供应商，每条账单
// 挂着它的 owner）；结账行按结算归属人（settleOwnerOf——子供应商的结账
// 流水记在其总代名下）读。
func reconciliationOf(ctx context.Context, orm *gorm.DB, userID int64, out *dto.OwnSettlements) error {
	family := familyUserIDs(ctx, orm, userID)
	settle := settleOwnerOf(ctx, orm, userID)
	var snap struct {
		Quota float64
		AsOf  *int64
	}
	if err := orm.WithContext(ctx).Unscoped().Model(&models.Channel{}).
		Where("owner_user_id IN ?", family).
		Select("COALESCE(SUM(cached_used_quota), 0) AS quota, MAX(cached_updated_at) AS as_of").
		Scan(&snap).Error; err != nil {
		return err
	}
	out.UsedUsd = snap.Quota * homeUnitUsd()
	out.SettledUsd = settledOf(ctx, orm, family)
	out.PendingUsd = out.UsedUsd - out.SettledUsd // 待结+已结=累计消耗的口径恒等式
	out.AsOf = snap.AsOf
	// 最近一次结账：模型化扫描（MAX() 的裸列在 sqlite 里是字符串，无法
	// 直接扫 time.Time——排序后取第一行让 gorm 做字段转换）。
	var lastPay models.Settlement
	if err := orm.WithContext(ctx).Where("user_id = ?", settle).
		Order("created_at DESC").First(&lastPay).Error; err == nil {
		t := lastPay.CreatedAt.Unix()
		out.LastSettledAt = &t
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	// 结账行：本人名下的行；子供应商再并入其结算归属人（总代）中覆盖了
	// 本方渠道的行（新版看账单、旧版看冻结明细）——归结到总代结算，子
	// 供应商在工作台能看到那些行（并仅限那些行）。
	pq := orm.WithContext(ctx).Where("user_id = ?", userID)
	if settle != userID {
		pq = pq.Or("user_id = ? AND (EXISTS (SELECT 1 FROM nasub_settle_bill b WHERE b.settlement_id = nasub_settlement.id AND b.owner_user_id = ?) "+
			"OR EXISTS (SELECT 1 FROM nasub_settlement_item i JOIN nasub_channel c ON c.id = i.channel_id WHERE i.settlement_id = nasub_settlement.id AND c.owner_user_id = ?))",
			settle, userID, userID)
	}
	// 结账行流水分页读完（statementPaymentPage，与对账单流水同一套）：
	// 明细喂给查看方，Limit 的静默截断会让「结账记录」悄悄丢掉更早的行
	// ——合计是 SQL 聚合本就正确，明细也必须完整。id 游标翻到空页必停，
	// 不设总量上限。
	var payments []models.Settlement
	lastID := 0
	for {
		var page []models.Settlement
		q := pq
		if lastID > 0 {
			q = q.Where("id < ?", lastID)
		}
		if err := q.Order("id DESC").Limit(statementPaymentPage).Find(&page).Error; err != nil {
			return err
		}
		if len(page) == 0 {
			break
		}
		payments = append(payments, page...)
		lastID = page[len(page)-1].Id
	}
	// 冲销行与原行同属一个账号，按归属人读。
	revs := reversalSums(ctx, orm, settle)
	out.Payments = make([]dto.SettlementRow, len(payments))
	for i, p := range payments {
		var paidAt *int64
		if p.PaidAt != nil {
			t := p.PaidAt.Unix()
			paidAt = &t
		}
		out.Payments[i] = dto.SettlementRow{Id: p.Id, AmountUsd: p.AmountUsd,
			UsedUsd: p.UsedUsd, SettleUsd: p.SettleUsd, ExchangeRate: p.ExchangeRate, Note: p.Note,
			PaidAt: paidAt, ReversesId: p.ReversesId, Reversed: revs[p.Id], CreatedAt: p.CreatedAt.Unix()}
	}
	return nil
}

// reversalSums answers how much of each original row (reverses_id) has been
// reversed so far — a positive 额度 (reversal rows are negative, so the sum
// is negated); net = amount − this. Only rows of userID count: a reversal
// always targets a row of the same supplier.
func reversalSums(ctx context.Context, orm *gorm.DB, userID int64) map[int]float64 {
	type row struct {
		ReversesId int
		Sum        float64
	}
	var rows []row
	if err := orm.WithContext(ctx).Model(&models.Settlement{}).
		Where("user_id = ? AND reverses_id > 0", userID).
		Select("reverses_id, COALESCE(-SUM(amount_usd), 0) AS sum").
		Group("reverses_id").Scan(&rows).Error; err != nil {
		return map[int]float64{}
	}
	out := make(map[int]float64, len(rows))
	for _, r := range rows {
		out[r.ReversesId] = r.Sum
	}
	return out
}
