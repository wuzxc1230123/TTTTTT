package worker

import (
	"context"
	"fmt"
	"log"
	"time"

	"gorm.io/gorm"

		"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/requestlog"
	"go-admin/app/nasub/service/secret"
		"go-admin/app/nasub/service/syncinfra"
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

		q := runtime.Queue()
		pusher := &Pusher{
			DB:         orm,
			Pools:      runtime.Pools,
			Box:        box,
			Every:      runtime.Tune().ChannelEvery,
			StateCalls: runtime.Tune().StateCalls,
			Budget:     runtime.Budget(),
			Egress:     runtime.Egress(),
			Queue:      q,
		Cursors:    syncinfra.NewCursorStore(q.Redis()),
	}
	// 请求日志落库（extend.nasub.requestlog）：分区与保留期先就位，十分钟
	// 一轮的同步才开始往里写——写方只有这一个，锁保证了不会两个副本同时
	// 准备。
	if tune := runtime.Tune(); tune.RequestLog {
		prepareRequestLog(jobs, orm, tune)
		pusher.LogSync = &requestlog.Syncer{DB: orm, Keep: tune.RequestLogKeep, Backfill: tune.RequestLogBackfill}
	}
		// 方案 B 的一次性清场：把历史版本密封进库的密钥清空（幂等）——密钥
		// 从此只随请求飞行，不落任何存储。
		if err := channels.WipeStoredKeys(jobs, orm); err != nil {
			log.Printf("nasub worker: wipe stored keys: %v", err)
		}
		if q != nil {
			go runAsynq(jobs, orm, q, pusher)
		}
		go pusher.Run(jobs, drainEvery)

	go sessionRenewLoop(jobs, orm)

	go retryLoop(jobs, orm, box)

	go siteLoop(jobs, orm)

	go boardLoop(jobs, orm)

	go proxyPoolLoop(jobs, orm)

	go resyncLoop(jobs, orm, pusher)

	go auditPurgeLoop(jobs, orm)

	go requestLogMaintainLoop(jobs, orm)

	go dailyLoop(jobs, orm)

	updateRuntimeMetrics(jobs, orm)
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

// renewEvery is the login-session renewal rhythm: the access token lives 15
// minutes, so refreshing at half of that keeps every session's activity fresh
// even when a pool has no traffic at all — the session never lapses, and the
// refresh chain (one login session per pool) keeps holding.
const renewEvery = 5 * time.Minute

// sessionRenewLoop proactively renews every login-mode pool's dashboard
// session (client.RenewSession): refresh within the same login session,
// persisted to the site row. Without traffic the lazy path never runs and a
// quiet pool's session would age out; this keeps it alive.
func sessionRenewLoop(ctx context.Context, orm *gorm.DB) {
	tick := time.NewTicker(renewEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		pools := runtime.Pools()
		if pools == nil {
			continue
		}
		for _, p := range pools.List() {
			rc, ok := p.API.(interface {
				RenewSession(ctx context.Context) error
			})
			if !ok || p.Reason != "" {
				continue
			}
			rctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			if err := rc.RenewSession(rctx); err != nil {
				log.Printf("nasub worker: renew login session of pool %d: %v", p.ID, err)
			}
			cancel()
		}
	}
}

// updateRuntimeMetrics refreshes the pool-up gauge once a round and prunes
// expired auth flows; the pusher updates its own queue depth.
func updateRuntimeMetrics(ctx context.Context, orm *gorm.DB) {
	go func() {
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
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
