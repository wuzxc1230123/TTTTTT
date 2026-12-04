package service

import (
	"context"
	"errors"

	"github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/dto"
)

// Settlements answers a supplier's own reconciliation page: what their
// channels used, what part of that usage has been settled (the watermark
// bases' sum, face 口径), and what is pending (used minus settled — the
// unsettled consumption). The money actually paid stays in the payment rows.
type Settlements struct {
	service.Service
}

// Own answers the caller's own totals and payments. No role gate: anyone may
// read their own reconciliation -- a non-supplier simply has none (zeros).
func (e *Settlements) Own(ctx context.Context, c channels.Caller, out *dto.OwnSettlements) error {
	return reconciliationOf(ctx, e.Orm, c.UserID, out)
}

// reconciliationOf answers one supplier's settlement figures. Both the
// supplier's own page and the admin-side dialog run on it, so the two can
// never disagree. 已用 includes soft-deleted channels (their usage still
// owes); 已结 is the settled-consumption 口径 — the face sum of the family's
// SETTLED daily bills, not the payments' money sum; 待结 = 已用 − 已结
// （面额口径，含当日未出账尾差）——恒等式：待结 + 已结 = 累计消耗。
// 家族口径：账单按 familyUserIDs 展开（总代名下含其子供应商，每条账单
// 挂着它的 owner）；结账行按结算归属人（settleOwnerOf——子供应商的结账
// 流水记在其总代名下）读。
func reconciliationOf(ctx context.Context, orm *gorm.DB, userID int64, out *dto.OwnSettlements) error {
	family := familyUserIDs(ctx, orm, userID)
	settle := settleOwnerOf(ctx, orm, userID)
	var rows []models.Channel
	if err := orm.WithContext(ctx).Unscoped().Where("owner_user_id IN ?", family).Find(&rows).Error; err != nil {
		return err
	}
	var used float64
	for _, ch := range rows {
		if ch.CachedUsedQuota != nil {
			used += *ch.CachedUsedQuota
		}
	}
	out.UsedUsd = used * homeUnitUsd()
	out.SettledUsd = settledOf(ctx, orm, family)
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
	out.PendingUsd = pendingOf(ctx, orm, family) // 待结+已结=累计消耗的口径恒等式在 pendingOf 定义
	var asOf *int64
	for _, ch := range rows {
		if ch.CachedUpdatedAt != nil && (asOf == nil || *ch.CachedUpdatedAt > *asOf) {
			t := *ch.CachedUpdatedAt
			asOf = &t
		}
	}
	out.AsOf = asOf
	// 结账行：本人名下的行；子供应商再并入其结算归属人（总代）中覆盖了
	// 本方渠道的行（新版看账单、旧版看冻结明细）——归结到总代结算，子
	// 供应商在工作台能看到那些行（并仅限那些行）。
	pq := orm.WithContext(ctx).Where("user_id = ?", userID)
	if settle != userID {
		pq = pq.Or("user_id = ? AND (EXISTS (SELECT 1 FROM nasub_settle_bill b WHERE b.settlement_id = nasub_settlement.id AND b.owner_user_id = ?) "+
			"OR EXISTS (SELECT 1 FROM nasub_settlement_item i JOIN nasub_channel c ON c.id = i.channel_id WHERE i.settlement_id = nasub_settlement.id AND c.owner_user_id = ?))",
			settle, userID, userID)
	}
	var payments []models.Settlement
	if err := pq.Order("id DESC").Limit(200).Find(&payments).Error; err != nil {
		return err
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
