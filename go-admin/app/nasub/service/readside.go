package service

import (
	"context"
	"time"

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
// owes); 已结 is the settled-consumption 口径 — the sum of the channels'
// watermark bases (已结算覆盖的消耗累计, face), not the payments' money sum,
// 待结 is the money 口径 — Σ per-channel unsettled increment at
// its current rate, the same figure the settle dialog shows.
func reconciliationOf(ctx context.Context, orm *gorm.DB, userID int64, out *dto.OwnSettlements) error {
	var rows []models.Channel
	if err := orm.WithContext(ctx).Unscoped().Where("owner_user_id = ?", userID).Find(&rows).Error; err != nil {
		return err
	}
	var used float64
	for _, ch := range rows {
		if ch.CachedUsedQuota != nil {
			used += *ch.CachedUsedQuota
		}
	}
	out.UsedUsd = used * homeUnitUsd()
	out.SettledUsd = settledOf(ctx, orm, int(userID))
	var agg struct {
		Last *time.Time
	}
	if err := orm.WithContext(ctx).Model(&models.Settlement{}).Where("user_id = ?", userID).
		Select("MAX(created_at) AS last").Scan(&agg).Error; err != nil {
		return err
	}
	if agg.Last != nil {
		t := agg.Last.Unix()
		out.LastSettledAt = &t
	}
	out.PendingUsd = pendingOf(ctx, orm, int(userID))
	var asOf *int64
	for _, ch := range rows {
		if ch.CachedUpdatedAt != nil && (asOf == nil || *ch.CachedUpdatedAt > *asOf) {
			t := *ch.CachedUpdatedAt
			asOf = &t
		}
	}
	out.AsOf = asOf
	var payments []models.Settlement
	if err := orm.WithContext(ctx).Where("user_id = ?", userID).Order("id DESC").Limit(200).Find(&payments).Error; err != nil {
		return err
	}
	revs := reversalSums(ctx, orm, userID)
	out.Payments = make([]dto.SettlementRow, len(payments))
	for i, p := range payments {
		var paidAt *int64
		if p.PaidAt != nil {
			t := p.PaidAt.Unix()
			paidAt = &t
		}
		out.Payments[i] = dto.SettlementRow{Id: p.Id, AmountUsd: p.AmountUsd, Note: p.Note,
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



