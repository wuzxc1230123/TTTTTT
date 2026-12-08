package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/naslog"
	"go-admin/app/nasub/service/audit"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/requestlog"
	"go-admin/app/nasub/service/secret"
	"go-admin/app/nasub/service/syncinfra"
)

const (
	pushMaxAttempts = 10
	pushCooldown    = time.Minute // a pool that failed is left alone this long
	pushBackoffMax  = time.Hour
	// 补推放弃后的停泊：到次不再定时重试，只等下一次 MarkDirty（重新编辑/
	// 启停该渠道）唤醒。停泊是永久的——一个远超系统生命周期的时间戳，不是
	// "多少天后再试一次"：到期探测只会带走一次注定失败的调用；自愈交给
	// 运营动作，站点凭据升级后同样由人工唤醒。
	dirtyGiveUpPark = 100 * 365 * 24 * time.Hour
	// A pool's channels are read this often: the targeted refresh on the
	// steady state, a full reconciliation pass on drift. The effective default
	// comes from config (extend.nasub channelevery, Resolve default 60s,
	// bounds 60–3600 in config/extend.go); this 2-minute constant is only the
	// Every<=0 fallback for a Pusher built without the runtime (tests).
	stateEvery = 2 * time.Minute
	stateAgain = time.Minute // while a pass or a backlog is still in flight
	// Near-realtime consume-log export rhythm when upstream exposes
	// GET /api/log/export (1 call per 10s = 18 calls/180s).
	realtimeEvery = 10 * time.Second
	// realtimeRetrySpan bounds a rolled-back window (see realtimePool /
	// auditPool): what was read but not landed is re-read on the next tick
	// only while the window is still this short. Past it the window is let go
	// — a failure that persists must not pin the cursor and re-export a window
	// that grows with every tick.
	realtimeRetrySpan = time.Minute
	// The request-log sync keeps its own rhythm, one pass every LogEvery
	// (extend.nasub.requestlogevery, default 120s); this constant is the
	// zero-config fallback. The copy is for querying, seconds-to-minutes late
	// at worst: one export per pass adds ~1.5 calls per 180s budget window,
	// and the pool lock keeps it off the ten-second realtime beat's exports.
	requestLogEvery = 2 * time.Minute
	// requestLogStartDelay lets the worker's startup settle (pools, cursors)
	// before the first pass.
	requestLogStartDelay = 15 * time.Second
	// requestLogBudget bounds one pool's pass, catching up included; what is
	// left of a backlog resumes on the next pass.
	requestLogBudget = 2 * time.Minute
	// requestLogMaxWindows is the most exports one pool's pass makes. A
	// backlog is read an hour an export (the sync's largest window), so this
	// is how many hours one pass catches up at most.
	requestLogMaxWindows = 12
	// Maximum smooth token wait inside a pass/backlog loop before yielding.
	smoothWaitCap = 2500 * time.Millisecond
	// A full pass reads at most this many list pages per round.
	statePages = 300
	// auditReadCap is the most channels one audit poll reads by id: the page
	// answers newest first and holds up to a hundred entries, and the spend
	// path draws the same line (30). The rest wait for the regular round.
	auditReadCap = 30
	// Flush rows to MySQL every this many pages during a full pass (<=500 rows
	// per batch) so memory stays flat and InnoDB transactions stay short.
	passFlushPages = 5
	// Large page size requested from /api/channel/search (unbounded upstream).
	bulkSearchPageSize = 2000
	// The consume-log tail reads at most this many pages a round.
	tailPages = 30
	// A full reconciliation pass runs at least this often, drift or no drift.
	// 空闲渠道（日志尾不命中）唯一被读到的节奏就是这趟保底：每小时一圈，
	// 一个 300 页的圈 ≈ 一个 240/180s 读预算窗口。
	reconcileEvery = time.Hour
	// Threshold above which drainBacklog compares bulk status=0 paging against
	// individual by-id reads.
	bulkDisableThreshold = 20
	// Max pure status-dirty jobs sent in one POST /api/channel/status/batch.
	statusBatchLimit = 50
	// byRemarkMaxPages is how far the push-recovery remark search reads. The
	// time bound inside (rows older than the job minus 5min stop it) usually
	// ends the scan far earlier; 3 pages (~300 channels) proved too tight for
	// busy sites that create hundreds of channels inside that bound — a miss
	// reported a false "推送未落库" rejection and failed the push for good.
	byRemarkMaxPages = 10
)

var (
	pushRate         = rateWindow{limit: 60, per: 180 * time.Second}
	defaultStateRate = rateWindow{limit: 240, per: 180 * time.Second}
)

// rateWindow hands out limit units per key in each fixed window (legacy local
// fallback used by tests that do not configure syncinfra.Budget).
type rateWindow struct {
	limit int
	per   time.Duration
	mu    sync.Mutex
	start time.Time
	used  map[int]int
}

func (w *rateWindow) take(key, n int) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	if now := time.Now(); now.Sub(w.start) >= w.per {
		w.start, w.used = now, map[int]int{}
	}
	n = min(n, w.limit-w.used[key])
	if n < 0 {
		n = 0
	}
	w.used[key] += n
	return n
}

func (w *rateWindow) remaining(key int) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	if now := time.Now(); now.Sub(w.start) >= w.per {
		w.start, w.used = now, map[int]int{}
	}
	rem := w.limit - w.used[key]
	if rem < 0 {
		return 0
	}
	return rem
}

// Pusher reconciles channel placements and runs the event-driven + near-realtime
// refresh loops feeding snapshot columns and disabled bill watches.
type Pusher struct {
	DB    *gorm.DB
	Pools func() *connection.Pools // the runtime set, hot-reloaded
	Box   *secret.Box
	// Every 是渠道快照同步间隔（extend.nasub.channelevery）；零值退回 stateEvery。
	Every time.Duration
	// StateCalls 是每站点每 180 秒的读调用预算（extend.nasub.statecalls）。
	StateCalls int

	// Unified smooth rate limiter (redis_rate GCRA or local x/time/rate),
	// multi-egress SOCKS5 proxy pool, Asynq queue, and persistent sync cursors.
	Budget  *syncinfra.Budget
	Egress  *syncinfra.EgressPool
	Queue   *syncinfra.Queue
	Cursors *syncinfra.CursorStore
	// Fence 是单写者的 DB 侧 fencing 租约（syncinfra.LeaseGuard）：每次缓存
	// 写入前原子续约，续约失败 = 写者已被顶替，本轮写入必须放弃。nil（测试/
	// 旧装配）= 不检查，行为与从前一致。
	Fence *syncinfra.LeaseGuard
	// LogEvery 是请求日志落库的节奏（extend.nasub.requestlogevery）；零值退
	// 回 requestLogEvery。LogSync copies the site's export into the
	// request-log tables on that rhythm; nil LogSync = the request log is off
	// and the realtime path is exactly what it was.
	LogEvery time.Duration
	LogSync  *requestlog.Syncer
	// sf collapses concurrent refreshes of one pool (the Asynq targeted task,
	// the refresh tick and an API-driven pass converging): the first runs,
	// the rest share their result instead of duplicating a full pass. The
	// orchestration itself lives on the shared SyncDriver (worker/driver.go).
	driver *SyncDriver

	// Legacy fallback limiter kept for tests that inject stateRate directly.
	stateRate rateWindow

	mu        sync.Mutex
	cooling   map[int64]time.Time // pool -> until when writes are left alone
	due       map[int64]time.Time // pool -> when its channels are read next
	poolLocks map[int64]*sync.Mutex
	lastCache map[int64]map[int]uint64
	offset    map[int64]time.Duration
	// cursors：每站点的同步游标与对账状态（见 poolCursor）。曾是一批共享
	// map 的不同 key，只靠每池一把的 poolLock 串行化——两个 goroutine 各刷
	// 各的池时仍会对同一 map 的不同 key 并发写，触发 Go 运行时的
	// `fatal error: concurrent map writes`（runtime throw，recover 接不住，
	// 整个进程死亡）。收进 per-pool 结构体后，跨池访问互不触碰，这一类
	// 崩溃从结构上消除。访问纪律：必须持有该池的 poolLock（见 cur）。
	cursors map[int64]*poolCursor
	// readFails：每个站点里逐个点读连续失败的渠道 id 及其次数。到
	// pointGiveUp 次的不再点读，直到某次读（列表页或点读）又见到它。
	readFails map[int64]map[int]int
	lastSnap  map[int]channels.Snapshot
	// 一轮定向刷新收到的行变化数（changedNow，含实时/审计路径的写入）喂
	// driver 的自适应节奏；freshAt 记最近一次成功的缓存刷新，喂新鲜度指标。
	// 节奏与能力降级旗标本体在共享 SyncDriver（driver 字段）上。
	changedNow map[int64]int
	freshAt    map[int64]time.Time
	// beatsMissed：十秒拍（实时读/审计读）没拿到池锁的站点。请求日志的多窗
	// 追读在两个窗口之间看到它就让出一拍（yieldToBeats）。
	beatsMissed map[int64]bool
}

type probeCounts struct {
	enabled    int
	disabled   int
	typeCounts map[string]int
}

// poolCursor 是一个站点的同步游标与对账状态：推送游标（finger/tail）、
// 实时与审计窗口水位（realtimeAt/auditAt）、全量对账进行时（pass）、积压
// 待读渠道（backlog）等。所有读写都发生在该池的 poolLock 临界区内
// （auditPool / realtimePool / refreshOne→refreshPool / passRound /
// targeted / restoreCursor / persistCursor），并发纪律见 cursors 字段注释。
type poolCursor struct {
	finger     string
	probeCount probeCounts
	tail       int64
	tailTop    int64
	realtimeAt int64
	auditAt    int64
	lastFull   time.Time
	pass       *fullPass
	backlog    []int
	loadedCur  bool
}

// fullPass is a reconciliation pass in progress.
// resumedPartial marks a pass restored after restart whose prior seen-set
// could not be loaded (e.g. Redis expired): it skips false-absence detection
// at completion and chains one clean full pass instead.
type fullPass struct {
	started        time.Time
	page           int
	seen           map[int]bool
	dirtyAgain     bool
	resumedPartial bool
	// failPage / failCount：同一页连续读失败的轮数（见 pageFailed）。
	failPage  int
	failCount int
}

// Run splits into the drain loop, the refresh loop, the 10-second
// near-realtime log-export loop, and (when the request log is synced) its
// per-site request-log loops, until ctx ends.
func (p *Pusher) Run(ctx context.Context, every time.Duration) {
	if p.Budget == nil && p.stateRate.limit <= 0 {
		limit := p.StateCalls
		if limit <= 0 {
			limit = defaultStateRate.limit
		}
		p.Budget = syncinfra.NewBudget(nil, limit, defaultStateRate.per)
	}
	if p.Egress == nil {
		p.Egress = syncinfra.NewEgressPool(nil)
	}
	if p.Cursors == nil {
		p.Cursors = syncinfra.NewCursorStore(p.Queue.Redis())
	}
	var wg sync.WaitGroup
	wg.Add(3)
	goGuarded("pusher-refresh", func() {
		defer wg.Done()
		p.refreshLoop(ctx, every)
	})
	goGuarded("pusher-realtime", func() {
		defer wg.Done()
		p.realtimeLoop(ctx)
	})
	goGuarded("pusher-requestlog", func() {
		defer wg.Done()
		p.requestLogLoop(ctx)
	})
	p.drainLoop(ctx)
	wg.Wait()
}

func (p *Pusher) poolLock(poolID int64) *sync.Mutex {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.initMapsLocked()
	lk, ok := p.poolLocks[poolID]
	if !ok {
		lk = &sync.Mutex{}
		p.poolLocks[poolID] = lk
	}
	return lk
}

// cur 返回一个站点的游标状态（首访时建）。调用方必须已持有该池的
// poolLock；p.mu 只在这里短暂持有，用于 cursors 表本身的并发建查——
// p.mu 是叶锁，锁序恒为 poolLock → p.mu。
func (p *Pusher) cur(poolID int64) *poolCursor {
	p.mu.Lock()
	if p.cursors == nil {
		p.cursors = map[int64]*poolCursor{}
	}
	c, ok := p.cursors[poolID]
	if !ok {
		c = &poolCursor{}
		p.cursors[poolID] = c
	}
	p.mu.Unlock()
	return c
}

func (p *Pusher) takeRead(ctx context.Context, poolID int64) (context.Context, int, bool) {
	return p.takeReadWait(ctx, poolID, 0)
}

func (p *Pusher) takeReadWait(ctx context.Context, poolID int64, maxWait time.Duration) (context.Context, int, bool) {
	if p.Budget != nil {
		rctx, slot, ok := p.Egress.TakeWait(ctx, p.Budget, poolID, maxWait)
		upstreamCalls.WithLabelValues(poolLabel(poolID), outcomeOf(ok)).Inc()
		return rctx, slot, ok
	}
	ok := p.stateRate.take(int(poolID), 1) != 0
	upstreamCalls.WithLabelValues(poolLabel(poolID), outcomeOf(ok)).Inc()
	return ctx, 0, ok
}

// outcomeOf names a budget-grab result for the upstream-calls counter.
func outcomeOf(ok bool) string {
	if ok {
		return "allowed"
	}
	return "limited"
}

func (p *Pusher) remainingRead(ctx context.Context, poolID int64) int {
	if p.Budget != nil {
		return p.Egress.TotalRemaining(ctx, p.Budget, poolID)
	}
	return p.stateRate.remaining(int(poolID))
}

// noteUpstreamErr honours upstream new-api's exact Retry-After header when an
// HTTP 429 arrives, falling back to 30s when the header is absent.
func (p *Pusher) noteUpstreamErr(poolID int64, slot int, err error) {
	noteUpstreamLimit(p.Budget, poolID, slot, err)
}

// breakerCooldown is how long a read slot is cooled after the client's
// circuit breaker refused a call. The refusal happens before anything leaves,
// yet the caller had taken a token for it — and a loop that reads on past its
// failures (readStates, the backlog) spends the whole budget in an instant
// on calls that never went out, leaving nothing for the reads the breaker's
// recovery probes need. A short cool lets the callers off the wheel; the
// breaker's own state is untouched.
const breakerCooldown = 10 * time.Second

// noteUpstreamLimit is the module-wide 429 handler: cooldown on the exact
// (pool, egress) slot plus the rate-limited counter. Every sync domain goes
// through it — site probes included — so one 429 semantics lives in one place
// (the sync guardrail contract, docs/nasub-sync-architecture.md). An open
// circuit breaker gets the same slot a short cooldown (breakerCooldown).
func noteUpstreamLimit(budget *syncinfra.Budget, poolID int64, slot int, err error) {
	if err == nil || budget == nil {
		return
	}
	var bo *newapi.BreakerOpenError
	if errors.As(err, &bo) {
		if !budget.IsCooling(poolID, slot) {
			log.Printf("push worker: breaker open %s, reads back off for %s",
				naslog.KV("pool", poolID, "resource", bo.Resource), breakerCooldown)
		}
		budget.Cooldown(poolID, slot, breakerCooldown)
		return
	}
	if newapi.IsStatus(err, http.StatusTooManyRequests) {
		// The site's own Retry-After when it said one; 30s otherwise.
		after := 30 * time.Second
		var rl *newapi.RateLimitedError
		if errors.As(err, &rl) && rl.RetryAfter > 0 {
			after = rl.RetryAfter
		}
		budget.Cooldown(poolID, slot, after)
		upstreamLimited.WithLabelValues(poolLabel(poolID)).Inc()
	}
}

// takeWrite is the write-side budget gate. Writes leave on the direct route
// (the ctx the caller hands in carries no sync proxy), so they are accounted
// on slot 0 — the bucket of the route they actually take — and a 429 on a
// write cools slot 0. That is deliberate, not an oversight: a token taken from
// a rotating egress slot while the request still leaves direct would spend
// another route's quota and cool down a route that was never used. Routing
// writes through the egress pool is a design change (the pushes would then
// depend on proxy health), to be made on its own if wanted. This is the write
// paths' one budget entry; nothing else may call Budget.Allow for a write.
func (p *Pusher) takeWrite(ctx context.Context, poolID int64) error {
	if pushRate.take(int(poolID), 1) == 0 {
		return errRate
	}
	if p.Budget != nil && !p.Budget.Allow(ctx, poolID, 0, 1) {
		return errRate
	}
	return nil
}

// drainLoop claims and runs push jobs at the drain rhythm.
func (p *Pusher) drainLoop(ctx context.Context) {
	tick := time.NewTicker(drainEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		p.Drain(ctx)
	}
}

func (p *Pusher) refreshLoop(ctx context.Context, every time.Duration) {
	tick := time.NewTicker(drainEvery)
	defer tick.Stop()
	meter := time.NewTicker(time.Minute)
	defer meter.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		p.Refresh(ctx)
		select {
		case <-ctx.Done():
			return
		case <-meter.C:
			p.metrics(ctx)
		default:
		}
	}
}

// realtimeLoop polls GET /api/log/export every 10 seconds on pools whose
// upstream exposes it (single NDJSON call, zero pagination) to refresh spend
// on active channels in near-realtime. Pools that return 403/404 are flagged
// unsupported once and stay on the standard targeted refresh without error spam.
func (p *Pusher) realtimeLoop(ctx context.Context) {
	tick := time.NewTicker(realtimeEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		p.RealtimeTick(ctx)
	}
}

// realtimeTickBudget bounds one near-realtime pass: pools are visited
// serially and each export/probe call carries 20–60s timeouts, so with many
// pools one pass could silently stretch for minutes past its 10s beat and
// delay spend freshness and audit detection for every pool behind it. A pass
// cut at the budget resumes at the next tick (the per-pool TryLock keeps no
// overlap); pools behind the cut are visited first next pass because the
// loops walk the same live-pool order.
const realtimeTickBudget = 30 * time.Second

// RealtimeTick runs one 10-second near-realtime pass across all live pools:
//  1. consume-log export (LogExportAPI) for near-realtime spend updates, and
//  2. operation audit polling (AuditEventsAPI) for second-level detection of
//     off-band manual channel edits/disables/deletes.
func (p *Pusher) RealtimeTick(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, realtimeTickBudget)
	defer cancel()
	p.ensureMaps()
	pools := p.Pools()
	if pools == nil {
		return
	}
	for _, pool := range pools.List() {
		if ctx.Err() != nil || pool.Reason != "" || pool.API == nil {
			continue
		}
		// 旗标走共享 SyncDriver 的自带互斥，不再借 p.mu。
		expOff := p.driver.Flag(pool.ID, "export")
		audOff := p.driver.Flag(pool.ID, "audit")
		if !expOff {
			if exp, ok := pool.API.(newapi.LogExportAPI); ok {
				p.realtimePool(ctx, pool, exp)
			}
		}
		if !audOff {
			if aud, ok := pool.API.(newapi.AuditEventsAPI); ok {
				p.auditPool(ctx, pool, aud)
			}
		}
	}
}

func (p *Pusher) auditPool(ctx context.Context, pool *connection.Pool, aud newapi.AuditEventsAPI) {
	lk := p.poolLock(pool.ID)
	if !lk.TryLock() {
		p.beatMissed(pool.ID)
		return
	}
	defer lk.Unlock()

	p.restoreCursor(ctx, pool.ID)
	c := p.cur(pool.ID)
	now := time.Now().Unix()
	low := c.auditAt
	if low == 0 || now-low > 3600 {
		low = now - int64(realtimeEvery.Seconds()) - 5
	}
	if low >= now {
		return
	}
	sum, done, err := p.readAuditWindow(ctx, pool, aud, low, now)
	if errors.Is(err, newapi.ErrAuditUnsupported) {
		p.driver.SetFlag(pool.ID, "audit", true)
		return
	}
	if err != nil || !done {
		// 失败已在拨号处回灌；这一窗不推进，下一拍重读。
		return
	}
	c.auditAt = now
	defer p.persistCursor(ctx, pool.ID)
	if sum.BulkChange {
		// Batch/tag change occurred on the panel: wake up the pool's regular
		// sync immediately instead of waiting for the next 5-minute tick.
		// 外部有动作：自适应间隔拉回基准（driver.Reset）。
		p.mu.Lock()
		delete(p.due, pool.ID)
		p.mu.Unlock()
		p.driver.Reset(pool.ID)
		if c.pass != nil {
			c.pass.dirtyAgain = true
		} else {
			c.pass = &fullPass{started: time.Now(), page: 1, seen: map[int]bool{}}
		}
	}
	if len(sum.ChannelIDs) == 0 {
		return
	}
	own, err := loadOwnership(ctx, p.DB, pool.ID)
	if err != nil {
		// 读不到本地归属:这批事件白读,游标退回(与实时路径同一纪律)。
		c.rollBack(&c.auditAt, low, now)
		return
	}
	// 归因：事件的操作者与池的服务身份比对——相等 = 我方推送的回声（只刷
	// 缓存），不同 = 站点带外改动（照旧刷缓存 + 在投放上留归因，失联渠道
	// 页「来源」列读它）；无身份锚或旧行无操作者 = 只刷缓存，来源不明。
	// 命中清单走 ChannelIDs（与 Events 同源，测试可直接构造），归因按 id
	// 从 Events 取。
	mine := pool.ServiceIdentity
	external := make(map[int]newapi.ChannelAuditEvent)
	for _, ev := range sum.Events {
		if ev.Username != "" && mine != "" && ev.Username != mine {
			external[ev.ChannelID] = ev
		}
	}
	// A script editing channel after channel must not hold the ten-second loop
	// for minutes, nor live off the pool's read budget: the newest auditReadCap
	// are read now, the rest wait for the regular round.
	hitIDs := own.ours(sum.ChannelIDs)
	if len(hitIDs) == 0 {
		return
	}
	hitIDs = hitIDs[:min(len(hitIDs), auditReadCap)]
	if aerr := p.landSpent(ctx, pool, own, hitIDs); aerr != nil && !errors.Is(aerr, errFenceLost) {
		// 缓存写失败(非被顶替)时游标退回窗口起点:事件只在窗口里待
		// 一次,回退让下一拍重读,这批改动不至于丢给常规轮。
		c.rollBack(&c.auditAt, low, now)
	}
	for id, ev := range external {
		channels.NoteExternalChange(ctx, p.DB, own.ids[id], pool.ID, ev.Username, ev.Action, ev.At)
	}
}

// auditReadPages is how many pages of the audit feed one window is read for.
// A window with pages left beyond it is taken as a bulk change — the pass
// that follows reconciles everything — rather than spending the pool's read
// budget on page after page of its own bulk push's echoes.
const auditReadPages = 5

// readAuditWindow reads one window's audit events, page by page when the
// client can: every page takes its own read token, and the window is left
// once it runs out of pages. The site serves a page of auditPageSize
// entries; a ten-second window holds more than one page whenever many
// channels change at once — this system's own bulk push above all — and the
// reader that asked for the first page only never saw a hand edit behind
// them: the window was marked read all the same.
//
// done is false when the window could not be read whole for a reason that is
// not the site's (the read budget ran out): the caller leaves it for the
// next tick. An error is the site's answer, already fed back to the budget.
// A client that reads one page only (the tests' stand-ins) is asked once,
// as before.
func (p *Pusher) readAuditWindow(ctx context.Context, pool *connection.Pool, aud newapi.AuditEventsAPI, low, now int64) (sum newapi.ChannelAuditSummary, done bool, err error) {
	paged, ok := aud.(newapi.AuditPagesAPI)
	if !ok {
		rctx, slot, ok := p.takeRead(ctx, pool.ID)
		if !ok {
			return sum, false, nil
		}
		sum, err = aud.ChannelAuditEvents(rctx, low, now)
		if err != nil {
			p.noteUpstreamErr(pool.ID, slot, err)
			return newapi.ChannelAuditSummary{}, false, err
		}
		return sum, true, nil
	}
	seen := map[int]bool{}
	for page := 1; page <= auditReadPages; page++ {
		rctx, slot, ok := p.takeRead(ctx, pool.ID)
		if !ok {
			return newapi.ChannelAuditSummary{}, false, nil
		}
		part, more, err := paged.ChannelAuditEventsPage(rctx, low, now, page)
		if err != nil {
			p.noteUpstreamErr(pool.ID, slot, err)
			return newapi.ChannelAuditSummary{}, false, err
		}
		// 合并各页：同一个渠道以最先读到的一次为准（页序即站点序）。
		for _, ev := range part.Events {
			if seen[ev.ChannelID] {
				continue
			}
			seen[ev.ChannelID] = true
			sum.Events = append(sum.Events, ev)
			sum.ChannelIDs = append(sum.ChannelIDs, ev.ChannelID)
		}
		sum.BulkChange = sum.BulkChange || part.BulkChange
		if part.Newest > sum.Newest {
			sum.Newest = part.Newest
		}
		if !more {
			return sum, true, nil
		}
	}
	sum.BulkChange = true // 没读完的页里有什么，这一窗没有看到
	return sum, true, nil
}

func (p *Pusher) realtimePool(ctx context.Context, pool *connection.Pool, exp newapi.LogExportAPI) {
	lk := p.poolLock(pool.ID)
	if !lk.TryLock() {
		p.beatMissed(pool.ID)
		return // a full pass or refresh round already owns this pool
	}
	defer lk.Unlock()

	p.restoreCursor(ctx, pool.ID)
	c := p.cur(pool.ID)
	now := time.Now().Unix()
	low := c.realtimeAt
	if low == 0 {
		low = c.tail
	}
	if low == 0 || now-low > 3600 {
		low = now - int64(realtimeEvery.Seconds()) - 5
	}
	if low >= now {
		return
	}
	rctx, slot, ok := p.takeRead(ctx, pool.ID)
	if !ok {
		return
	}
	deltas, err := exp.ExportConsumeLogs(rctx, low, now)
	if errors.Is(err, newapi.ErrExportUnsupported) {
		p.driver.SetFlag(pool.ID, "export", true)
		return
	}
	if err != nil {
		p.noteUpstreamErr(pool.ID, slot, err)
		return
	}
	c.realtimeAt = now
	defer p.persistCursor(ctx, pool.ID)
	if len(deltas) == 0 {
		return
	}
	own, err := loadOwnership(ctx, p.DB, pool.ID)
	if err != nil {
		// 读不到本地归属:这窗白读,游标退回(与审计路径同一纪律)。
		c.rollBack(&c.realtimeAt, low, now)
		return
	}
	spent := make([]int, 0, len(deltas))
	for _, d := range deltas {
		spent = append(spent, d.ChannelID)
	}
	// Point-read the small set of channels that actually spent in the last 10s
	// (capped to avoid starving rotation on giant bursts; remaining channels
	// catch up on the next regular round).
	hitIDs := own.ours(spent)
	hitIDs = hitIDs[:min(len(hitIDs), realtimeReadCap)]
	if aerr := p.landSpent(ctx, pool, own, hitIDs); aerr != nil && !errors.Is(aerr, errFenceLost) {
		// 缓存写失败(非被顶替)时游标退回窗口起点:下一拍重读这一窗,
		// 读是幂等的(hash diff),这批消耗不至于丢给常规轮。
		c.rollBack(&c.realtimeAt, low, now)
	}
}

// realtimeReadCap is how many spent channels the ten-second tick point-reads
// (see realtimePool): the rest wait for the regular round.
const realtimeReadCap = 30

// landSpent lands what a window found: the rows read back by id, their spent
// figure (mergeLogQuota), the bill watch of the ones the site disabled, and
// the cache write. It answers applyRows' error — the caller decides what a
// write that did not land means for its cursor.
func (p *Pusher) landSpent(ctx context.Context, pool *connection.Pool, own PoolOwnership, siteIDs []int) error {
	rows := map[int]*newapi.Channel{}
	_, _ = p.readStates(ctx, pool, siteIDs, rows)
	p.mergeLogQuota(ctx, pool, rows)
	if len(rows) == 0 {
		return nil
	}
	own.watchDisabled(ctx, p.DB, pool.ID, rows)
	return p.applyRows(ctx, pool, own.ids, rows)
}

// rollBack puts a window's cursor back to the window's lower end when what
// was read did not land: the next tick re-reads the window (the reads are
// idempotent), so the window's events are not left to the regular round.
// Only while the window is still short: a landing that keeps failing must
// not pin the cursor while the window grows ten seconds a tick and its
// re-export eats the pool's read budget — past realtimeRetrySpan the window
// is let go, and the regular round has it.
func (c *poolCursor) rollBack(at *int64, low, now int64) {
	if now-low <= int64(realtimeRetrySpan.Seconds()) {
		*at = low
	}
}

// requestLogLoop runs the request-log sync, one sync group per site: every
// live pool whose client streams the export gets its own goroutine with its
// own rhythm (extend.nasub.requestlogevery, two minutes by default) and its
// own pass budget — a backlogged or slow site spends only its own budget and
// never pushes the other sites past the rhythm (the serial sweep this
// replaces spent up to requestLogBudget a pool inside one loop, so a handful
// of big sites already broke it). The pool set is hot-reloaded: groups for
// pools that go away or turn unhealthy are stopped, new pools get their
// group. Nothing runs when the sync is off (LogSync nil).
func (p *Pusher) requestLogLoop(ctx context.Context) {
	if p.LogSync == nil {
		return
	}
	var wg sync.WaitGroup
	groups := map[int64]context.CancelFunc{}
	sweep := time.NewTicker(time.Second)
	defer sweep.Stop()
	for {
		select {
		case <-ctx.Done():
			for _, cancel := range groups {
				cancel()
			}
			wg.Wait()
			return
		case <-sweep.C:
		}
		live := map[int64]bool{}
		if pools := p.Pools(); pools != nil {
			for _, pool := range pools.List() {
				if pool.Reason != "" || pool.API == nil {
					continue
				}
				if _, ok := pool.API.(newapi.LogStreamAPI); !ok {
					continue // 该站点的客户端不能逐行导出：无从同步
				}
				live[pool.ID] = true
			}
		}
		for id, cancel := range groups {
			if !live[id] {
				cancel()
				delete(groups, id)
			}
		}
		for id := range live {
			if _, ok := groups[id]; ok {
				continue
			}
			gctx, cancel := context.WithCancel(ctx)
			groups[id] = cancel
			wg.Add(1)
			goGuarded("requestlog-site", func() {
				defer wg.Done()
				p.requestLogSiteLoop(gctx, id)
			})
		}
	}
}

// requestLogSiteLoop is one site's sync group: a first pass shortly after
// the group starts, then one every LogEvery (extend.nasub.requestlogevery,
// zero = requestLogEvery).
func (p *Pusher) requestLogSiteLoop(ctx context.Context, poolID int64) {
	every := p.LogEvery
	if every <= 0 {
		every = requestLogEvery
	}
	t := time.NewTimer(requestLogStartDelay)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		p.RequestLogSitePass(ctx, poolID)
		t.Reset(every)
	}
}

// RequestLogSitePass is one pass of one site's request-log sync, bringing
// that site up to now window after window inside its own budget. It keeps
// its own rhythm (requestLogEvery) apart from the realtime spend tick: the
// copy is for querying, so it is minutes late at worst — and it never adds
// to the site's export load on the ten-second beat.
func (p *Pusher) RequestLogSitePass(ctx context.Context, poolID int64) {
	sync := p.LogSync
	if sync == nil {
		return
	}
	p.ensureMaps()
	pool := poolOf(p.Pools(), poolID)
	if pool == nil || pool.Reason != "" || pool.API == nil {
		return
	}
	off := p.driver.Flag(pool.ID, "export")
	stream, ok := pool.API.(newapi.LogStreamAPI)
	if !ok {
		return // 该站点的客户端不能逐行导出：无从同步
	}
	if off {
		// 实时刷新（或上一轮）已经探明这个站点没有导出：同一个接口，不再
		// 问；原因记在游标行上，这个站点为什么没有日志有处可查。
		if merr := requestlog.MarkUnsupported(ctx, p.DB, pool.ID, p.Fence); merr != nil {
			log.Printf("request log sync: mark unsupported %s: %v", naslog.KV("pool", pool.ID), merr)
		}
		return
	}
	p.syncRequestLogs(ctx, pool, stream, sync)
}

// syncRequestLogs brings one pool's request log up to date: window after
// window until the pool is current, the pass's budget is spent, or the site
// refuses. The pool's lock is taken per window, the way the realtime tick
// takes it per export: the two never export one pool at once (the site lets
// a user run a single export), and between two windows the realtime tick
// gets its turn (yieldToBeats) — a pool it holds right now is left for the
// next pass, whose window reaches back over this one.
func (p *Pusher) syncRequestLogs(ctx context.Context, pool *connection.Pool, stream newapi.LogStreamAPI, sync *requestlog.Syncer) {
	pctx, cancel := context.WithTimeout(ctx, requestLogBudget)
	defer cancel()
	for range requestLogMaxWindows {
		if !p.logWindow(pctx, pool, stream, sync) {
			return
		}
		if !p.yieldToBeats(pctx, pool.ID) {
			return
		}
	}
}

// beatMissed notes that a ten-second beat — the realtime export, the audit
// poll — found the pool's lock taken and went away.
func (p *Pusher) beatMissed(poolID int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.beatsMissed == nil {
		p.beatsMissed = map[int64]bool{}
	}
	p.beatsMissed[poolID] = true
}

// yieldToBeats hands the pool to the ten-second beats when one of them found
// the lock taken since this pass last looked: the pass waits out one beat
// with the lock free, so the next tick gets its turn instead of meeting the
// next window on the lock. Without it the windows ran back to back, the lock
// came free for a moment between two of them, and a pool that never catches
// up starved its own realtime and audit reads for most of every pass. It
// answers whether the pass goes on: false once its budget is spent.
func (p *Pusher) yieldToBeats(ctx context.Context, poolID int64) bool {
	p.mu.Lock()
	missed := p.beatsMissed[poolID]
	delete(p.beatsMissed, poolID)
	p.mu.Unlock()
	if !missed {
		return true
	}
	select {
	case <-ctx.Done():
		return false
	case <-time.After(beatWait):
		return ctx.Err() == nil
	}
}

// beatWait is how long a yielding pass waits out: one beat. A var so a test
// spends milliseconds where the worker spends ten seconds.
var beatWait = realtimeEvery

// logWindow reads one window under the pool's lock and settles it. It
// answers whether the pass goes on to the next window: after the row cap,
// and while the pool is still behind. It is false once the pool is current,
// when the window did not get through, or when the pool is held elsewhere.
func (p *Pusher) logWindow(ctx context.Context, pool *connection.Pool, stream newapi.LogStreamAPI, sync *requestlog.Syncer) bool {
	lk := p.poolLock(pool.ID)
	if !lk.TryLock() {
		return false
	}
	defer lk.Unlock()

	now := time.Now().Unix()
	plan, err := sync.Plan(ctx, pool.ID, now)
	if err != nil {
		log.Printf("request log sync: plan %s: %v", naslog.KV("pool", pool.ID), err)
		return false
	}
	if plan.Hi <= plan.Lo {
		return false
	}
	rctx, slot, ok := p.takeRead(ctx, pool.ID)
	if !ok {
		return false // 这一拍没有读额度了：下一轮从停下的地方接着读
	}
	stat, err := stream.StreamLogs(rctx, plan.Lo, plan.Hi, func(r newapi.LogRow) error {
		return sync.Take(ctx, pool.ID, r)
	})
	if p.logWindowDone(ctx, pool, slot, sync, plan, stat, err, now) {
		return false
	}
	switch {
	case errors.Is(err, requestlog.ErrWindowFull):
		return true // 触顶：剩下的从存档点起，由本轮下一个窗口接着读
	case !stat.Complete():
		return false // 没读全：站点报的行数和读到的不一样——再读一遍还是这些，下一轮从存档点接着
	case plan.CatchUp:
		return true // 这个窗口读全了，站点还欠着：读下一个
	}
	return false // 追上了
}

// logWindowDone settles one window and answers whether the pass ends here.
// A site without the export is flagged for good. Any other outcome stores
// what was read: whole, or checkpointed at its oldest row when the stream
// did not get through (a break, the row cap) — nothing read is lost, and
// the next window resumes behind the checkpoint. A stream that broke halves
// the window and notes the reason, and the pass ends there: the next one
// retries smaller. A stream that got through on a count of its own keeps
// the window and only notes the reason.
func (p *Pusher) logWindowDone(ctx context.Context, pool *connection.Pool, slot int, sync *requestlog.Syncer,
	plan requestlog.Plan, stat newapi.ExportStat, err error, now int64) bool {
	if errors.Is(err, newapi.ErrExportUnsupported) {
		p.exportUnsupported(pool.ID)
		if merr := requestlog.MarkUnsupported(ctx, p.DB, pool.ID, p.Fence); merr != nil {
			log.Printf("request log sync: mark unsupported %s: %v", naslog.KV("pool", pool.ID), merr)
		}
		return true
	}
	broke := err != nil && !errors.Is(err, requestlog.ErrWindowFull)
	if broke {
		p.noteUpstreamErr(pool.ID, slot, err)
	}
	stored, cerr := sync.Commit(ctx, pool.ID, plan, stat.Served, err == nil && stat.Complete(), broke)
	if cerr != nil {
		log.Printf("request log sync: commit %s: %v", naslog.KV("pool", pool.ID), cerr)
		// 失租的写者不再动游标行：那一行从此归接替者，迟到的「失败原因」会
		// 盖在接替者的成功上（与缓存写对 errFenceLost 的处理同一纪律）。
		if !errors.Is(cerr, syncinfra.ErrLeaseLost) {
			sync.Fail(ctx, pool.ID, cerr)
		}
		return true
	}
	requestLogSynced.WithLabelValues(poolLabel(pool.ID)).Add(float64(stored))
	requestLogLag.WithLabelValues(poolLabel(pool.ID)).Set(float64(max(now-sync.Cursor(pool.ID), 0)))
	switch {
	case broke:
		sync.Fail(ctx, pool.ID, err)
	case err == nil && !stat.Complete():
		sync.Note(ctx, pool.ID, fmt.Errorf("站点报 %d 行，读到 %d 行", stat.Reported, stat.Lines))
	}
	return broke
}

// exportUnsupported flags a pool whose site has no /api/log/export, so the
// request-log sync stops asking it.
func (p *Pusher) exportUnsupported(poolID int64) {
	p.driver.SetFlag(poolID, "export", true)
}

// Drain carries out due push jobs, batching pure status updates via
// POST /api/channel/status/batch whenever >=2 jobs share a (pool, want_status).
func (p *Pusher) Drain(ctx context.Context) {
	p.ensureMaps()
	for ctx.Err() == nil {
		if p.drainStatusBatch(ctx) {
			continue
		}
		j, err := channels.ClaimJob(ctx, p.DB, p.skip())
		if errors.Is(err, channels.ErrNotFound) {
			return
		}
		if err != nil {
			if ctx.Err() == nil {
				log.Printf("push worker: claim a job: %v", err)
			}
			return
		}
		p.run(ctx, j)
	}
}

func (p *Pusher) drainStatusBatch(ctx context.Context) bool {
	skip := append(p.skip(), p.driver.Flagged("batchstatus")...)
	jobs, err := channels.ClaimStatusBatch(ctx, p.DB, skip, statusBatchLimit)
	if err != nil || len(jobs) < 2 {
		return false
	}
	poolID := jobs[0].PoolID
	wantStatus := jobs[0].WantStatus
	pool := poolOf(p.Pools(), poolID)
	batchAPI, hasBatch := newapi.BatchStatusAPI(nil), false
	// live：站点此刻在活跃集里且可用。只有这时「客户端没有批量接口」才是
	// 关于站点能力的结论；站点不在（启动时还没装进来、已删除、不可用）时不
	// 下结论——那会把一次暂时的缺席记成 6 小时的逐条补推。
	live := pool != nil && pool.Reason == "" && pool.API != nil
	if live {
		batchAPI, hasBatch = pool.API.(newapi.BatchStatusAPI)
	}
	if !hasBatch {
		if live {
			p.driver.SetFlag(poolID, "batchstatus", true)
		}
		for _, j := range jobs {
			p.run(ctx, j)
		}
		return true
	}
	if err := p.takeWrite(ctx, poolID); err != nil {
		for _, j := range jobs {
			_ = channels.Backoff(ctx, p.DB, j.ChannelID, j.PoolID, j.Lease, pushCooldown, err.Error(), false)
		}
		p.cool(poolID)
		return true
	}
	ids := make([]int, len(jobs))
	for i, j := range jobs {
		ids[i] = j.NewAPIID
	}
	changed, err := batchAPI.BatchSetStatus(ctx, ids, wantStatus)
	if err != nil {
		p.noteUpstreamErr(poolID, 0, err)
		// 404/405: legacy new-api lacks /status/batch — disable batch mode for
		// this pool and fall back cleanly to single-channel reconcile.
		if newapi.IsStatus(err, http.StatusNotFound) || newapi.IsStatus(err, http.StatusMethodNotAllowed) {
			p.driver.SetFlag(poolID, "batchstatus", true)
			for _, j := range jobs {
				p.run(ctx, j)
			}
			return true
		}
		je := callErr(pool, err)
		p.cool(poolID)
		for _, j := range jobs {
			// 与单渠道补推同一条上限：站点明确拒绝或失败到次即停，脏标记
			// 保留（GiveUpDirty 内含本轮尝试计数）；lease 已易主或落库失败
			// 则按普通退避继续。
			if !je.limited && (je.rejected || j.Attempts+1 >= pushMaxAttempts) && p.giveUpDirty(ctx, j, je) {
				continue
			}
			_ = channels.Backoff(ctx, p.DB, j.ChannelID, j.PoolID, j.Lease, backoffAfter(j, je.limited), je.msg, !je.limited)
		}
		return true
	}
	// Batch went through. The site applies it id by id and only answers how
	// many it changed: an id it did nothing for — a channel its memory cache
	// has not learned yet (SYNC_FREQUENCY) answers success and stays as it
	// was — counts the same as one that already had the status. Our own cache
	// tells the two apart: a job whose cached row already carries the target
	// needed no change, so a count short of the jobs that did need one means
	// some of those were skipped. Those go through the single-channel path,
	// whose !changed check waits for the site's cache to learn the channel —
	// never recorded as delivered blind, never written into the cache as the
	// target status while the site still has the old one.
	states := make([]*newapi.Channel, len(jobs))
	need := 0
	for i, j := range jobs {
		if c, exists, cerr := p.current(ctx, pool, j); cerr == nil && exists && c != nil {
			states[i] = c
		}
		if states[i] == nil || states[i].Status != wantStatus {
			need++ // nothing cached yet, or a cached row still off the target
		}
	}
	unverified := changed >= 0 && changed < need
	for i, j := range jobs {
		if unverified && (states[i] == nil || states[i].Status != wantStatus) {
			p.run(ctx, j)
			continue
		}
		p.deliveredStatus(ctx, pool, j, states[i], wantStatus)
	}
	return true
}

// deliveredStatus closes a status job the site is known to have applied: the
// bill watch of a disable, the cached row set to the target (the snapshot with
// it), the flags cleared under the job's lease.
func (p *Pusher) deliveredStatus(ctx context.Context, pool *connection.Pool, j channels.Job, c *newapi.Channel, wantStatus int) {
	if wantStatus != 1 {
		channels.RegisterBillCheck(ctx, p.DB, pool.ID, j.NewAPIID, j.ChannelID, "disabled", j.Name)
	}
	if c != nil {
		channels.Recache(ctx, p.DB, pool, j.NewAPIID, *c, func(row *newapi.Channel) {
			row.Status = wantStatus
		}, j.ChannelID, p.Fence)
		p.invalidateSnap(j.ChannelID)
	}
	_ = p.clear(ctx, j)
}

func (p *Pusher) skip() []int64 {
	var out []int64
	now := time.Now()
	pools := p.Pools()
	if pools == nil {
		return out
	}
	p.mu.Lock()
	cooling := make(map[int64]time.Time, len(p.cooling))
	for k, v := range p.cooling {
		cooling[k] = v
	}
	p.mu.Unlock()
	for _, pool := range pools.List() {
		if pool.Reason != "" || cooling[pool.ID].After(now) {
			out = append(out, pool.ID)
		}
	}
	return out
}

func (p *Pusher) cool(poolID int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cooling == nil {
		p.cooling = map[int64]time.Time{}
	}
	p.cooling[poolID] = time.Now().Add(pushCooldown)
}

type jobErr struct {
	msg      string
	rejected bool
	limited  bool
}

func (e *jobErr) Error() string { return e.msg }

func callErr(pool *connection.Pool, err error) *jobErr {
	var rej *newapi.Rejected
	if errors.As(err, &rej) {
		return &jobErr{msg: rej.Message, rejected: true}
	}
	log.Printf("push worker: pool read %s: %s", naslog.KV("pool", pool.ID, "name", pool.Name), logged(err))
	var bo *newapi.BreakerOpenError
	if errors.As(err, &bo) {
		// The breaker refused before anything left: not this job's doing.
		return &jobErr{msg: "new-api 熔断保护中，稍后继续", limited: true}
	}
	if newapi.IsStatus(err, http.StatusTooManyRequests) {
		return &jobErr{msg: "new-api 限流", limited: true}
	}
	return &jobErr{msg: "new-api 暂时不可用"}
}

func logged(err error) string {
	s := err.Error()
	var ue *url.Error
	if errors.As(err, &ue) {
		s = strings.ReplaceAll(s, strconv.Quote(ue.URL), "(new-api)")
	}
	var oe *net.OpError
	if errors.As(err, &oe) && oe.Addr != nil {
		s = strings.ReplaceAll(s, oe.Addr.String(), "(new-api)")
	}
	return s
}

var errRate = &jobErr{msg: "推送太频繁，稍后继续", limited: true}

func (p *Pusher) run(ctx context.Context, j channels.Job) {
	pool := poolOf(p.Pools(), j.PoolID)
	var err error
	switch {
	case pool == nil || pool.Reason != "":
		err = &jobErr{msg: "站点不可用", limited: true}
	case j.State == "pushing":
		err = p.create(ctx, pool, j)
	default:
		err = p.reconcile(ctx, pool, j)
	}
	var je *jobErr
	if err == nil || !errors.As(err, &je) {
		if err != nil {
			log.Printf("push worker: fail %s: %s", naslog.KV("channel", j.ChannelID, "pool", j.PoolID), logged(err))
		}
		return
	}
	p.cool(j.PoolID)
	if !je.limited && (je.rejected || j.Attempts+1 >= pushMaxAttempts) {
		if j.State == "pushing" {
			if err := channels.FailPush(ctx, p.DB, j.ChannelID, j.PoolID, j.Lease, je.msg); err != nil {
				log.Printf("push worker: give up %s: %v", naslog.KV("channel", j.ChannelID, "pool", j.PoolID), err)
				return
			}
			pushFailures.Inc()
			p.auditSystem(ctx, "channel.push", j.ChannelID, false, map[string]any{"error": je.msg, "pool_id": j.PoolID})
			return
		}
		// 补推同一条上限：站点明确拒绝（如登录凭据账号被远端禁启停）或
		// 连续失败到次，就停掉定时重试——脏标记保留，运营侧下一次编辑/
		// 启停该渠道（MarkDirty）把 next_attempt_at 拉回当下，自然再试。
		// lease 已易主（新一轮标脏）或落库失败：按下面的普通退避继续。
		if p.giveUpDirty(ctx, j, je) {
			return
		}
	}
	if err := channels.Backoff(ctx, p.DB, j.ChannelID, j.PoolID, j.Lease, backoffAfter(j, je.limited), je.msg, !je.limited); err != nil && !errors.Is(err, channels.ErrNotFound) {
		log.Printf("push worker: put off %s: %v", naslog.KV("channel", j.ChannelID, "pool", j.PoolID), err)
	}
}

// giveUpDirty parks a dirty job for good (channels.GiveUpDirty) and audits
// it, the one path the batch and the single-job drains share. It answers
// whether the job was parked: false when the park did not land — the lease
// moved on to a newer round, or the row could not be written — and the job
// goes on to the ordinary backoff instead.
func (p *Pusher) giveUpDirty(ctx context.Context, j channels.Job, je *jobErr) bool {
	gerr := channels.GiveUpDirty(ctx, p.DB, j, dirtyGiveUpPark, je.msg)
	if gerr == nil {
		p.auditSystem(ctx, "channel.sync", j.ChannelID, false, map[string]any{"error": je.msg, "pool_id": j.PoolID, "attempts": j.Attempts + 1})
		return true
	}
	if !errors.Is(gerr, channels.ErrNotFound) {
		log.Printf("push worker: give up dirty %s: %v", naslog.KV("channel", j.ChannelID, "pool", j.PoolID), gerr)
	}
	return false
}

// backoffAfter is how long a failed job waits for its next attempt: a whole
// cooldown when the site asked for time (a rate limit, the breaker, a pool
// that is down), a doubling delay under pushBackoffMax otherwise.
func backoffAfter(j channels.Job, limited bool) time.Duration {
	if limited {
		return pushCooldown
	}
	return min(30*time.Second<<min(j.Attempts, 7), pushBackoffMax)
}

func (p *Pusher) create(ctx context.Context, pool *connection.Pool, j channels.Job) error {
	if found, err := p.byRemark(ctx, pool, j); err != nil || found {
		return err
	}
	return &jobErr{msg: channels.ResubmitKeyHint, rejected: true}
}

func (p *Pusher) byRemark(ctx context.Context, pool *connection.Pool, j channels.Job) (bool, error) {
	var ids []int
	var err error
	for page := 1; page <= byRemarkMaxPages; page++ {
		rctx, slot, ok := p.takeReadWait(ctx, pool.ID, smoothWaitCap)
		if !ok {
			// 读预算紧:按暂时性失败退避,下一拍重试——原实现把这读算进写
			// 预算且只许 3 页,大站点 5 分钟窗口内新增几百渠道时会漏检误报。
			return false, errRate
		}
		cs, total, cerr := pool.API.RecentChannels(rctx, page)
		if cerr != nil {
			p.noteUpstreamErr(pool.ID, slot, cerr)
			err = cerr
			break
		}
		older := false
		for _, c := range cs {
			if c.Remark == j.Remark {
				ids = append(ids, c.ID)
			}
			older = older || c.CreatedTime < j.StartedAt-300
		}
		if older || len(cs) == 0 || page*newapi.ChannelPageSize >= total {
			break
		}
	}
	if err != nil {
		var limited *jobErr
		if errors.As(err, &limited) {
			return false, err
		}
		je := callErr(pool, err)
		je.rejected = false
		return false, je
	}
	if len(ids) == 0 {
		return false, nil
	}
	if len(ids) > 1 {
		log.Printf("ORPHAN new-api channels %s: %v share remark=%s, channel %d takes %d", naslog.KV("pool", pool.ID, "channel", j.ChannelID), ids[1:], j.Remark, j.ChannelID, ids[0])
	}
	return true, p.record(ctx, pool, j, ids[0])
}

func (p *Pusher) record(ctx context.Context, pool *connection.Pool, j channels.Job, newapiID int) error {
	err := channels.MarkCreated(ctx, p.DB, j.ChannelID, pool.ID, newapiID, 1, channels.ParseSpec(j.Spec).Mode == "multi_to_single")
	detail := map[string]any{"pool_id": pool.ID, "newapi_channel_id": newapiID, "remark": j.Remark}
	if !errors.Is(err, channels.ErrNotFound) {
		if err == nil {
			p.auditSystem(ctx, "channel.push", j.ChannelID, true, detail)
			p.mu.Lock()
			delete(p.due, pool.ID)
			p.mu.Unlock()
		}
		return err
	}
	// MarkCreated 落空有两种可能：投放行确实被裁决离开 pushing，或本认领的
	// jobLease 过期后被第二个认领取走（它翻出了新的 next_attempt_at）。补偿
	// 删除只对前者成立——后者站点渠道归新认领裁决，删了就是把一条活渠道从
	// 站点上摘掉。CAS 复核：认领时锁下的 next_attempt_at 原样还在，才轮到
	// 本认领补偿。
	if alive, aerr := channels.PlacementClaimAlive(ctx, p.DB, j.ChannelID, j.PoolID, j.Lease); aerr != nil || !alive {
		if aerr != nil {
			log.Printf("ORPHAN check %s: %v", naslog.KV("channel", j.ChannelID, "pool", pool.ID, "remark", j.Remark), aerr)
		}
		p.auditSystem(ctx, "channel.create_compensate_skip", j.ChannelID, true,
			map[string]any{"pool_id": pool.ID, "newapi_channel_id": newapiID, "remark": j.Remark,
				"reason": "claim taken over"})
		return nil
	}
	ok := true
	if err := pool.API.DeleteChannel(ctx, newapiID); err != nil {
		ok, detail["error"] = false, callErr(pool, err).msg
		log.Printf("ORPHAN new-api channel %s: its local channel is gone and the compensating delete failed", naslog.KV("pool", pool.ID, "site_channel", newapiID, "remark", j.Remark))
	}
	p.auditSystem(ctx, "channel.create_compensate", j.ChannelID, ok, detail)
	return nil
}

func (p *Pusher) reconcile(ctx context.Context, pool *connection.Pool, j channels.Job) error {
	c, exists, err := p.current(ctx, pool, j)
	if err != nil {
		return err
	}
	if !exists {
		return p.clear(ctx, j)
	}
	have := 0
	if c != nil {
		have = c.Status
	}
	if j.StatusDirty {
		if err := p.takeWrite(ctx, pool.ID); err != nil {
			return err
		}
		changed, err := pool.API.SetStatus(ctx, j.NewAPIID, j.WantStatus)
		if err != nil {
			p.noteUpstreamErr(pool.ID, 0, err)
			return callErr(pool, err)
		}
		if !changed && have != j.WantStatus {
			return &jobErr{msg: "new-api 尚未同步该渠道", limited: true}
		}
	}
	sp := channels.ParseSpec(j.Spec)
	if j.ConfigDirty {
		if err := p.takeWrite(ctx, pool.ID); err != nil {
			return err
		}
		if err := pool.API.SetKey(ctx, j.NewAPIID, "", j.Name, sp.Models, sp.Extra); err != nil {
			p.noteUpstreamErr(pool.ID, 0, err)
			return callErr(pool, err)
		}
	}
	if j.KeysDirty {
		if err := p.alignKeys(ctx, pool, j); err != nil {
			return err
		}
	}
	if j.StatusDirty && j.WantStatus != 1 {
		channels.RegisterBillCheck(ctx, p.DB, pool.ID, j.NewAPIID, j.ChannelID, "disabled", j.Name)
	}
	if c != nil {
		channels.Recache(ctx, p.DB, pool, j.NewAPIID, *c, func(row *newapi.Channel) {
			if j.StatusDirty {
				row.Status = j.WantStatus
			}
			if j.ConfigDirty {
				row.Name, row.Models = j.Name, sp.Models
			}
		}, j.ChannelID, p.Fence)
		p.invalidateSnap(j.ChannelID)
	}
	return p.clear(ctx, j)
}

func (p *Pusher) invalidateSnap(channelID int) {
	p.mu.Lock()
	delete(p.lastSnap, channelID)
	p.mu.Unlock()
}

func (p *Pusher) current(ctx context.Context, pool *connection.Pool, j channels.Job) (c *newapi.Channel, exists bool, err error) {
	m, err := channels.MappingOne(ctx, p.DB, j.ChannelID, channels.Filter{IncludeDeleted: true})
	if errors.Is(err, channels.ErrNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	for _, pl := range m.Placements {
		if pl.PoolID != pool.ID {
			continue
		}
		c, err := channels.CachedRow(pl)
		if errors.Is(err, channels.ErrNotRead) {
			return nil, true, nil
		}
		return c, err == nil && c != nil, err
	}
	return nil, false, nil
}

func (p *Pusher) Refresh(ctx context.Context) {
	p.ensureMaps()
	pools := p.Pools()
	if pools == nil {
		return
	}
	every := p.Every
	if every <= 0 {
		every = stateEvery
	}
	for _, pool := range pools.List() {
		p.mu.Lock()
		dueAt := p.due[pool.ID]
		p.mu.Unlock()
		if ctx.Err() != nil || pool.Reason != "" || time.Now().Before(dueAt) {
			continue
		}
		p.mu.Lock()
		_, set := p.offset[pool.ID]
		if !set {
			slots := int(every / time.Minute)
			if slots < 1 {
				slots = 1
			}
			p.offset[pool.ID] = time.Duration(int(pool.ID)%slots) * time.Minute
			p.due[pool.ID] = time.Now().Add(p.offset[pool.ID])
		}
		off := p.offset[pool.ID]
		p.mu.Unlock()
		if !set && off > 0 {
			continue
		}

		if p.Queue != nil {
			p.mu.Lock()
			p.due[pool.ID] = time.Now().Add(every)
			p.mu.Unlock()
			if err := p.Queue.EnqueuePoolSync(ctx, pool.ID, 0); err != nil {
				// 入队失败不该白等一整个周期:到期拉回 1 分钟,下一个 tick 重试。
				log.Printf("push worker: enqueue sync %s: %v", naslog.KV("pool", pool.ID), err)
				p.mu.Lock()
				p.due[pool.ID] = time.Now().Add(time.Minute)
				p.mu.Unlock()
			}
			continue
		}
		_ = p.RefreshOne(ctx, pool.ID)
	}
}

// RefreshOne is one sync round for one pool. Concurrent triggers (the Asynq
// targeted task, the refresh tick, a pending pass) collapse on the shared
// SyncDriver's singleflight: the first runs (holding the pool's mutex — the
// same one the realtime/audit TryLock paths use), the rest inherit their
// result — a pool never runs two full passes for one event.
func (p *Pusher) RefreshOne(ctx context.Context, poolID int64) error {
	p.ensureMaps()
	err := p.driver.Do(ctx, poolID, p.poolLock(poolID), func(ctx context.Context) (int, error) {
		return 0, p.refreshOne(ctx, poolID)
	})
	return err
}

func (p *Pusher) refreshOne(ctx context.Context, poolID int64) error {
	pool := poolOf(p.Pools(), poolID)
	if pool == nil || pool.Reason != "" {
		return nil
	}
	every := p.Every
	if every <= 0 {
		every = stateEvery
	}
	left, err := p.refreshPool(ctx, pool, every)
	// 自适应节奏（共享 SyncDriver.Rhythm）：本轮（含实时/审计路径并入的）行
	// 变化数决定下一拍。有变化或还有余量要读 = 活跃池，回到基准间隔；零变化
	// = 静默池，指数回退到 idleMax 封顶——空闲站点不再每分钟空转一遍预算。
	// 对账保底（1h 一趟全量）与审计事件（10s 检出带外改动）不受此影响：静
	// 默池的漏检由它们兜住。
	p.mu.Lock()
	chg := p.changedNow[pool.ID]
	p.changedNow[pool.ID] = 0
	p.mu.Unlock()
	var next time.Duration
	if p.cur(poolID).pass != nil || left > 0 {
		next = stateAgain
	} else {
		next = p.driver.Advance(pool.ID, every, idleMax, chg)
		if err == nil || chg > 0 {
			p.mu.Lock()
			p.freshAt[pool.ID] = time.Now()
			p.mu.Unlock()
		}
	}
	p.mu.Lock()
	p.due[pool.ID] = time.Now().Add(next)
	p.mu.Unlock()

	if err != nil && ctx.Err() == nil {
		log.Printf("push worker: read the channels %s, those not read stay as last read: %s", naslog.KV("pool", pool.ID), logged(err))
	}
	return err
}

// idleMax caps the adaptive stretch: a quiet pool's targeted refresh slows to
// half an hour at most, staying comfortably inside the hourly full
// reconciliation pass, which remains the correctness floor for drift that
// neither the log tail nor the audit poll surfaced.
const idleMax = 30 * time.Minute

func (p *Pusher) ensureMaps() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.initMapsLocked()
}

// initMapsLocked builds the shared maps on first use — the one place they are
// ever assigned. poolLock comes through here too: a lock handed out before
// the first ensureMaps (an Asynq bill check that won the race against the
// loops) used to live in a map the next ensureMaps threw away, and everything
// that took the lock after that got a different one — two readers of one
// pool's cursor at once, the very thing the lock is for.
func (p *Pusher) initMapsLocked() {
	if p.poolLocks == nil {
		p.poolLocks = map[int64]*sync.Mutex{}
	}
	if p.due == nil {
		p.due, p.offset = map[int64]time.Time{}, map[int64]time.Duration{}
		p.lastCache = map[int64]map[int]uint64{}
		p.lastSnap = map[int]channels.Snapshot{}
		p.readFails = map[int64]map[int]int{}
		p.changedNow = map[int64]int{}
		p.freshAt = map[int64]time.Time{}
		if p.driver == nil {
			p.driver = NewSyncDriver("pusher")
		}
	}
	if p.cursors == nil {
		p.cursors = map[int64]*poolCursor{}
	}
}

func (p *Pusher) restoreCursor(ctx context.Context, poolID int64) {
	if p.Cursors == nil {
		return
	}
	c := p.cur(poolID)
	if c.loadedCur {
		return
	}
	c.loadedCur = true
	if ids := p.Cursors.LoadBacklog(ctx, poolID); len(ids) > 0 && len(c.backlog) == 0 {
		c.backlog = ids
	}
	saved, ok := p.Cursors.Load(ctx, poolID)
	if !ok {
		return
	}
	if c.finger == "" && saved.Finger != "" {
		c.finger = saved.Finger
	}
	if c.tail == 0 && saved.TailLow > 0 {
		c.tail = saved.TailLow
	}
	if c.tailTop == 0 && saved.TailTop > 0 {
		c.tailTop = saved.TailTop
	}
	if c.realtimeAt == 0 && saved.RealtimeAt > 0 {
		c.realtimeAt = saved.RealtimeAt
	}
	if c.auditAt == 0 && saved.AuditAt > 0 {
		c.auditAt = saved.AuditAt
	}
	if c.lastFull.IsZero() && saved.LastFull > 0 {
		c.lastFull = time.Unix(saved.LastFull, 0)
	}
	if c.pass == nil && saved.PassPage > 1 {
		started := time.Now()
		if saved.PassStarted > 0 {
			started = time.Unix(saved.PassStarted, 0)
		}
		seen, hasSeen := p.Cursors.LoadPassSeen(ctx, poolID)
		if !hasSeen {
			seen = map[int]bool{}
		}
		c.pass = &fullPass{
			started:        started,
			page:           saved.PassPage,
			seen:           seen,
			dirtyAgain:     saved.DirtyAgain,
			resumedPartial: !hasSeen, // if seen-set expired, never falsely mark 1..(page-1) absent
		}
	}
}

func (p *Pusher) persistCursor(ctx context.Context, poolID int64) {
	if p.Cursors == nil {
		return
	}
	c := p.cur(poolID)
	cur := syncinfra.PoolCursor{
		Finger:     c.finger,
		TailLow:    c.tail,
		TailTop:    c.tailTop,
		RealtimeAt: c.realtimeAt,
		AuditAt:    c.auditAt,
		LastFull:   c.lastFull.Unix(),
	}
	if c.lastFull.IsZero() {
		cur.LastFull = 0
	}
	if pass := c.pass; pass != nil {
		cur.PassPage = pass.page
		cur.PassStarted = pass.started.Unix()
		cur.DirtyAgain = pass.dirtyAgain
	}
	p.Cursors.Save(ctx, poolID, cur)
	p.Cursors.SaveBacklog(ctx, poolID, c.backlog)
}

func (p *Pusher) refreshPool(ctx context.Context, pool *connection.Pool, every time.Duration) (left int, err error) {
	p.ensureMaps()
	p.restoreCursor(ctx, pool.ID)
	c := p.cur(pool.ID)
	defer p.persistCursor(ctx, pool.ID)

	if ids := c.backlog; len(ids) > 0 {
		left, err = p.drainBacklog(ctx, pool, ids)
		p.billChecks(ctx, pool)
		return left, err
	}
	fp, counts, err := p.probe(ctx, pool)
	if err != nil {
		return 0, err
	}
	c.probeCount = counts
	drift := c.finger != "" && c.finger != fp
	if c.pass != nil {
		if drift {
			c.pass.dirtyAgain = true
		}
	} else if drift || c.finger == "" || time.Since(c.lastFull) > reconcileEvery {
		if p.Cursors != nil {
			p.Cursors.ClearPassSeen(ctx, pool.ID)
		}
		c.pass = &fullPass{started: time.Now(), page: 1, seen: map[int]bool{}}
	}
	c.finger = fp
	if c.pass != nil {
		left, err = p.passRound(ctx, pool)
	} else {
		left, err = p.targeted(ctx, pool, every)
	}
	p.billChecks(ctx, pool)
	return left, err
}

// CheckOneBill is the Asynq task's entry: it takes the pool's sync mutex so
// the queued task and the regular round never read one watch row together —
// ReadBillCheck's read-modify-write (stable_read counting) is not atomic, two
// concurrent readers could double-count two reads into a premature close.
// 常规轮(内联 billChecks)在 refreshOne 里已持有这把锁,直接走 checkOneBill。
func (p *Pusher) CheckOneBill(ctx context.Context, poolID int64, channelID, newAPIID int) (closed bool, retryAfter time.Duration, err error) {
	lk := p.poolLock(poolID)
	if !lk.TryLock() {
		// 常规轮正持有该池:让位,推迟一小拍再来。
		return false, 30 * time.Second, nil
	}
	defer lk.Unlock()
	return p.checkOneBill(ctx, poolID, channelID, newAPIID)
}

// billCheckSkew is how much before its due time a bill check may still read:
// a follow-up lands on a whole second, the scheduler has a granularity of
// its own, and a second or two off a two-minute cadence is nothing.
const billCheckSkew = 2 * time.Second

// checkOneBill reads one watched bill and answers whether the watch closed
// and, when it did not, how long until the row is due again (what the queue
// task's follow-up is scheduled by). A task that arrives before the row is
// due — a follow-up rounded early, a second task racing the chain — reads
// nothing: the row's due time is the read's cadence, and reading off it
// would count stability reads faster than the site's ledger moves.
func (p *Pusher) checkOneBill(ctx context.Context, poolID int64, channelID, newAPIID int) (closed bool, retryAfter time.Duration, err error) {
	row, ok := channels.BillCheckByChannel(ctx, p.DB, channelID)
	if !ok || row.Done {
		return true, 0, nil
	}
	now := time.Now()
	if row.DueAt > now.Unix()+int64(billCheckSkew.Seconds()) {
		return false, time.Until(time.Unix(row.DueAt, 0)), nil
	}
	pools := p.Pools()
	pl := poolOf(pools, poolID)
	if pl == nil || pl.Reason != "" || pl.API == nil {
		// 站点不可用：窗口还在就推后一个周期（常规轮不会在它到点前再起一条
		// 链）；窗口已过就收行——剩余差额归每日对账，不再为它两分钟一拍空转。
		if channels.ExpireBillCheck(ctx, p.DB, channelID, now.Unix()) {
			return true, 0, nil
		}
		due := now.Add(channels.BillCheckEvery).Truncate(time.Second)
		channels.DeferBillCheck(ctx, p.DB, channelID, due.Unix())
		return false, time.Until(due), nil
	}
	rctx, slot, ok := p.takeRead(ctx, poolID)
	if !ok {
		return false, 30 * time.Second, nil
	}
	stat, err := pl.API.LogStat(rctx, newAPIID, newapi.LogQuery{})
	if err != nil {
		p.noteUpstreamErr(poolID, slot, err)
		now = time.Now()
		if channels.ExpireBillCheck(ctx, p.DB, channelID, now.Unix()) {
			return true, 0, err
		}
		due := now.Add(channels.BillCheckEvery).Truncate(time.Second)
		channels.DeferBillCheck(ctx, p.DB, channelID, due.Unix())
		return false, time.Until(due), err
	}
	now = time.Now()
	due := time.Unix(now.Unix()+int64(channels.BillCheckEvery.Seconds()), 0)
	if !channels.WriteWatchedBill(ctx, p.DB, pools, poolID, channelID, stat.Quota, p.Fence) {
		channels.DeferBillCheck(ctx, p.DB, channelID, due.Unix())
		return false, time.Until(due), nil
	}
	p.invalidateSnap(channelID)
	if channels.ReadBillCheck(ctx, p.DB, channelID, stat.Quota, now.Unix()) {
		log.Printf("bill check: settled %s: %d", naslog.KV("channel", channelID, "pool", poolID, "name", row.TargetName), stat.Quota)
		return true, 0, nil
	}
	return false, time.Until(due), nil
}

func (p *Pusher) billChecks(ctx context.Context, pool *connection.Pool) {
	remaining := p.remainingRead(ctx, pool.ID)
	allow := min(channels.BillCheckBatch, remaining/3)
	if allow <= 0 {
		return
	}
	now := time.Now().Unix()
	due := channels.DueBillChecksForPool(ctx, p.DB, pool.ID, now, allow)
	for _, row := range due {
		if ctx.Err() != nil {
			return
		}
		if p.Queue != nil {
			if qerr := p.Queue.EnqueueBillCheck(ctx, syncinfra.BillCheckPayload{
				PoolID: row.PoolId, ChannelID: row.ChannelId, NewAPIID: row.NewApiId,
			}, 0); qerr != nil {
				// Redis 故障时行还在 MySQL 里（到期由 DB 侧兜底认领），但调度
				// 缺口要可见——与其它入队点同一条日志口径。
				log.Printf("bill check: enqueue %s: %v", naslog.KV("channel", row.ChannelId, "pool", row.PoolId), qerr)
			}
			continue
		}
		// 本路径在 refreshOne 的池锁内:走不加重锁的内层,与 Asynq 任务互斥。
		_, _, _ = p.checkOneBill(ctx, row.PoolId, row.ChannelId, row.NewApiId)
	}
}

func (p *Pusher) drainBacklog(ctx context.Context, pool *connection.Pool, ids []int) (left int, err error) {
	own, err := loadOwnership(ctx, p.DB, pool.ID)
	if err != nil {
		return len(ids), err
	}

	rows := map[int]*newapi.Channel{}
	remainingIDs := ids

	disabledTotal := p.cur(pool.ID).probeCount.disabled
	disabledPages := (disabledTotal + newapi.ChannelPageSize - 1) / newapi.ChannelPageSize
	if len(ids) > bulkDisableThreshold && disabledTotal > 0 && disabledPages < len(ids) {
		need := make(map[int]bool, len(ids))
		for _, id := range ids {
			need[id] = true
		}
		completedBulk := false
		for page := 1; page <= statePages; page++ {
			rctx, slot, ok := p.takeReadWait(ctx, pool.ID, smoothWaitCap)
			if !ok {
				break
			}
			cs, total, berr := pool.API.RecentDisabled(rctx, page)
			if berr != nil {
				p.noteUpstreamErr(pool.ID, slot, berr)
				log.Printf("push worker: bulk disabled scan %s: page %d failed, falling back to point reads: %s",
					naslog.KV("pool", pool.ID, "name", pool.Name), page, logged(berr))
				break
			}
			for _, c := range cs {
				if need[c.ID] {
					row := c.Channel
					rows[c.ID] = &row
					delete(need, c.ID)
				}
			}
			if len(need) == 0 || len(cs) == 0 || page*newapi.ChannelPageSize >= total {
				completedBulk = true
				break
			}
		}
		if len(rows) > 0 || completedBulk {
			rem := make([]int, 0, len(need))
			for _, id := range ids {
				if need[id] {
					rem = append(rem, id)
				}
			}
			remainingIDs = rem
		}
	}

	var rerr error
	bc := p.cur(pool.ID)
	if len(remainingIDs) > 0 {
		var still []int
		still, rerr = p.readStates(ctx, pool, remainingIDs, rows)
		bc.backlog = still
		left = len(still)
	} else {
		bc.backlog = nil
		left = 0
	}

	if rerr != nil {
		log.Printf("push worker: backlog %s: %d ids left unread, retried next round: %s",
			naslog.KV("pool", pool.ID, "name", pool.Name), left, logged(rerr))
		rerr = nil
	}
	p.mergeLogQuota(ctx, pool, rows)
	if len(rows) > 0 {
		own.watchDisabled(ctx, p.DB, pool.ID, rows)
		if aerr := p.applyRows(ctx, pool, own.ids, rows); aerr != nil {
			rerr = errors.Join(rerr, aerr)
		}
	}
	return left, rerr
}

// bulkUnsupported answers whether a failed /api/channel/search proves that the
// site has no bulk listing: an HTTP 4xx refusal of the endpoint. A timeout, a
// 5xx, a rate limit (429), an expired token (401), the breaker or a business
// refusal (status 0) says nothing about the capability — flagging on those
// turned one bad minute into hours without the fast path, for a flag nothing
// ever cleared.
func bulkUnsupported(err error) bool {
	var rej *newapi.Rejected
	if !errors.As(err, &rej) {
		return false
	}
	return rej.Status >= 400 && rej.Status < 500 && rej.Status != http.StatusTooManyRequests && rej.Status != http.StatusUnauthorized
}

// tryFastBulkPass accelerates large full passes (enabledTotal > 100) by
// pulling chunks of up to 2000 rows per call via /api/channel/search grouped
// by channel type (from probe's type_counts). If the upstream deployment
// refuses /api/channel/search (or caps it to <=100 items), it flags the pool's
// "bulk" capability flag (shared SyncDriver), falling back to list paging
// and returns handled=false so passRound falls back cleanly to RecentEnabled.
func (p *Pusher) tryFastBulkPass(ctx context.Context, pool *connection.Pool, want map[int]int, pass *fullPass) (handled bool, err error) {
	if pass.page != 1 {
		return false, nil
	}
	pc := p.cur(pool.ID).probeCount
	if pc.enabled <= newapi.ChannelPageSize {
		return false, nil
	}
	if p.driver.Flag(pool.ID, "bulk") {
		return false, nil
	}
	fast, ok := pool.API.(newapi.FastBulkAPI)
	if !ok {
		return false, nil
	}

	// Build sorted type slices from probe's type_counts (or [-1] when absent).
	var typeIDs []int
	for k, n := range pc.typeCounts {
		if n <= 0 {
			continue
		}
		if tid, perr := strconv.Atoi(k); perr == nil {
			typeIDs = append(typeIDs, tid)
		}
	}
	if len(typeIDs) == 0 {
		typeIDs = []int{-1}
	} else {
		sort.Ints(typeIDs)
	}

	rows := map[int]*newapi.Channel{}
	flush := func() error {
		if len(rows) == 0 {
			return nil
		}
		aerr := p.applyRows(ctx, pool, want, rows)
		rows = map[int]*newapi.Channel{}
		return aerr
	}

	for _, tid := range typeIDs {
		for page := 1; ; page++ {
			rctx, slot, ok := p.takeReadWait(ctx, pool.ID, smoothWaitCap)
			if !ok {
				_ = flush()
				return false, nil // out of budget mid-bulk -> fall back to resumable RecentEnabled
			}
			cs, total, berr := fast.BulkChannelsByStatus(rctx, 1, tid, page, bulkSearchPageSize)
			if berr != nil {
				p.noteUpstreamErr(pool.ID, slot, berr)
				if bulkUnsupported(berr) {
					p.driver.SetFlag(pool.ID, "bulk", true)
				}
				_ = flush()
				return false, nil
			}
			// Auto-detect forked deployments that clamp /search page_size <= 100.
			if page == 1 && total > newapi.ChannelPageSize && len(cs) <= newapi.ChannelPageSize {
				p.driver.SetFlag(pool.ID, "bulk", true)
				return false, nil
			}
			for _, c := range cs {
				if _, mine := want[c.ID]; mine {
					row := c.Channel
					rows[c.ID] = &row
					pass.seen[c.ID] = true
				}
				if len(rows) >= 500 {
					if ferr := flush(); ferr != nil {
						return true, ferr
					}
				}
			}
			if len(cs) == 0 || page*bulkSearchPageSize >= total {
				break
			}
		}
	}
	if ferr := flush(); ferr != nil {
		return true, ferr
	}
	return true, nil
}

// pageRes is one page of the channel list as a round read it.
type pageRes struct {
	page  int
	cs    []newapi.ListedChannel
	total int
	err   error
	ran   bool // a read was sent for this page (false: the budget ran out first)
}

// passRound is one round of a full reconciliation pass of the pool: the
// fast bulk path when the site has it (tryFastBulkPass), otherwise the
// enabled pages read in place (pagePass). A round that did not read the
// list whole answers left=1: the pass resumes from its page cursor on the
// next round (see fullPass). A whole pass closes here — absence detection,
// the log tail's reset and the next pass if the list drifted meanwhile.
func (p *Pusher) passRound(ctx context.Context, pool *connection.Pool) (left int, err error) {
	own, err := loadOwnership(ctx, p.DB, pool.ID)
	if err != nil {
		return 0, err
	}
	pass := p.cur(pool.ID).pass

	// Fast path: bulk search by type (50x fewer HTTP calls on standard new-api).
	whole := false
	if handled, berr := p.tryFastBulkPass(ctx, pool, own.ids, pass); handled {
		if berr != nil {
			return 1, berr
		}
		whole = true
	} else if whole, err = p.pagePass(ctx, pool, own.ids, pass); err != nil {
		return 1, err
	}
	if !whole {
		return 1, nil
	}
	return p.finishPass(ctx, pool, own, pass)
}

// pagePass reads the pool's enabled pages into the round — one at a time,
// or in small parallel batches when several egress routes share the read
// budget — and answers whether the list was read whole. It is false when
// the round's page cap or the budget ended it first: what was read is
// flushed and the pass resumes from its page cursor on the next round.
func (p *Pusher) pagePass(ctx context.Context, pool *connection.Pool, want map[int]int, pass *fullPass) (whole bool, err error) {
	rows := map[int]*newapi.Channel{}
	var batchSeen []int
	flush := func() error {
		if len(batchSeen) > 0 && p.Cursors != nil {
			p.Cursors.AddPassSeen(ctx, pool.ID, batchSeen)
			batchSeen = batchSeen[:0]
		}
		if len(rows) == 0 {
			return nil
		}
		aerr := p.applyRows(ctx, pool, want, rows)
		rows = map[int]*newapi.Channel{}
		return aerr
	}

	pagesRead, pendingFlush := 0, 0
	knownTotal := -1

	// takePage folds one read page into the round — the cursor, the counters,
	// the rows of ours and the pass's seen set — for both read rhythms (the
	// one path the two used to each carry). done says the list ended on this
	// page; an error is a read the round gives up on (pageFailed refused to
	// pass the page over), any other failed page is simply skipped.
	takePage := func(res pageRes) (done bool, err error) {
		if res.err != nil {
			if !p.pageFailed(ctx, pool, pass, res.page, res.err) {
				return false, res.err
			}
			return false, nil // 这一页放过了：它上面的渠道由积压逐个补读
		}
		knownTotal = res.total
		pass.page = res.page + 1
		pagesRead++
		pendingFlush++
		for _, c := range res.cs {
			if _, mine := want[c.ID]; mine {
				row := c.Channel
				rows[c.ID] = &row
				pass.seen[c.ID] = true
				batchSeen = append(batchSeen, c.ID)
			}
		}
		return len(res.cs) == 0 || res.page*newapi.ChannelPageSize >= res.total, nil
	}

	workers := 1
	if p.Egress != nil && p.Egress.Size() > 1 {
		workers = min(p.Egress.Size(), 8)
	}

	for pagesRead < statePages {
		if workers > 1 && knownTotal > 0 {
			maxPage := (knownTotal + newapi.ChannelPageSize - 1) / newapi.ChannelPageSize
			if pass.page > maxPage {
				whole = true
				break
			}
			batchN := min(workers, statePages-pagesRead)
			batchN = min(batchN, maxPage-pass.page+1)
			results := make([]pageRes, batchN)
			g, gctx := errgroup.WithContext(ctx)
			for i := range batchN {
				rctx, slot, ok := p.takeReadWait(gctx, pool.ID, smoothWaitCap)
				if !ok {
					break
				}
				results[i].page, results[i].ran = pass.page+i, true
				g.Go(func() error {
					defer guardPanic("passround-page")
					cs, total, ferr := pool.API.RecentEnabled(rctx, results[i].page)
					if ferr != nil {
						p.noteUpstreamErr(pool.ID, slot, ferr)
					}
					results[i].cs, results[i].total, results[i].err = cs, total, ferr
					return nil
				})
			}
			_ = g.Wait()

			ranAny := false
			for _, res := range results {
				if !res.ran {
					break
				}
				ranAny = true
				done, ferr := takePage(res)
				if ferr != nil {
					_ = flush()
					return false, ferr
				}
				if done {
					whole = true
					break
				}
			}
			if pendingFlush >= passFlushPages {
				if ferr := flush(); ferr != nil {
					return false, ferr
				}
				pendingFlush = 0
			}
			if whole || !ranAny {
				break
			}
			continue
		}

		rctx, slot, ok := p.takeReadWait(ctx, pool.ID, smoothWaitCap)
		if !ok {
			break
		}
		res := pageRes{page: pass.page, ran: true}
		res.cs, res.total, res.err = pool.API.RecentEnabled(rctx, res.page)
		if res.err != nil {
			p.noteUpstreamErr(pool.ID, slot, res.err)
		}
		done, ferr := takePage(res)
		if ferr != nil {
			_ = flush()
			return false, ferr
		}
		if pendingFlush >= passFlushPages {
			if ferr := flush(); ferr != nil {
				return false, ferr
			}
			pendingFlush = 0
		}
		if done {
			whole = true
			break
		}
	}

	if ferr := flush(); ferr != nil {
		return false, ferr
	}

	// 全量对账的可观测性：>300 页（statePages）或读预算用尽时，对账跨
	// 节拍续跑——稳态消耗数字由 10s 实时导出保持新鲜，跨节拍只拉长全
	// 量对账的完成频率；这条进度日志是它唯一的可见信号（每轮一条）。
	if !whole && ctx.Err() == nil && knownTotal > 0 {
		elapsed := time.Since(pass.started).Round(time.Second)
		log.Printf("full pass: %s: 跨节拍续跑 page %d/%d (已耗时 %s, 每轮上限 %d 页)",
			naslog.KV("pool", pool.ID), pass.page, (knownTotal+newapi.ChannelPageSize-1)/newapi.ChannelPageSize,
			elapsed, statePages)
	}
	return whole, nil
}

// finishPass closes a pass that read the list whole: the cursor's log tail
// restarts from the pass's start, the placements the pages never showed and
// nobody confirmed gone go to the backlog for one-by-one reads, and a list
// that drifted while the pass ran (dirtyAgain) chains one more pass.
func (p *Pusher) finishPass(ctx context.Context, pool *connection.Pool, own PoolOwnership, pass *fullPass) (int, error) {
	elapsed := time.Since(pass.started).Round(time.Second)
	if elapsed > 6*time.Minute { // 一圈对账本该跨不了几个刷新节拍：超过即对账明显延迟，值得一条 WARN
		log.Printf("WARN full pass: %s: 对账耗时 %s（跨多个节拍；站点渠道量大且无 /search 大页，考虑升级站点或调 StateCalls——须同步抬高站点 GLOBAL_API_RATE_LIMIT）",
			naslog.KV("pool", pool.ID), elapsed)
	}
	dirtyAgain, resumedPartial := pass.dirtyAgain, pass.resumedPartial
	c := p.cur(pool.ID)
	c.pass = nil
	c.lastFull = time.Now()
	c.tail = pass.started.Unix()
	c.tailTop = 0
	if p.Cursors != nil {
		p.Cursors.ClearPassSeen(ctx, pool.ID)
	}
	p.prunePoolCache(pool.ID, own.ids)

	left := 0
	if resumedPartial {
		// Prior pages' seen set was lost before recovery: skip absence
		// detection on this half-pass and immediately schedule one clean
		// full pass so zero channels are falsely marked absent.
		dirtyAgain = true
	} else {
		stale, serr := channels.StaleDisabledIDs(ctx, p.DB, pool.ID,
			time.Now().Add(-channels.BillWatchWindow).Unix())
		if serr != nil {
			return 1, serr
		}
		var rest []int
		for _, id := range own.siteIDs {
			if !pass.seen[id] && !stale[id] {
				rest = append(rest, id)
			}
		}
		c.backlog = rest
		if len(rest) > 0 {
			left = 1
		}
	}
	if dirtyAgain {
		c.pass = &fullPass{started: time.Now(), page: 1, seen: map[int]bool{}}
		left = 1
	}
	return left, nil
}

// prunePoolCache evicts deleted/purged channel hashes from lastCache[poolID]
// so long-running processes never accumulate unbounded memory.
func (p *Pusher) prunePoolCache(poolID int64, want map[int]int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	prev := p.lastCache[poolID]
	if len(prev) <= len(want) {
		return
	}
	for id := range prev {
		if _, ok := want[id]; !ok {
			delete(prev, id)
		}
	}
}

func (p *Pusher) probe(ctx context.Context, pool *connection.Pool) (string, probeCounts, error) {
	var parts [2]string
	var counts probeCounts
	for i, status := range [2]int{1, 0} {
		rctx := ctx
		slot := 0
		if p.Budget != nil {
			var ok bool
			rctx, slot, ok = p.takeReadWait(ctx, pool.ID, smoothWaitCap)
			if !ok {
				return "", counts, fmt.Errorf("pool %d probe rate-limited", pool.ID)
			}
		}
		total, tc, err := pool.API.ChannelProbe(rctx, status)
		if err != nil {
			p.noteUpstreamErr(pool.ID, slot, err)
			return "", counts, err
		}
		if status == 1 {
			counts.enabled = total
			counts.typeCounts = tc
		} else {
			counts.disabled = total
		}
		parts[i] = fmt.Sprintf("%d/%v", total, tc)
	}
	return parts[0] + "|" + parts[1], counts, nil
}

func (p *Pusher) targeted(ctx context.Context, pool *connection.Pool, every time.Duration) (left int, err error) {
	p.ensureMaps()
	c := p.cur(pool.ID)
	low := c.tail
	top := c.tailTop
	if top == 0 {
		if low == 0 {
			low = time.Now().Add(-every).Unix()
		}
		top = time.Now().Unix()
		c.tailTop = top
	}
	enabledPages := (c.probeCount.enabled + newapi.ChannelPageSize - 1) / newapi.ChannelPageSize
	ids, oldest, complete, fallbackFull, terr := p.tailActive(ctx, pool, low, top, enabledPages)
	if terr != nil {
		// 限流/熔断是站点要时间，不是对尾部的裁决（与 pageFailed 同一口径）：
		// 这一轮到此为止，下一轮接着读尾。为一声 429 起一趟全量对账，站点缓
		// 过来后要白读上百页。
		if !askedForTime(terr) {
			c.pass = &fullPass{started: time.Now(), page: 1, seen: map[int]bool{}}
			c.tailTop = 0
		}
		return 1, terr
	}
	if fallbackFull {
		c.pass = &fullPass{started: time.Now(), page: 1, seen: map[int]bool{}}
		c.tailTop = 0
		return 1, nil
	}
	own, err := loadOwnership(ctx, p.DB, pool.ID)
	if err != nil {
		return 0, err
	}
	want := own.ids
	var mine []int
	inSet := map[int]bool{}
	for _, id := range ids {
		if _, ok := want[id]; ok && !inSet[id] {
			inSet[id] = true
			mine = append(mine, id)
		}
	}
	rows := map[int]*newapi.Channel{}
	still, rerr := p.readStates(ctx, pool, mine, rows)
	c.backlog = still
	left = len(still)
	p.mergeLogQuota(ctx, pool, rows)
	if left == 0 && rerr == nil {
		if complete {
			c.tail = top
			c.tailTop = 0
		} else if oldest > low && oldest < top {
			c.tailTop = oldest
			left = 1
		}
	}
	if len(rows) > 0 {
		if aerr := p.applyRows(ctx, pool, want, rows); aerr != nil {
			rerr = errors.Join(rerr, aerr)
		}
	}
	return left, rerr
}

func (p *Pusher) tailActive(ctx context.Context, pool *connection.Pool, low, top int64, enabledPages int) (ids []int, oldest int64, complete bool, fallbackFull bool, err error) {
	ids = []int{}
	seen := map[int]bool{}
	for page := 1; page <= tailPages; page++ {
		rctx, slot, ok := p.takeReadWait(ctx, pool.ID, smoothWaitCap)
		if !ok {
			return ids, oldest, false, false, nil
		}
		pg, ferr := pool.API.LogTailPage(rctx, low, top, page)
		if ferr != nil {
			p.noteUpstreamErr(pool.ID, slot, ferr)
			return nil, 0, false, false, ferr
		}
		if page == 1 && enabledPages > 0 && pg.Total > int64(tailPages*100) {
			logPages := int((pg.Total + 99) / 100)
			if logPages >= enabledPages {
				return nil, 0, false, true, nil
			}
		}
		if pg.Oldest > 0 && (oldest == 0 || pg.Oldest < oldest) {
			oldest = pg.Oldest
		}
		for _, id := range pg.ChannelIDs {
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
		rawCount := pg.RawCount
		if rawCount == 0 && len(pg.ChannelIDs) > 0 {
			rawCount = len(pg.ChannelIDs)
		}
		if rawCount < 100 {
			return ids, oldest, true, false, nil
		}
	}
	return ids, oldest, false, false, nil
}

// errFenceLost answers an applyRows whose fencing lease was taken over: the
// caller's round ends and the (new) writer's loops take over from here. It
// carries syncinfra.ErrLeaseLost — the module's one "the lease is gone"
// answer, which the contract kit and the callers' handling both key on.
var errFenceLost = fmt.Errorf("worker lease lost, cache write aborted: %w", syncinfra.ErrLeaseLost)

// applyRows writes changed placement cache rows to MySQL FIRST and commits the
// in-memory diffCache hashes ONLY AFTER CacheStates succeeds — preventing a
// transient DB failure from silently dropping cache writes on future rounds.
// The write is fenced twice over: an already-demoted writer (one whose lease
// was taken over before this round reached the write) stops here, and every
// cache and snapshot batch then renews the lease inside its own transaction,
// so a writer demoted mid-write (GC pause past its connection's death, a
// batch stalled past the lease TTL) cannot commit behind the successor.
// CacheStates' own DB-side hash diff is the second half of that protection:
// identical content is never written twice. The lease going missing anywhere
// on the way answers errFenceLost, and nothing after that point is written.
func (p *Pusher) applyRows(ctx context.Context, pool *connection.Pool, want map[int]int, rows map[int]*newapi.Channel) error {
	if p.Fence != nil && !p.Fence.Fence(ctx) {
		return errFenceLost
	}
	// 读到的渠道重新获得逐个补读的机会：放弃只对一直读不到的成立。
	resume := make([]int, 0, len(rows))
	for id := range rows {
		resume = append(resume, id)
	}
	p.pointReadsResume(pool.ID, resume)
	changed, nextHashes := p.planDiffCache(pool.ID, rows)
	var err error
	if len(changed) > 0 {
		written, cerr := channels.CacheStatesFenced(ctx, p.DB, pool.ID, changed, p.Fence)
		if cerr != nil {
			if errors.Is(cerr, syncinfra.ErrLeaseLost) {
				// 中途被顶替：已落的批次无害（库里的 diff 挡住接替者重写同一
				// 份内容），后面的批次、快照、批次状态派生都不再写。
				return errors.Join(errFenceLost, cerr)
			}
			err = errors.Join(err, cerr)
		} else {
			p.commitDiffCache(pool.ID, nextHashes)
			refreshChanged.WithLabelValues(poolLabel(pool.ID)).Add(float64(written))
			p.mu.Lock()
			p.changedNow[pool.ID] += written
			p.freshAt[pool.ID] = time.Now()
			p.mu.Unlock()
		}
	}
	chIDs := p.channelsFor(want, rows)
	if len(chIDs) == 0 {
		return err
	}
	ms, merr := channels.Mappings(ctx, p.DB, channels.Filter{IDs: chIDs, IncludeDeleted: true})
	if merr != nil {
		return errors.Join(err, merr)
	}
	if serr := p.snapshots(ctx, ms, pool.ID, rows); errors.Is(serr, errFenceLost) {
		return serr
	}
	// 批次状态派生：快照落库后按子渠道实况回写主表行（仅主表，不级联；
	// SyncSupplyStatuses 内部幂等去重，同值 no-op）。best-effort——函数只记
	// 日志，失败不阻断本轮，下一轮刷新自然重试。
	supplyIDs := make([]int, 0, len(ms))
	for _, m := range ms {
		if m.SupplyID > 0 && !slices.Contains(supplyIDs, m.SupplyID) {
			supplyIDs = append(supplyIDs, m.SupplyID)
		}
	}
	channels.SyncSupplyStatuses(ctx, p.DB, supplyIDs)
	return err
}

func (p *Pusher) channelsFor(want map[int]int, rows map[int]*newapi.Channel) []int {
	out := make([]int, 0, len(rows))
	seen := map[int]bool{}
	for id := range rows {
		if ch, ok := want[id]; ok && !seen[ch] {
			seen[ch] = true
			out = append(out, ch)
		}
	}
	return out
}

func (p *Pusher) mergeLogQuota(ctx context.Context, pool *connection.Pool, rows map[int]*newapi.Channel) {
	for id, c := range rows {
		if c == nil || c.UsedQuota > 0 {
			continue
		}
		rctx, slot, ok := p.takeRead(ctx, pool.ID)
		if !ok {
			return
		}
		stat, err := pool.API.LogStat(rctx, id, newapi.LogQuery{})
		if err != nil {
			p.noteUpstreamErr(pool.ID, slot, err)
			log.Printf("push worker: log stat %s: %s", naslog.KV("pool", pool.ID, "name", pool.Name, "site_channel", id), logged(err))
			return
		}
		if stat.Quota > c.UsedQuota {
			c.UsedQuota = stat.Quota
		}
	}
}

// planDiffCache answers the rows that differ from what the last committed
// round cached in memory, with their new hashes — the in-memory half of the
// diff CacheStates takes on the database. Each row is encoded and hashed
// outside the lock (one JSON document per row); p.mu — the lock every pool's
// round and the drain loop take — is held only for the comparison.
func (p *Pusher) planDiffCache(poolID int64, rows map[int]*newapi.Channel) (map[int]*newapi.Channel, map[int]uint64) {
	pre := make(map[int]hashedRow, len(rows))
	for id, c := range rows {
		switch {
		case c == nil:
			pre[id] = hashedRow{gone: true}
		default:
			b, err := json.Marshal(c)
			if err != nil {
				pre[id] = hashedRow{c: c} // written unhashed, as it always was
				continue
			}
			// 同一个哈希函数（含 0→1 重映射）必须与 CacheStates 落库的那份一致，
			// 内存快路径跳过的行在 DB 侧才会同样跳过。
			pre[id] = hashedRow{c: c, h: channels.CacheRowHash(b), ok: true}
		}
	}
	out := map[int]*newapi.Channel{}
	updates := map[int]uint64{}
	p.mu.Lock()
	prev := p.lastCache[poolID]
	for id, r := range pre {
		switch {
		case r.gone:
			if v, ok := prev[id]; ok && v == 0 {
				continue
			}
			out[id], updates[id] = nil, 0
		case !r.ok:
			out[id] = r.c
		case prev[id] != r.h:
			out[id], updates[id] = r.c, r.h
		}
	}
	p.mu.Unlock()
	return out, updates
}

// hashedRow is one row on its way through planDiffCache: encoded and hashed
// outside the lock (ok), or a row the encoder refused (written unhashed), or
// a channel the site no longer has (gone).
type hashedRow struct {
	c    *newapi.Channel
	h    uint64
	ok   bool
	gone bool
}

func (p *Pusher) commitDiffCache(poolID int64, updates map[int]uint64) {
	if len(updates) == 0 {
		return
	}
	p.mu.Lock()
	if p.lastCache == nil {
		p.lastCache = map[int64]map[int]uint64{}
	}
	if p.lastCache[poolID] == nil {
		p.lastCache[poolID] = make(map[int]uint64, len(updates))
	}
	for id, h := range updates {
		p.lastCache[poolID][id] = h
	}
	p.mu.Unlock()
}

// passPageGiveUp is how many rounds in a row one page of a full pass may fail
// before the pass reads on without it.
const passPageGiveUp = 3

// pageFailed records that page failed this round and answers whether the pass
// reads on without it. A page that fails every time it is asked — the site
// cannot serve that offset, or its rows do not decode — used to hold the pass
// on it for good: nothing after it was reconciled and absence detection never
// ran again. Past the limit the pass moves on; the page's channels are simply
// unseen, which the completed pass hands to the backlog for one-by-one reads,
// and the next full pass asks for the page again. A rate limit or the open
// breaker is the site asking for time, not a verdict on the page: the round
// ends there (the budget slot is cooling anyway) and the count stands.
func (p *Pusher) pageFailed(ctx context.Context, pool *connection.Pool, pass *fullPass, page int, ferr error) bool {
	if ctx.Err() != nil {
		return false // stopping: the next round picks the page up
	}
	if askedForTime(ferr) {
		return false
	}
	if pass.failPage != page {
		pass.failPage, pass.failCount = page, 0
	}
	pass.failCount++
	if pass.failCount < passPageGiveUp {
		return false
	}
	log.Printf("WARN full pass: %s: page %d failed %d rounds in a row, the pass reads on without it (its channels are read one by one from the backlog): %s",
		naslog.KV("pool", pool.ID, "name", pool.Name), page, pass.failCount, logged(ferr))
	pass.failPage, pass.failCount = 0, 0
	if pass.page <= page {
		pass.page = page + 1
	}
	return true
}

// pointGiveUp is how many point reads of one channel may fail in a row before
// the channel is left to the list reads.
const pointGiveUp = 5

// readStates point-reads ids and answers those still unread: the rest of the
// list once the budget runs out, and the ids whose read failed — unless a
// channel failed pointGiveUp rounds in a row, which are given up (nothing may
// hold the list for good: one channel the site cannot serve by id used to
// freeze the backlog, and with it the pool's whole refresh, on that id).
// The error carries this round's failed reads, given-up ones included.
func (p *Pusher) readStates(ctx context.Context, pool *connection.Pool, ids []int, rows map[int]*newapi.Channel) ([]int, error) {
	var unread []int
	var errs []error
	for i, id := range ids {
		if p.pointGivenUp(pool.ID, id) {
			continue
		}
		rctx, slot, ok := p.takeReadWait(ctx, pool.ID, smoothWaitCap)
		if !ok {
			return append(unread, ids[i:]...), errors.Join(errs...)
		}
		c, err := pool.API.Channel(rctx, id)
		switch {
		case errors.Is(err, newapi.ErrNoChannel), err == nil:
			if err == nil {
				rows[id] = &c
			} else {
				rows[id] = nil
			}
			p.pointReadDone(pool.ID, id)
		default:
			p.noteUpstreamErr(pool.ID, slot, err)
			errs = append(errs, fmt.Errorf("channel %d: %w", id, err))
			if p.pointReadFailed(pool.ID, id, ctx.Err() == nil && !askedForTime(err)) {
				unread = append(unread, id)
				continue
			}
			log.Printf("WARN push worker: point read %s: failed %d rounds in a row, left to the list reads: %s",
				naslog.KV("pool", pool.ID, "name", pool.Name, "site_channel", id), pointGiveUp, logged(err))
		}
	}
	return unread, errors.Join(errs...)
}

// askedForTime answers whether err is the site (or our own breaker) asking to
// wait — a rate limit says nothing about the channel asked for.
func askedForTime(err error) bool {
	var rl *newapi.RateLimitedError
	var bo *newapi.BreakerOpenError
	return errors.As(err, &rl) || errors.As(err, &bo)
}

// pointReadDone notes the channel read (or found gone): its point reads start
// over.
func (p *Pusher) pointReadDone(poolID int64, id int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.readFails[poolID], id)
}

// pointReadsResume gives the point reads of a read's channels back (放弃只对
// 一直读不到的成立): the next round may read each of them by id again. Like
// every other readFails access it takes the lock — another pool's round may be
// opening the pool's first entry in the same instant, and an unlocked delete
// racing a map write is a fatal concurrent map write.
func (p *Pusher) pointReadsResume(poolID int64, ids []int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, id := range ids {
		delete(p.readFails[poolID], id)
	}
}

// pointReadFailed notes a failed point read and answers whether the channel
// is still to be read. counts is false for failures that say nothing about
// the channel (a rate limit, a cancelled round): the count stands.
func (p *Pusher) pointReadFailed(poolID int64, id int, counts bool) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !counts {
		return p.readFails[poolID][id] < pointGiveUp
	}
	if p.readFails[poolID] == nil {
		p.readFails[poolID] = map[int]int{}
	}
	p.readFails[poolID][id]++
	return p.readFails[poolID][id] < pointGiveUp
}

// pointGivenUp answers whether channel id is past its point reads.
func (p *Pusher) pointGivenUp(poolID int64, id int) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.readFails[poolID][id] >= pointGiveUp
}

// snapshots writes the merged snapshot columns of the round's channels. A
// storage failure is logged and left to the next round; only a lost lease is
// answered (as errFenceLost), so the round stops writing.
func (p *Pusher) snapshots(ctx context.Context, ms []channels.Mapping, poolID int64, fresh map[int]*newapi.Channel) error {
	pools := p.Pools()
	if pools == nil {
		return nil
	}
	found, down := channels.RowsOf(ms, pools)
	for id, c := range fresh {
		if c != nil {
			found[channels.PoolChannel{PoolID: poolID, NewAPIID: id}] = *c
		}
	}
	// 同步异常台账：本轮逐渠道比对「消耗变少 / 站点模型超出配置」，候选
	// 汇齐后一次落台账（指纹去重，复现只涨次数）。判读在跳过短路之前——
	// 未变化的行不会误报（DB 值 == merged 值），快照写失败也不丢检测。
	watch := channels.NewAnomalyWatcher(pools.Get(poolID), poolID, fresh)
	// lastSnap 在锁内一次读出、锁外逐渠道比对：解析与合并一轮的渠道（每个
	// 投放的缓存行都要解一次 JSON）比读一张 map 慢几个数量级，而 p.mu 是
	// 所有站点的刷新轮与补推循环共用的那把锁。
	lastSnap := make(map[int]channels.Snapshot, len(ms))
	p.mu.Lock()
	for _, m := range ms {
		if last, ok := p.lastSnap[m.ChannelID]; ok {
			lastSnap[m.ChannelID] = last
		}
	}
	p.mu.Unlock()
	batch := make([]channels.SnapshotRow, 0, len(ms))
	for _, m := range ms {
		t := channels.ResolveOf(m, found, down, pools)
		c, _ := channels.MergedOf(pools, t)
		watch.Watch(m, c.UsedQuota)
		// Models 进快照：同步轮把模型现值刷进 models_synced（空读由
		// WriteSnapshots 保留旧值），跳过条件随之带上 Models。
		if last, ok := lastSnap[m.ChannelID]; ok && last.Status == c.Status && last.UsedQuota == c.UsedQuota && last.Models == c.Models {
			continue
		}
		batch = append(batch, channels.SnapshotRow{ChannelID: m.ChannelID,
			Snapshot: channels.Snapshot{Status: c.Status, UsedQuota: c.UsedQuota, Models: c.Models}})
	}
	watch.Record(ctx, p.DB)
	if len(batch) > 0 {
		if err := channels.WriteSnapshotsFenced(ctx, p.DB, batch, p.Fence); err != nil {
			if errors.Is(err, syncinfra.ErrLeaseLost) {
				// 快照批次在续约上被挡下：本轮到此为止（见 applyRows）。
				return errors.Join(errFenceLost, err)
			}
			log.Printf("push worker: write %d snapshots: %v", len(batch), err)
			return nil
		}
		p.mu.Lock()
		for _, r := range batch {
			p.lastSnap[r.ChannelID] = r.Snapshot
		}
		p.mu.Unlock()
	}
	return nil
}

func (p *Pusher) clear(ctx context.Context, j channels.Job) error {
	if err := channels.ClearDirty(ctx, p.DB, j); err != nil && !errors.Is(err, channels.ErrNotFound) {
		return err
	}
	return nil
}

func (p *Pusher) alignKeys(ctx context.Context, pool *connection.Pool, j channels.Job) error {
	m, err := channels.MappingOne(ctx, p.DB, j.ChannelID, channels.Filter{})
	if errors.Is(err, channels.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	pools := p.Pools()
	if pools == nil {
		return nil
	}
	var leads, behind []*channels.Placement
	for i := range m.Placements {
		pl := &m.Placements[i]
		if q := pools.Get(pl.PoolID); pl.State != "created" || q == nil || q.Reason != "" {
			continue
		}
		if pl.PoolID != pool.ID && !pl.KeysDirty {
			leads = append(leads, pl)
		} else {
			behind = append(behind, pl)
		}
	}
	for _, lead := range append(leads, behind...) {
		if lead.PoolID == pool.ID {
			return nil
		}
		ref := pools.Get(lead.PoolID)
		want, err := p.keyStatusesOf(ctx, ref, lead.NewAPIID)
		if errors.Is(err, errRate) {
			return err
		}
		if rej := (*newapi.Rejected)(nil); errors.As(err, &rej) && rej.Status == 0 {
			log.Printf("push worker: keys refused %s: the next placement leads: %v", naslog.KV("channel", j.ChannelID, "pool", ref.ID), err)
			continue
		}
		if err != nil {
			return callErr(ref, err)
		}
		return p.copyKeys(ctx, pool, j, want)
	}
	return nil
}

// keyStatusesOf reads a channel's keys on pool through the read budget — the
// one entry every upstream read takes, list pages and point reads included.
// These two reads (the leading placement's keys, the target's) used to bypass
// it: a backlog of key alignments asked the sites for all of it at once,
// whatever the sites' rate limits and whatever else the budget was holding
// back. Without a token it answers errRate: the job is put off, not failed.
func (p *Pusher) keyStatusesOf(ctx context.Context, pool *connection.Pool, channelID int) ([]newapi.KeyStatus, error) {
	rctx, slot, ok := p.takeReadWait(ctx, pool.ID, smoothWaitCap)
	if !ok {
		return nil, errRate
	}
	keys, err := pool.API.KeyStatuses(rctx, channelID)
	if err != nil {
		p.noteUpstreamErr(pool.ID, slot, err)
	}
	return keys, err
}

func (p *Pusher) copyKeys(ctx context.Context, pool *connection.Pool, j channels.Job, want []newapi.KeyStatus) error {
	have, err := p.keyStatusesOf(ctx, pool, j.NewAPIID)
	if errors.Is(err, errRate) {
		return err
	}
	if err != nil {
		return callErr(pool, err)
	}
	for i := range min(len(want), len(have)) {
		w, h := want[i].Status, have[i].Status
		if w == h || w == 3 || h == 3 {
			continue
		}
		if err := p.takeWrite(ctx, pool.ID); err != nil {
			return err
		}
		if err := pool.API.SetKeyEnabled(ctx, j.NewAPIID, i, w == 1); err != nil {
			p.noteUpstreamErr(pool.ID, 0, err)
			return callErr(pool, err)
		}
	}
	return nil
}

func (p *Pusher) metrics(ctx context.Context) {
	var rows []struct {
		State string
		N     int64
	}
	if err := p.DB.WithContext(ctx).Model(&models.ChannelPlacement{}).
		Select("state, COUNT(*) AS n").Group("state").Scan(&rows).Error; err != nil {
		return
	}
	setPlacementCounts(rows)
	// Per-pool freshness and budget headroom: the dials the sync interval is
	// tuned against (see the design's P0-3 — utilization drives the density
	// decisions, 429 counters confirm them).
	pools := p.Pools()
	if pools == nil {
		return
	}
	now := time.Now()
	for _, pool := range pools.List() {
		label := poolLabel(pool.ID)
		p.mu.Lock()
		t, ok := p.freshAt[pool.ID]
		p.mu.Unlock()
		if ok {
			refreshAge.WithLabelValues(label).Set(now.Sub(t).Seconds())
		}
		budgetRemaining.WithLabelValues(label).Set(float64(p.remainingRead(ctx, pool.ID)))
	}
}

func poolOf(pools *connection.Pools, id int64) *connection.Pool {
	if pools == nil {
		return nil
	}
	return pools.Get(id)
}

func (p *Pusher) auditSystem(ctx context.Context, action string, channelID int, ok bool, detail map[string]any) {
	d := audit.Detail{}
	for k, v := range detail {
		d[k] = v
	}
	if err := audit.Write(ctx, p.DB, audit.Record{ActorName: "system", Action: action,
		Target: "channel", TargetID: strconv.Itoa(channelID), Success: ok, Detail: d}); err != nil {
		log.Printf("audit %s %s: %v", action, naslog.KV("channel", channelID), err)
	}
}
