package service

import (
	"context"
	"time"

	"github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/dto"
)

// Settlements answers a supplier's own reconciliation page: what their
// channels used, what was paid, what is pending (used minus the payments'
// sum — negative means paid ahead). used is the log store's live per-channel
// sums (消耗实时更新, as fresh as the pool's sync interval), the snapshot
// columns the fallback when the log store is down.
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
// owes); 已结 is the SUM of the payment rows — each row is one payment's
// amount (增量口径), so sums and period filters stay meaningful.
func reconciliationOf(ctx context.Context, orm *gorm.DB, userID int64, out *dto.OwnSettlements) error {
	var rows []models.Channel
	if err := orm.WithContext(ctx).Unscoped().Where("owner_user_id = ?", userID).Find(&rows).Error; err != nil {
		return err
	}
	if total, live := channels.LiveUsageOf(ctx, orm, runtime.Pools(), userID); live {
		out.UsedUsd = float64(total) * homeUnitUsd()
	} else {
		var used float64
		for _, ch := range rows {
			if ch.CachedUsedQuota != nil {
				used += *ch.CachedUsedQuota
			}
		}
		out.UsedUsd = used * homeUnitUsd()
	}
	var agg struct {
		Sum  float64
		Last *time.Time
	}
	if err := orm.WithContext(ctx).Model(&models.Settlement{}).Where("user_id = ?", userID).
		Select("COALESCE(SUM(amount_usd), 0) AS sum, MAX(created_at) AS last").Scan(&agg).Error; err != nil {
		return err
	}
	out.SettledUsd = agg.Sum
	if agg.Last != nil {
		t := agg.Last.Unix()
		out.LastSettledAt = &t
	}
	out.PendingUsd = out.UsedUsd - out.SettledUsd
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

// AuditLogs answers the module's own trail: a supplier their own actions
// (view.* excluded, no forwarding chain or user agent), an admin anything
// with the filters. In go-admin, sys_operate_log keeps the API view; this is
// the domain's (design doc §4.8).
type AuditLogs struct {
	service.Service
}

// List answers audit rows for the caller.
func (e *AuditLogs) List(ctx context.Context, c channels.Caller, q dto.AuditQuery, out *[]models.AuditLog, count *int64) error {
	db := e.Orm.WithContext(ctx).Model(&models.AuditLog{})
	if c.Supplier {
		db = db.Where("actor_id = ?", c.UserID).Where("action NOT LIKE ?", "view.%")
	} else {
		if q.Action != "" {
			db = db.Where("action LIKE ?", q.Action+"%")
		}
		if q.Actor != "" {
			db = db.Where("actor_name LIKE ?", "%"+q.Actor+"%")
		}
		if q.Success != nil {
			db = db.Where("success = ?", *q.Success)
		}
		if q.IP != "" {
			db = db.Where("ip LIKE ?", q.IP+"%")
		}
	}
	if err := db.Order("id DESC").Limit(q.Limit()).Offset(q.Offset()).Find(out).Limit(-1).Offset(-1).Count(count).Error; err != nil {
		return err
	}
	if c.Supplier { // no forwarding chain or user agent on a supplier's rows
		for i := range *out {
			(*out)[i].ForwardedFor, (*out)[i].UserAgent = "", ""
		}
	}
	return nil
}

var _ = gorm.ErrRecordNotFound
