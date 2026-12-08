package worker

import (
	"context"
	"fmt"
	"log"
	"runtime/debug"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/naslog"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/requestlog"
	"go-admin/app/nasub/service/secret"
	"go-admin/app/nasub/service/syncinfra"
)

// Start is the worker: it takes the single-writer lock, and while it holds it
// runs the pusher, the log syncer and the pool-retry pass. A replica that
// does not get the lock only serves reads, and tries again every retryUntil
// — the jobs are not lost, the writer owns them. Call once, on its own
// goroutine; the body returns only when ctx ends.
//
// The returned stop cancels the jobs and waits (bounded by stopWait) for the
// writer to hand over: advisory lock released, fencing lease released, the
// Asynq server shut down. Registering it on the process shutdown sequence
// turns SIGTERM from a hard exit into an ordered handover — without it the
// writer died mid-flight and the next one waited out a full lease TTL before
// it dared write again.
func Start(ctx context.Context) (stop func()) {
	orm := runtime.Orm()
	box := runtime.Box()
	if orm == nil || box == nil {
		return func() {} // Setup never ran (tests, or the module disabled by D17)
	}
	jobs, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for jobs.Err() == nil {
			lock, err := acquire(jobs, 10*time.Second)
			if err != nil {
				if jobs.Err() == nil {
					log.Printf("nasub worker: lock: %v", err)
				}
				sleepCtx(jobs, retryUntil)
				continue
			}
			if lock == nil { // another replica writes
				sleepCtx(jobs, retryUntil)
				continue
			}
			log.Print("nasub worker: this replica is the writer")
			runJobs(jobs, orm, box, lock)
			lock.release(jobs)
			if jobs.Err() == nil {
				log.Print("nasub worker: lost the lock or lease, trying again")
				sleepCtx(jobs, retryUntil)
			}
		}
	}()
	return func() {
		cancel()
		// 有界等待：交接链（锁/租约/Asynq）都是 ctx 驱动的收尾，正常秒级。
		// 超时即放弃等待——DB 侧租约 TTL 兜底，接管方最多等一个 TTL，进程
		// 退出本身不再被卡住。
		select {
		case <-done:
		case <-time.After(stopWait):
			log.Printf("nasub worker: stop wait timed out after %s; the lease TTL covers the handover", stopWait)
		}
	}
}

// stopWait bounds one ordered handover on shutdown.
const stopWait = 10 * time.Second

// retryUntil is how long a non-writer waits before trying the lock again
// (design doc §4.6: 30s, the source system's pool-retry rhythm).
const retryUntil = 30 * time.Second

// runJobs runs the writer's jobs until the lock's connection dies, the DB
// lease is lost, or ctx ends: the pusher with the syncer and the pool-retry
// pass on their own goroutines, all stopped together. Two mechanisms decide
// the tenure: the lock's connection (once gone the advisory lock is gone) and
// the fencing lease (nasub_worker_lease) — a stalled writer whose connection
// outlives its stall no longer writes: every cache write renews the lease
// atomically first, and the monitor demotes a writer that cannot.
func runJobs(ctx context.Context, orm *gorm.DB, box *secret.Box, lock *singleWriter) {
	jobs, stop := context.WithCancel(ctx)
	defer stop()
	lease := syncinfra.NewLeaseGuard(orm)
	defer lease.Release(ctx)
	ok, err := lease.Claim(ctx)
	if err != nil {
		log.Printf("nasub worker: lease: %v", err)
		return
	}
	if !ok {
		// 前一写者的租约还在 TTL 内（它失联未满 30s）——等它过期再接手，
		// 这正是 fencing 的意义：宁慢一轮，不双写。
		log.Print("nasub worker: previous writer's lease is still fresh, waiting it out")
		return
	}
	monitor := make(chan struct{})
	go func() {
		// 管家协程死了 runJobs 会在 <-monitor 上永远等下去：panic 也要把
		// 这一班交接完（停表、关门、交锁）。
		defer func() {
			if r := recover(); r != nil {
				loopPanics.WithLabelValues("monitor").Inc()
				log.Printf("PANIC nasub worker monitor: %v\n%s", r, debug.Stack())
				stop()
				close(monitor)
			}
		}()
		tick := time.NewTicker(lockCheck)
		defer tick.Stop()
		leaseTick := time.NewTicker(leaseCheck)
		defer leaseTick.Stop()
		beats := leaseBeats{lease: lease}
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
			case <-leaseTick.C:
				// 续租兼当围栏的心跳：续不上（过期、被偷）就不再是写者。
				if !beats.tick(jobs) {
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
		Fence:      lease,
		LogEvery:   runtime.Tune().RequestLogEvery,
	}
	// 请求日志落库（extend.nasub.requestlog）：分区与保留期先就位，按
	// requestlogevery（默认 2 分钟）一轮的同步才开始往里写——写方只有这
	// 一个，锁与租约保证了不会两个副本同时准备。
	if tune := runtime.Tune(); tune.RequestLog {
		prepareRequestLog(jobs, orm, tune)
		pusher.LogSync = &requestlog.Syncer{DB: orm, Keep: tune.RequestLogKeep, Backfill: tune.RequestLogBackfill, Fence: lease}
	}
	// 方案 B 的一次性清场：把历史版本密封进库的密钥清空（幂等）——密钥
	// 从此只随请求飞行，不落任何存储。
	if err := channels.WipeStoredKeys(jobs, orm); err != nil {
		log.Printf("nasub worker: wipe stored keys: %v", err)
	}
	// 每个后台任务都过 loopGuard：worker 与 API 同进程，裸 goroutine 的
	// panic 会带走整个服务——一轮出错只烧掉那一轮，退避后重启该任务。
	if q != nil {
		go loopGuard(jobs, "asynq", func() { runAsynq(jobs, orm, q, pusher) })
	}
	go loopGuard(jobs, "pusher", func() { pusher.Run(jobs, drainEvery) })

	go loopGuard(jobs, "session-renew", func() { sessionRenewLoop(jobs, orm) })

	go loopGuard(jobs, "supply-status", func() { supplyStatusLoop(jobs, orm, lease) })

	go loopGuard(jobs, "pool-retry", func() { retryLoop(jobs, orm, box) })
	go loopGuard(jobs, "stale-key-stop", func() { staleKeyStopLoop(jobs, pusher) })

	go loopGuard(jobs, "site", func() { siteLoop(jobs, orm, lease) })

	go loopGuard(jobs, "board", func() { boardLoop(jobs, orm) })

	go loopGuard(jobs, "proxy-pool", func() { proxyPoolLoop(jobs, orm) })

	go loopGuard(jobs, "resync", func() { resyncLoop(jobs, orm, pusher) })

	go loopGuard(jobs, "audit-purge", func() { auditPurgeLoop(jobs, orm) })

	go loopGuard(jobs, "request-log-maintain", func() { requestLogMaintainLoop(jobs, orm) })

	go loopGuard(jobs, "daily-bills", func() { dailyLoop(jobs, orm, pusher) })

	updateRuntimeMetrics(jobs, orm)
	<-monitor
}

// loopRestartBackoff 是循环异常退出后的重启间隔：任务本身都是分钟级节奏，
// 30 秒的喘息给罪魁数据/下游留时间，也防 panic 循环打满日志。var 是测试
// 接缝：护栏测试用毫秒级退避走完 panic→重启→退市的全过程。
var loopRestartBackoff = 30 * time.Second

// loopGuard runs one worker job under a panic guard. The worker shares the
// API's process, so a bare goroutine's panic used to take the whole service
// down; now a round that panics burns only itself — the counter and the log
// name the loop, and the job restarts after a backoff. A normal return is
// treated the same way: every job here is `for ctx.Err() == nil`, so
// returning before ctx ends means something went wrong too.
func loopGuard(ctx context.Context, name string, fn func()) {
	for ctx.Err() == nil {
		func() {
			defer guardPanic(name)
			fn()
		}()
		select {
		case <-ctx.Done():
			return
		case <-time.After(loopRestartBackoff):
		}
	}
}

// guardPanic 用作 defer：recover 当前协程的 panic 并计入 loopPanics。
// 入口循环（loopGuard）与嵌套协程（goGuarded、errgroup 槽位）共用同一
// 计数与日志口径。
func guardPanic(name string) {
	if r := recover(); r != nil {
		loopPanics.WithLabelValues(name).Inc()
		log.Printf("PANIC nasub worker goroutine %s: %v\n%s", name, r, debug.Stack())
	}
}

// goGuarded 起一个带 panic 护栏的协程。loopGuard 只守住它自己栈上的
// fn()——fn 内部再 go 出去的协程 panic 会直接贯穿带走整个服务（worker
// 与 API 同进程），一次坏数据/坏响应就是进程级死亡，且 loopPanics 走不
// 到 recover 处漏计。本函数不重启：协程是一次性的，所属循环的下一轮
// 自然接续；errgroup 槽位不走这里（errgroup 的 Wait 需要真实的错误返
// 回），那些闭包内直接 defer guardPanic。
func goGuarded(name string, fn func()) {
	go func() {
		defer guardPanic(name)
		fn()
	}()
}

// lockCheck is how often the lock's connection is pinged.
const lockCheck = 30 * time.Second

// leaseCheck is the fencing lease's renewal rhythm: five renewals inside the
// lease TTL (syncinfra.LeaseTTL), so a stalled writer is demoted within one
// check of losing the lease and a healthy writer never runs out.
const leaseCheck = 5 * time.Second

// leaseMisses is how many heartbeats in a row may go unconfirmed before the
// writer steps down. Two ticks are 10s, well inside the TTL, so one failed
// statement costs a tick instead of the writer's whole shift — it used to
// stand down on the first, and with it every job it ran. Writes stay safe
// meanwhile: each one fences for itself.
const leaseMisses = 2

// leaseBeats is the lease monitor's memory: how many heartbeats went by
// without the lease being confirmed.
type leaseBeats struct {
	lease       *syncinfra.LeaseGuard
	unconfirmed int
}

// tick runs one heartbeat; false means the writer must step down.
func (b *leaseBeats) tick(ctx context.Context) bool {
	held, err := b.lease.Heartbeat(ctx)
	if held {
		b.unconfirmed = 0
		return true
	}
	b.unconfirmed++
	if b.unconfirmed < leaseMisses {
		log.Printf("nasub worker: lease heartbeat unconfirmed (%v), asking again in %s", err, leaseCheck)
		return true
	}
	log.Printf("nasub worker: lease lost: %v", err)
	return false
}

// drainEvery is the pusher's drain rhythm (design doc §4.6: 5s).
const drainEvery = 5 * time.Second

// deriveEvery is the batch-status fallback sweep's rhythm. The regular
// derivation rides applyRows — the sync chain — and the chain deliberately
// stops re-reading settled disabled/gone channels (StaleDisabledIDs, 20min),
// so a batch whose channels all went off would otherwise keep its old status
// forever. One DB-only rollup a minute closes that gap; the query is two
// tables and flips nothing when nothing diverged.
const deriveEvery = time.Minute

// supplyStatusLoop runs the batch-status derivation's fallback sweep
// (channels.SyncAllSupplyStatuses): same rules as the sync chain's derivation
// step, but over every batch regardless of whether a round read its channels.
// The ghost sweep runs first (channels.DemoteGoneStatuses): channels whose
// site rows are confirmed gone (or whose creation failed — 方案 B has no key
// to retry) drop their stale「启用」snapshot, so the rollup that follows sees
// the real all-off and flips the batch to 停用. Runs only in the writer;
// both steps are idempotent (same-value no-op), so overlaps with the chain's
// own calls are harmless.
func supplyStatusLoop(ctx context.Context, orm *gorm.DB, lease *syncinfra.LeaseGuard) {
	tick := time.NewTicker(deriveEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		channels.DemoteGoneStatuses(ctx, orm, lease)
		channels.SyncAllSupplyStatuses(ctx, orm)
	}
}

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
		poolRetry.once(ctx, orm, box)
	}
}

// poolRetry is one tick of the retry loop, on the runtime's live set. The
// three handles are vars so a test drives the pass against a stand-in set.
var poolRetry = poolRetrier{live: runtime.Pools, load: connection.Load, fill: runtime.FillIfEmpty}

type poolRetrier struct {
	live func() *connection.Pools
	load func(ctx context.Context, orm *gorm.DB, box *secret.Box) (*connection.Pools, error)
	fill func(*connection.Pools) bool
}

// once reopens the pools that are down. While the live set is empty it reads
// the stored pools instead: a set that could not be read at startup (the app
// database not ready for that one query) used to stay empty for the life of
// the process — nothing else reads the rows until a pool is saved — and the
// worker synced nothing. Nothing configured yet costs one empty query a tick.
func (r poolRetrier) once(ctx context.Context, orm *gorm.DB, box *secret.Box) {
	pools := r.live()
	if pools == nil {
		loaded, err := r.load(ctx, orm, box)
		if err != nil {
			return
		}
		if r.fill(loaded) {
			log.Print("nasub worker: the stored pools are loaded")
		}
		return
	}
	pools.RetryOnce(ctx, orm, box)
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
				log.Printf("nasub worker: renew login session %s: %v", naslog.KV("pool", p.ID), err)
			}
			cancel()
		}
	}
}

// updateRuntimeMetrics refreshes the pool-up gauge once a round; the pusher
// updates its own queue depth.
func updateRuntimeMetrics(ctx context.Context, orm *gorm.DB) {
	go loopGuard(ctx, "metrics", func() {
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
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
	})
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
