package worker

import (
	"context"
	"fmt"
	"log"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/logstore"
	"go-admin/app/nasub/service/secret"
)

// Start is the worker: it takes the single-writer lock, and while it holds it
// runs the pusher, the log syncer and the pool-retry pass. A replica that
// does not get the lock only serves reads, and tries again every retryUntil
// — the jobs are not lost, the writer owns them. Call once, on its own
// goroutine; it returns only when ctx ends.
func Start(ctx context.Context) {
	orm := runtime.Orm()
	box := runtime.Box()
	if orm == nil || box == nil {
		return // Setup never ran (tests, or the module disabled by D17)
	}
	for ctx.Err() == nil {
		lock, err := acquire(ctx, 10*time.Second)
		if err != nil {
			if ctx.Err() == nil {
				log.Printf("nasub worker: lock: %v", err)
			}
			sleepCtx(ctx, retryUntil)
			continue
		}
		if lock == nil { // another replica writes
			sleepCtx(ctx, retryUntil)
			continue
		}
		log.Print("nasub worker: this replica is the writer")
		runJobs(ctx, orm, box, lock)
		lock.release(ctx)
		if ctx.Err() == nil {
			log.Print("nasub worker: lost the lock, trying again")
			sleepCtx(ctx, retryUntil)
		}
	}
}

// retryUntil is how long a non-writer waits before trying the lock again
// (design doc §4.6: 30s, the source system's pool-retry rhythm).
const retryUntil = 30 * time.Second

// runJobs runs the writer's jobs until the lock's connection dies or ctx
// ends: the pusher with the syncer and the pool-retry pass on their own
// goroutines, all stopped together. The lock's connection decides the tenure:
// once it is gone the lock is gone too, so each job stops and the jobs wait
// for the writer that replaces them.
func runJobs(ctx context.Context, orm *gorm.DB, box *secret.Box, lock *singleWriter) {
	jobs, stop := context.WithCancel(ctx)
	defer stop()
	monitor := make(chan struct{})
	go func() {
		tick := time.NewTicker(lockCheck)
		defer tick.Stop()
		for {
			select {
			case <-jobs.Done():
				close(monitor)
				return
			case <-tick.C:
				if !lock.held(jobs) {
					stop()
					close(monitor)
					return
				}
			}
		}
	}()

	pusher := &Pusher{DB: orm, Pools: runtime.Pools, Box: box}
	go pusher.Run(jobs, drainEvery)

	syncer := &logstore.Syncer{DB: orm, Logs: runtime.Mongo(), Pool: func(poolID int64) logstore.Exporter {
		// API is nil while the pool is down (openPool leaves it unset when the
		// ping fails). Returning that nil pointer as the Exporter interface
		// would be a non-nil interface holding nil — the caller's ex == nil
		// check would miss it and ExportLogs would panic on the receiver.
		if p := poolOf(runtime.Pools(), poolID); p != nil && p.API != nil {
			return p.API
		}
		return nil
	}, Supports: func(poolID int64) bool {
		p := poolOf(runtime.Pools(), poolID)
		return p != nil && p.HasLogs
	}}
	go syncer.Run(jobs)

	go retryLoop(jobs, orm, box)

	updateSyncMetrics(jobs, orm)
	<-monitor
}

// lockCheck is how often the lock's connection is pinged.
const lockCheck = 30 * time.Second

// drainEvery is the pusher's drain rhythm (design doc §4.6: 5s).
const drainEvery = 5 * time.Second

// retryLoop reopens unavailable pools in place (the runtime used to own this
// loop; the writer owns it now, so two replicas do not both retry).
func retryLoop(ctx context.Context, orm *gorm.DB, box *secret.Box) {
	tick := time.NewTicker(retryUntil)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if pools := runtime.Pools(); pools != nil {
			pools.RetryOnce(ctx, orm, box)
		}
	}
}

// updateSyncMetrics refreshes the sync-side gauges (lag, open conflicts, pool
// up) once a round; the pusher updates its own queue depth.
func updateSyncMetrics(ctx context.Context, orm *gorm.DB) {
	go func() {
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				var conflicts int64
				if err := orm.WithContext(ctx).Model(&models.SyncConflict{}).Where("resolved = 0").Count(&conflicts).Error; err == nil {
					syncConflicts.Set(float64(conflicts))
				}
				var rows []models.PoolSync
				if err := orm.WithContext(ctx).Find(&rows).Error; err == nil {
					now := time.Now().Unix()
					for _, ps := range rows {
						lag := now - ps.NewestLogAt
						if lag < 0 {
							lag = 0
						}
						if ps.NewestLogAt == 0 {
							lag = 0
						}
						syncLag.WithLabelValues(poolLabel(ps.PoolId)).Set(float64(lag))
					}
				}
				orm.WithContext(ctx).Exec("DELETE FROM nasub_auth_flow WHERE expires_at < ?", time.Now().Unix()-86400)
				if pools := runtime.Pools(); pools != nil {
					for _, p := range pools.List() {
						up := 0.0
						if p.Reason == "" {
							up = 1
						}
						poolUp.WithLabelValues(poolLabel(p.ID)).Set(up)
					}
				}
			}
		}
	}()
}

func poolLabel(id int64) string {
	return fmt.Sprint(id)
}

func sleepCtx(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}
