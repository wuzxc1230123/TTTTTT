package worker

import (
	"context"
	"errors"
	"log"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/naslog"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/syncinfra"
)

// siteLoop keeps the site side fresh between saves: openPool reads the unit
// once at open and retryLoop only touches pools that are down, so without
// this a healthy pool's quota_per_unit drifts until the next reload. Errors
// only log — bringing pools back is retryLoop's job. The in-memory Pool keeps
// its old unit until the pool reopens or reloads; this pass does not wait
// for that. The rhythm is Tunables.SiteEvery
// (extend.nasub.siteevery, default 5 min).
//
// The pass goes through the module's shared guardrails (the sync contract,
// docs/nasub-sync-architecture.md): budget via the egress pool — proxies and
// 429 cooldowns apply to probes too — and the writer's fencing lease on the
// one write it can make (quota_per_unit).
func siteLoop(ctx context.Context, orm *gorm.DB, lease *syncinfra.LeaseGuard) {
	// 站点域的编排走共享 SyncDriver：每池单飞去重（未来加事件触发时天然
	// 安全），节奏固定（base=cap=SiteEvery，不拉伸）。
	driver := NewSyncDriver("site")
	t := time.NewTicker(runtime.Tune().SiteEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			siteRound(ctx, orm, lease, driver)
		}
	}
}

// siteRound probes every live pool's status for its quota-per-unit and
// persists any change the way openPool persists it (the in-memory Pool is
// refreshed too).
func siteRound(ctx context.Context, orm *gorm.DB, lease *syncinfra.LeaseGuard, driver *SyncDriver) {
	pools := runtime.Pools()
	if pools == nil {
		return
	}
	budget, egress := runtime.Budget(), runtime.Egress()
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
	for _, p := range live {
		if ctx.Err() != nil {
			break
		}
		if p.Reason != "" || p.API == nil || budget == nil {
			continue
		}
		row, ok := byID[p.ID]
		if !ok {
			continue
		}
		_ = driver.Do(ctx, p.ID, nil, func(ctx context.Context) (int, error) {
			probeSitePool(ctx, orm, lease, budget, egress, pools, p, row)
			return 0, nil
		})
	}
}

// probeSitePool is one pool's site pass: the budgeted unit read and, when the
// value changed, the fence-gated persist.
func probeSitePool(ctx context.Context, orm *gorm.DB, lease *syncinfra.LeaseGuard,
	budget *syncinfra.Budget, egress *syncinfra.EgressPool, pools *connection.Pools,
	p *connection.Pool, row models.Pool) {
	// 统一预算入口：多出口分桶 + 平滑令牌 + 429 冷却一并生效（原来手写的
	// budget.Allow 只用 slot 0，代理池对探针不生效）。
	pctx, slot, ok := egress.TakeWait(ctx, budget, p.ID, 0)
	upstreamCalls.WithLabelValues(poolLabel(p.ID), outcomeOf(ok)).Inc()
	if !ok {
		return
	}
	rctx, cancel := context.WithTimeout(pctx, 10*time.Second)
	qpu, err := p.API.Status(rctx)
	cancel()
	if err != nil {
		noteUpstreamLimit(budget, p.ID, slot, err)
		if ctx.Err() == nil {
			log.Printf("site pass: read the unit %s: %v", naslog.KV("pool", p.ID), err)
		}
		return
	}
	if qpu > 0 {
		// 内存 Pool 的单位与站点保持一致：结算页用它定价，等下一次 reload
		// 会让单位漂移期间的账全部按旧单位出。
		pools.RefreshQuotaPerUnit(p.ID, qpu)
	}
	if qpu <= 0 || qpu == row.QuotaPerUnit {
		return
	}
	// 写门禁：租约被顶替后这个写必须放弃——与缓存/游标写同一纪律。续约与
	// 写在同一个事务里：写者在这一笔里卡过租约期，接替者认领时要等这个事
	// 务结束（它锁着租约行），续约与写入要么一起落、要么都不落。
	err = orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if lease != nil && !lease.FenceOn(ctx, tx) {
			return syncinfra.ErrLeaseLost
		}
		return tx.Model(&models.Pool{}).Where("id = ?", row.Id).
			Update("quota_per_unit", qpu).Error
	})
	switch {
	case errors.Is(err, syncinfra.ErrLeaseLost):
		log.Printf("site pass: unit write aborted %s, worker lease lost", naslog.KV("pool", p.ID))
	case err != nil:
		log.Printf("site pass: save the unit %s: %v", naslog.KV("pool", p.ID), err)
	}
}
