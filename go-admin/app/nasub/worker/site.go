package worker

import (
	"context"
	"errors"
	"log"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/dataalert"
	"go-admin/app/nasub/service/dial"
)

// siteLoop keeps the site side fresh between saves: openPool reads the unit
// once at open and retryLoop only touches pools that are down, so without
// this a healthy pool's quota_per_unit drifts until the next reload. Errors
// only log — bringing pools back is retryLoop's job. The in-memory Pool keeps
// its old unit until the pool reopens or reloads; the alert and the row do
// not wait for that. The rhythm is Tunables.SiteEvery
// (extend.nasub.siteevery, default 5 min).
func siteLoop(ctx context.Context, orm *gorm.DB) {
	t := time.NewTicker(runtime.Tune().SiteEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			siteRound(ctx, orm)
		}
	}
}

// siteRound probes every live pool's status for its quota-per-unit and
// compares it with the stored row: a drop (past dataalert.Dropped's
// tolerance) files an alert, a value back at or above the open row's baseline
// closes it, and any change is persisted the way openPool persists it. A
// dialect that publishes no unit (dial.ErrUnsupported) is skipped silently.
func siteRound(ctx context.Context, orm *gorm.DB) {
	pools := runtime.Pools()
	if pools == nil {
		return
	}
	live := pools.List()
	ids := make([]int64, 0, len(live))
	for _, p := range live {
		if p.Reason == "" && p.API != nil {
			ids = append(ids, p.ID)
		}
	}
	if len(ids) == 0 {
		return
	}
	var rows []models.Pool
	if err := orm.WithContext(ctx).Where("id IN ?", ids).Find(&rows).Error; err != nil {
		log.Printf("site pass: read pools: %v", err)
		return
	}
	byID := make(map[int64]models.Pool, len(rows))
	for _, r := range rows {
		byID[int64(r.Id)] = r
	}
	open := dataalert.OpenMap(ctx, orm, dataalert.KindQuotaPerUnitDrop, ids)
	for _, p := range live {
		if ctx.Err() != nil {
			break
		}
		if p.Reason != "" || p.API == nil {
			continue
		}
		row, ok := byID[p.ID]
		if !ok {
			continue
		}
		pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		qpu, err := p.API.Status(pctx)
		cancel()
		if err != nil {
			if errors.Is(err, dial.ErrUnsupported) {
				continue // the dialect publishes no unit: nothing to compare
			}
			if ctx.Err() == nil {
				log.Printf("site pass: read the unit of pool %d: %v", p.ID, err)
			}
			continue
		}
		if qpu > 0 {
			// 内存 Pool 的单位与站点保持一致：结算页用它定价，等下一次
			// reload 会让单位漂移期间的账全部按旧单位出。
			pools.RefreshQuotaPerUnit(p.ID, qpu)
		}
		if qpu <= 0 || qpu == row.QuotaPerUnit {
			continue
		}
		if dataalert.Dropped(row.QuotaPerUnit, qpu) {
			dataalert.Record(ctx, orm, dataalert.KindQuotaPerUnitDrop, dataalert.TargetPool,
				p.ID, row.QuotaPerUnit, qpu, map[string]any{"name": row.Name})
		} else if a, isOpen := open[p.ID]; isOpen && qpu >= a.OldValue {
			dataalert.Recover(ctx, orm, dataalert.KindQuotaPerUnitDrop, dataalert.TargetPool, p.ID, qpu)
		}
		if err := orm.WithContext(ctx).Model(&models.Pool{}).Where("id = ?", row.Id).
			Update("quota_per_unit", qpu).Error; err != nil {
			log.Printf("site pass: save the unit of pool %d: %v", p.ID, err)
		}
	}
}
