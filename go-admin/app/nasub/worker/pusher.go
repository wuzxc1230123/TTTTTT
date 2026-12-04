package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"log"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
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
	// steady state, a full reconciliation pass on drift.
	stateEvery = 5 * time.Minute
	stateAgain = time.Minute // while a pass or a backlog is still in flight
	// Near-realtime consume-log export rhythm when upstream exposes
	// GET /api/log/export (1 call per 10s = 18 calls/180s).
	realtimeEvery = 10 * time.Second
	// The request-log sync keeps its own rhythm, one pass every ten minutes,
	// off the realtime beat: the copy is for querying, minutes late at worst,
	// and it must not add to the site's export load on the ten-second beat.
	requestLogEvery = 10 * time.Minute
	// requestLogStartDelay lets the worker's startup settle (pools, cursors)
	// before the first pass.
	requestLogStartDelay = 15 * time.Second
	// requestLogBudget bounds one pool's pass, catching up included; what is
	// left of a backlog resumes on the next pass, and so does the rollup
	// after the pools.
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
	reconcileEvery = 6 * time.Hour
	// Threshold above which drainBacklog compares bulk status=0 paging against
	// individual by-id reads.
	bulkDisableThreshold = 20
	// Max pure status-dirty jobs sent in one POST /api/channel/status/batch.
	statusBatchLimit = 50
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
	// LogSync copies the site's export into the request-log tables, on the
	// ten-minute loop; nil = the request log is off and the realtime path is
	// exactly what it was.
	LogSync *requestlog.Syncer

	// Legacy fallback limiter kept for tests that inject stateRate directly.
	stateRate rateWindow

	mu         sync.Mutex
	cooling    map[int64]time.Time // pool -> until when writes are left alone
	due        map[int64]time.Time // pool -> when its channels are read next
	poolLocks  map[int64]*sync.Mutex
	lastCache  map[int64]map[int]uint64
	offset     map[int64]time.Duration
	finger     map[int64]string
	probeCount map[int64]probeCounts
	tail       map[int64]int64
	tailTop    map[int64]int64
	realtimeAt map[int64]int64
	auditAt    map[int64]int64
	lastFull   map[int64]time.Time
	pass       map[int64]*fullPass
	backlog    map[int64][]int
	lastSnap   map[int]channels.Snapshot
	loadedCur  map[int64]bool

	// Per-pool runtime capability flags: auto-detected and downgraded cleanly
	// on legacy or forked new-api deployments.
	bulkDisabled   map[int64]bool
	exportDisabled map[int64]bool
	auditDisabled  map[int64]bool
	batchStatusOff map[int64]bool
}

type probeCounts struct {
	enabled    int
	disabled   int
	typeCounts map[string]int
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
}

// Run splits into the drain loop, the refresh loop, the 10-second
// near-realtime log-export loop, and (when the request log is synced) its
// ten-minute loop, until ctx ends.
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
	go func() {
		defer wg.Done()
		p.refreshLoop(ctx, every)
	}()
	go func() {
		defer wg.Done()
		p.realtimeLoop(ctx)
	}()
	go func() {
		defer wg.Done()
		p.requestLogLoop(ctx)
	}()
	p.drainLoop(ctx)
	wg.Wait()
}

func (p *Pusher) poolLock(poolID int64) *sync.Mutex {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.poolLocks == nil {
		p.poolLocks = map[int64]*sync.Mutex{}
	}
	lk, ok := p.poolLocks[poolID]
	if !ok {
		lk = &sync.Mutex{}
		p.poolLocks[poolID] = lk
	}
	return lk
}

func (p *Pusher) takeRead(ctx context.Context, poolID int64) (context.Context, int, bool) {
	return p.takeReadWait(ctx, poolID, 0)
}

func (p *Pusher) takeReadWait(ctx context.Context, poolID int64, maxWait time.Duration) (context.Context, int, bool) {
	if p.Budget != nil {
		return p.Egress.TakeWait(ctx, p.Budget, poolID, maxWait)
	}
	if p.stateRate.take(int(poolID), 1) == 0 {
		return ctx, 0, false
	}
	return ctx, 0, true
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
	if err == nil || p.Budget == nil {
		return
	}
	var rl *newapi.RateLimitedError
	if errors.As(err, &rl) {
		d := rl.RetryAfter
		if d <= 0 {
			d = 30 * time.Second
		}
		p.Budget.Cooldown(poolID, slot, d)
		return
	}
	if strings.Contains(err.Error(), "HTTP 429") {
		p.Budget.Cooldown(poolID, slot, 30*time.Second)
	}
}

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

// RealtimeTick runs one 10-second near-realtime pass across all live pools:
// 1) consume-log export (LogExportAPI) for near-realtime spend updates, and
// 2) operation audit polling (AuditEventsAPI) for second-level detection of
//    off-band manual channel edits/disables/deletes.
func (p *Pusher) RealtimeTick(ctx context.Context) {
	p.ensureMaps()
	pools := p.Pools()
	if pools == nil {
		return
	}
	for _, pool := range pools.List() {
		if ctx.Err() != nil || pool.Reason != "" || pool.API == nil {
			continue
		}
		p.mu.Lock()
		expOff := p.exportDisabled[pool.ID]
		audOff := p.auditDisabled[pool.ID]
		p.mu.Unlock()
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
		return
	}
	defer lk.Unlock()

	p.restoreCursor(ctx, pool.ID)
	now := time.Now().Unix()
	low := p.auditAt[pool.ID]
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
	sum, err := aud.ChannelAuditEvents(rctx, low, now)
	if errors.Is(err, newapi.ErrAuditUnsupported) {
		p.mu.Lock()
		p.auditDisabled[pool.ID] = true
		p.mu.Unlock()
		return
	}
	if err != nil {
		p.noteUpstreamErr(pool.ID, slot, err)
		return
	}
	p.auditAt[pool.ID] = now
	defer p.persistCursor(ctx, pool.ID)

	if sum.BulkChange {
		// Batch/tag change occurred on the panel: wake up the pool's regular
		// sync immediately instead of waiting for the next 5-minute tick.
		p.mu.Lock()
		delete(p.due, pool.ID)
		p.mu.Unlock()
		if p.pass[pool.ID] != nil {
			p.pass[pool.ID].dirtyAgain = true
		} else {
			p.pass[pool.ID] = &fullPass{started: time.Now(), page: 1, seen: map[int]bool{}}
		}
	}
	if len(sum.ChannelIDs) == 0 {
		return
	}
	idx, err := channels.PoolIndex(ctx, p.DB, pool.ID)
	if err != nil {
		return
	}
	want := make(map[int]int, len(idx))
	name := make(map[int]string, len(idx))
	for _, e := range idx {
		want[e.NewAPIID] = e.ChannelID
		name[e.NewAPIID] = e.Name
	}
	var hitIDs []int
	for _, id := range sum.ChannelIDs {
		if _, ok := want[id]; ok {
			hitIDs = append(hitIDs, id)
		}
	}
	if len(hitIDs) == 0 {
		return
	}
	// A script editing channel after channel must not hold the ten-second loop
	// for minutes, nor live off the pool's read budget: the newest auditReadCap
	// are read now, the rest wait for the regular round.
	if len(hitIDs) > auditReadCap {
		hitIDs = hitIDs[:auditReadCap]
	}
	rows := map[int]*newapi.Channel{}
	_, _ = p.readStates(ctx, pool, hitIDs, rows)
	p.mergeLogQuota(ctx, pool, rows)
	if len(rows) > 0 {
		for id, c := range rows {
			if c != nil && c.Status != 1 && want[id] > 0 {
				channels.RegisterBillCheck(ctx, p.DB, pool.ID, id, want[id], "disabled", name[id])
			}
		}
		_ = p.applyRows(ctx, pool, want, rows)
	}
}

func (p *Pusher) realtimePool(ctx context.Context, pool *connection.Pool, exp newapi.LogExportAPI) {
	lk := p.poolLock(pool.ID)
	if !lk.TryLock() {
		return // a full pass or refresh round already owns this pool
	}
	defer lk.Unlock()

	p.restoreCursor(ctx, pool.ID)
	now := time.Now().Unix()
	low := p.realtimeAt[pool.ID]
	if low == 0 {
		low = p.tail[pool.ID]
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
		p.mu.Lock()
		p.exportDisabled[pool.ID] = true
		p.mu.Unlock()
		return
	}
	if err != nil {
		p.noteUpstreamErr(pool.ID, slot, err)
		return
	}
	p.realtimeAt[pool.ID] = now
	defer p.persistCursor(ctx, pool.ID)
	if len(deltas) == 0 {
		return
	}
	idx, err := channels.PoolIndex(ctx, p.DB, pool.ID)
	if err != nil {
		return
	}
	want := make(map[int]int, len(idx))
	name := make(map[int]string, len(idx))
	for _, e := range idx {
		want[e.NewAPIID] = e.ChannelID
		name[e.NewAPIID] = e.Name
	}
	var hitIDs []int
	for _, d := range deltas {
		if _, ok := want[d.ChannelID]; ok {
			hitIDs = append(hitIDs, d.ChannelID)
		}
	}
	if len(hitIDs) == 0 {
		return
	}
	// Point-read the small set of channels that actually spent in the last 10s
	// (capped to avoid starving rotation on giant bursts; remaining channels
	// catch up on the next regular round).
	if len(hitIDs) > 30 {
		hitIDs = hitIDs[:30]
	}
	rows := map[int]*newapi.Channel{}
	_, _ = p.readStates(ctx, pool, hitIDs, rows)
	p.mergeLogQuota(ctx, pool, rows)
	if len(rows) > 0 {
		for id, c := range rows {
			if c != nil && c.Status != 1 && want[id] > 0 {
				channels.RegisterBillCheck(ctx, p.DB, pool.ID, id, want[id], "disabled", name[id])
			}
		}
		_ = p.applyRows(ctx, pool, want, rows)
	}
}

// requestLogLoop runs the request-log sync: a first pass shortly after the
// worker starts, then one every requestLogEvery. Nothing runs when the sync
// is off (LogSync nil).
func (p *Pusher) requestLogLoop(ctx context.Context) {
	if p.LogSync == nil {
		return
	}
	t := time.NewTimer(requestLogStartDelay)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		p.RequestLogTick(ctx)
		t.Reset(requestLogEvery)
	}
}

// RequestLogTick is one pass of the request-log sync: every live pool whose
// client streams the export is brought up to now, one pool at a time, and
// then the hour rollup the page reads is brought up to the rows. It keeps
// its own rhythm (requestLogEvery) apart from the realtime spend tick: the
// copy is for querying, so it is minutes late at worst — and it never adds
// to the site's export load on the ten-second beat.
func (p *Pusher) RequestLogTick(ctx context.Context) {
	sync := p.LogSync
	if sync == nil {
		return
	}
	p.ensureMaps()
	pools := p.Pools()
	if pools == nil {
		return
	}
	for _, pool := range pools.List() {
		if ctx.Err() != nil {
			return
		}
		p.mu.Lock()
		off := p.exportDisabled[pool.ID]
		p.mu.Unlock()
		if pool.Reason != "" || pool.API == nil {
			continue
		}
		stream, ok := pool.API.(newapi.LogStreamAPI)
		if !ok {
			continue // 该站点的客户端不能逐行导出：无从同步
		}
		if off {
			// 实时刷新（或上一轮）已经探明这个站点没有导出：同一个接口，不再
			// 问；原因记在游标行上，这个站点为什么没有日志有处可查。
			if merr := requestlog.MarkUnsupported(ctx, p.DB, pool.ID); merr != nil {
				log.Printf("request log sync: mark pool %d unsupported: %v", pool.ID, merr)
			}
			continue
		}
		p.syncRequestLogs(ctx, pool, stream, sync)
	}
	if ctx.Err() != nil {
		return
	}
	// 汇总跟着行走：页面的数字最多比已入库的晚这一轮。
	rctx, cancel := context.WithTimeout(ctx, requestLogBudget)
	defer cancel()
	if err := requestlog.RollupRound(rctx, p.DB, time.Now().Unix(), sync.Retention()); err != nil {
		log.Printf("request log sync: roll up: %v", err)
	}
}

// syncRequestLogs brings one pool's request log up to date: window after
// window until the pool is current, the pass's budget is spent, or the site
// refuses. The pool's lock is taken per window, the way the realtime tick
// takes it per export: the two never export one pool at once (the site lets
// a user run a single export), and between two windows the realtime tick
// gets its turn — a pool it holds right now is left for the next pass, whose
// window reaches back over this one.
func (p *Pusher) syncRequestLogs(ctx context.Context, pool *connection.Pool, stream newapi.LogStreamAPI, sync *requestlog.Syncer) {
	pctx, cancel := context.WithTimeout(ctx, requestLogBudget)
	defer cancel()
	for range requestLogMaxWindows {
		if !p.logWindow(pctx, pool, stream, sync) {
			return
		}
	}
}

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
		log.Printf("request log sync: plan pool %d: %v", pool.ID, err)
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
		if merr := requestlog.MarkUnsupported(ctx, p.DB, pool.ID); merr != nil {
			log.Printf("request log sync: mark pool %d unsupported: %v", pool.ID, merr)
		}
		return true
	}
	broke := err != nil && !errors.Is(err, requestlog.ErrWindowFull)
	if broke {
		p.noteUpstreamErr(pool.ID, slot, err)
	}
	stored, cerr := sync.Commit(ctx, pool.ID, plan, stat.Served, err == nil && stat.Complete())
	if cerr != nil {
		log.Printf("request log sync: commit pool %d: %v", pool.ID, cerr)
		sync.Fail(ctx, pool.ID, cerr)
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
	p.mu.Lock()
	p.exportDisabled[poolID] = true
	p.mu.Unlock()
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
	skip := p.skip()
	p.mu.Lock()
	for pid, off := range p.batchStatusOff {
		if off {
			skip = append(skip, pid)
		}
	}
	p.mu.Unlock()
	jobs, err := channels.ClaimStatusBatch(ctx, p.DB, skip, statusBatchLimit)
	if err != nil || len(jobs) < 2 {
		return false
	}
	poolID := jobs[0].PoolID
	wantStatus := jobs[0].WantStatus
	pool := poolOf(p.Pools(), poolID)
	batchAPI, hasBatch := newapi.BatchStatusAPI(nil), false
	if pool != nil && pool.Reason == "" && pool.API != nil {
		batchAPI, hasBatch = pool.API.(newapi.BatchStatusAPI)
	}
	if !hasBatch {
		p.mu.Lock()
		p.batchStatusOff[poolID] = true
		p.mu.Unlock()
		for _, j := range jobs {
			p.run(ctx, j)
		}
		return true
	}
	if err := p.takeWrite(ctx, poolID); err != nil {
		for _, j := range jobs {
			_ = channels.Backoff(ctx, p.DB, j.ChannelID, j.PoolID, pushCooldown, err.Error(), false)
		}
		p.cool(poolID)
		return true
	}
	ids := make([]int, len(jobs))
	for i, j := range jobs {
		ids[i] = j.NewAPIID
	}
	if _, err := batchAPI.BatchSetStatus(ctx, ids, wantStatus); err != nil {
		p.noteUpstreamErr(poolID, 0, err)
		var rej *newapi.Rejected
		// 404/405: legacy new-api lacks /status/batch — disable batch mode for
		// this pool and fall back cleanly to single-channel reconcile.
		if strings.Contains(err.Error(), "HTTP 404") || strings.Contains(err.Error(), "HTTP 405") || (errors.As(err, &rej) && (rej.Status == 404 || rej.Status == 405)) {
			p.mu.Lock()
			p.batchStatusOff[poolID] = true
			p.mu.Unlock()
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
			if !je.limited && (je.rejected || j.Attempts+1 >= pushMaxAttempts) {
				if gerr := channels.GiveUpDirty(ctx, p.DB, j, dirtyGiveUpPark, je.msg); gerr == nil {
					p.auditSystem(ctx, "channel.sync", j.ChannelID, false, map[string]any{"error": je.msg, "pool_id": j.PoolID, "attempts": j.Attempts + 1})
					continue
				} else if !errors.Is(gerr, channels.ErrNotFound) {
					log.Printf("push worker: give up dirty channel %d in pool %d: %v", j.ChannelID, j.PoolID, gerr)
				}
			}
			after := min(30*time.Second<<min(j.Attempts, 7), pushBackoffMax)
			if je.limited {
				after = pushCooldown
			}
			_ = channels.Backoff(ctx, p.DB, j.ChannelID, j.PoolID, after, je.msg, !je.limited)
		}
		return true
	}
	// Batch succeeded: register bill watches (if disabling), recache, and clear dirty flags.
	for _, j := range jobs {
		if wantStatus != 1 {
			channels.RegisterBillCheck(ctx, p.DB, pool.ID, j.NewAPIID, j.ChannelID, "disabled", j.Name)
		}
		if c, exists, cerr := p.current(ctx, pool, j); cerr == nil && exists && c != nil {
			channels.Recache(ctx, p.DB, pool, j.NewAPIID, *c, func(row *newapi.Channel) {
				row.Status = wantStatus
			}, j.ChannelID)
			p.invalidateSnap(j.ChannelID)
		}
		_ = p.clear(ctx, j)
	}
	return true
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
	log.Printf("push worker: pool %d %q: %s", pool.ID, pool.Name, logged(err))
	var rl *newapi.RateLimitedError
	if errors.As(err, &rl) || strings.Contains(err.Error(), ": HTTP 429:") {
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

func write(poolID int64) error {
	if pushRate.take(int(poolID), 1) == 0 {
		return errRate
	}
	return nil
}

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
			log.Printf("push worker: channel %d in pool %d: %s", j.ChannelID, j.PoolID, logged(err))
		}
		return
	}
	p.cool(j.PoolID)
	if !je.limited && (je.rejected || j.Attempts+1 >= pushMaxAttempts) {
		if j.State == "pushing" {
			if err := channels.FailPush(ctx, p.DB, j.ChannelID, j.PoolID, je.msg); err != nil {
				log.Printf("push worker: give up channel %d in pool %d: %v", j.ChannelID, j.PoolID, err)
				return
			}
			p.auditSystem(ctx, "channel.push", j.ChannelID, false, map[string]any{"error": je.msg, "pool_id": j.PoolID})
			return
		}
		// 补推同一条上限：站点明确拒绝（如登录凭据账号被远端禁启停）或
		// 连续失败到次，就停掉定时重试——脏标记保留，运营侧下一次编辑/
		// 启停该渠道（MarkDirty）把 next_attempt_at 拉回当下，自然再试。
		// lease 已易主（新一轮标脏）或落库失败：按下面的普通退避继续。
		if gerr := channels.GiveUpDirty(ctx, p.DB, j, dirtyGiveUpPark, je.msg); gerr == nil {
			p.auditSystem(ctx, "channel.sync", j.ChannelID, false, map[string]any{"error": je.msg, "pool_id": j.PoolID, "attempts": j.Attempts + 1})
			return
		} else if !errors.Is(gerr, channels.ErrNotFound) {
			log.Printf("push worker: give up dirty channel %d in pool %d: %v", j.ChannelID, j.PoolID, gerr)
		}
	}
	after := min(30*time.Second<<min(j.Attempts, 7), pushBackoffMax)
	if je.limited {
		after = pushCooldown
	}
	if err := channels.Backoff(ctx, p.DB, j.ChannelID, j.PoolID, after, je.msg, !je.limited); err != nil && !errors.Is(err, channels.ErrNotFound) {
		log.Printf("push worker: put off channel %d in pool %d: %v", j.ChannelID, j.PoolID, err)
	}
}

func (p *Pusher) create(ctx context.Context, pool *connection.Pool, j channels.Job) error {
	if found, err := p.byRemark(ctx, pool, j); err != nil || found {
		return err
	}
	return &jobErr{msg: "系统不保存密钥，该渠道当时未能推送到站点；请删除后重新上号，或在「修改渠道」重新提交密钥保存", rejected: true}
}

func (p *Pusher) byRemark(ctx context.Context, pool *connection.Pool, j channels.Job) (bool, error) {
	var ids []int
	var err error
	for page := 1; page <= 3; page++ {
		if err := p.takeWrite(ctx, pool.ID); err != nil {
			return false, err
		}
		cs, total, cerr := pool.API.RecentChannels(ctx, page)
		if cerr != nil {
			p.noteUpstreamErr(pool.ID, 0, cerr)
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
		log.Printf("ORPHAN new-api channels %v in pool %d share remark=%s: channel %d takes %d", ids[1:], pool.ID, j.Remark, j.ChannelID, ids[0])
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
	ok := true
	if err := pool.API.DeleteChannel(ctx, newapiID); err != nil {
		ok, detail["error"] = false, callErr(pool, err).msg
		log.Printf("ORPHAN new-api channel %d in pool %d remark=%s: its channel is gone and the compensating delete failed", newapiID, pool.ID, j.Remark)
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
		}, j.ChannelID)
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
				log.Printf("push worker: enqueue pool %d sync: %v", pool.ID, err)
			}
			continue
		}
		p.RefreshOne(ctx, pool.ID)
	}
}

func (p *Pusher) RefreshOne(ctx context.Context, poolID int64) error {
	p.ensureMaps()
	pool := poolOf(p.Pools(), poolID)
	if pool == nil || pool.Reason != "" {
		return nil
	}
	every := p.Every
	if every <= 0 {
		every = stateEvery
	}
	lk := p.poolLock(poolID)
	lk.Lock()
	defer lk.Unlock()

	left, err := p.refreshPool(ctx, pool, every)
	next := every
	if p.pass[pool.ID] != nil || left > 0 {
		next = stateAgain
	}
	p.mu.Lock()
	p.due[pool.ID] = time.Now().Add(next)
	p.mu.Unlock()

	if err != nil && ctx.Err() == nil {
		log.Printf("push worker: read the channels of pool %d, those not read stay as last read: %s", pool.ID, logged(err))
	}
	return err
}

func (p *Pusher) ensureMaps() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.due == nil {
		p.due, p.offset = map[int64]time.Time{}, map[int64]time.Duration{}
		p.poolLocks = map[int64]*sync.Mutex{}
		p.lastCache = map[int64]map[int]uint64{}
		p.finger, p.tail, p.tailTop = map[int64]string{}, map[int64]int64{}, map[int64]int64{}
		p.realtimeAt, p.auditAt = map[int64]int64{}, map[int64]int64{}
		p.probeCount = map[int64]probeCounts{}
		p.lastFull = map[int64]time.Time{}
		p.pass, p.backlog, p.lastSnap = map[int64]*fullPass{}, map[int64][]int{}, map[int]channels.Snapshot{}
		p.loadedCur = map[int64]bool{}
		p.bulkDisabled = map[int64]bool{}
		p.exportDisabled = map[int64]bool{}
		p.auditDisabled = map[int64]bool{}
		p.batchStatusOff = map[int64]bool{}
	}
}

func (p *Pusher) restoreCursor(ctx context.Context, poolID int64) {
	if p.Cursors == nil || p.loadedCur[poolID] {
		return
	}
	p.loadedCur[poolID] = true
	if ids := p.Cursors.LoadBacklog(ctx, poolID); len(ids) > 0 && len(p.backlog[poolID]) == 0 {
		p.backlog[poolID] = ids
	}
	c, ok := p.Cursors.Load(ctx, poolID)
	if !ok {
		return
	}
	if p.finger[poolID] == "" && c.Finger != "" {
		p.finger[poolID] = c.Finger
	}
	if p.tail[poolID] == 0 && c.TailLow > 0 {
		p.tail[poolID] = c.TailLow
	}
	if p.tailTop[poolID] == 0 && c.TailTop > 0 {
		p.tailTop[poolID] = c.TailTop
	}
	if p.realtimeAt[poolID] == 0 && c.RealtimeAt > 0 {
		p.realtimeAt[poolID] = c.RealtimeAt
	}
	if p.auditAt[poolID] == 0 && c.AuditAt > 0 {
		p.auditAt[poolID] = c.AuditAt
	}
	if p.lastFull[poolID].IsZero() && c.LastFull > 0 {
		p.lastFull[poolID] = time.Unix(c.LastFull, 0)
	}
	if p.pass[poolID] == nil && c.PassPage > 1 {
		started := time.Now()
		if c.PassStarted > 0 {
			started = time.Unix(c.PassStarted, 0)
		}
		seen, hasSeen := p.Cursors.LoadPassSeen(ctx, poolID)
		if !hasSeen {
			seen = map[int]bool{}
		}
		p.pass[poolID] = &fullPass{
			started:        started,
			page:           c.PassPage,
			seen:           seen,
			dirtyAgain:     c.DirtyAgain,
			resumedPartial: !hasSeen, // if seen-set expired, never falsely mark 1..(page-1) absent
		}
	}
}

func (p *Pusher) persistCursor(ctx context.Context, poolID int64) {
	if p.Cursors == nil {
		return
	}
	cur := syncinfra.PoolCursor{
		Finger:     p.finger[poolID],
		TailLow:    p.tail[poolID],
		TailTop:    p.tailTop[poolID],
		RealtimeAt: p.realtimeAt[poolID],
		AuditAt:    p.auditAt[poolID],
		LastFull:   p.lastFull[poolID].Unix(),
	}
	if p.lastFull[poolID].IsZero() {
		cur.LastFull = 0
	}
	if pass := p.pass[poolID]; pass != nil {
		cur.PassPage = pass.page
		cur.PassStarted = pass.started.Unix()
		cur.DirtyAgain = pass.dirtyAgain
	}
	p.Cursors.Save(ctx, poolID, cur)
	p.Cursors.SaveBacklog(ctx, poolID, p.backlog[poolID])
}

func (p *Pusher) refreshPool(ctx context.Context, pool *connection.Pool, every time.Duration) (left int, err error) {
	p.ensureMaps()
	p.restoreCursor(ctx, pool.ID)
	defer p.persistCursor(ctx, pool.ID)

	if ids := p.backlog[pool.ID]; len(ids) > 0 {
		left, err = p.drainBacklog(ctx, pool, ids)
		p.billChecks(ctx, pool)
		return left, err
	}
	fp, counts, err := p.probe(ctx, pool)
	if err != nil {
		return 0, err
	}
	p.probeCount[pool.ID] = counts
	drift := p.finger[pool.ID] != "" && p.finger[pool.ID] != fp
	if p.pass[pool.ID] != nil {
		if drift {
			p.pass[pool.ID].dirtyAgain = true
		}
	} else if drift || p.finger[pool.ID] == "" || time.Since(p.lastFull[pool.ID]) > reconcileEvery {
		if p.Cursors != nil {
			p.Cursors.ClearPassSeen(ctx, pool.ID)
		}
		p.pass[pool.ID] = &fullPass{started: time.Now(), page: 1, seen: map[int]bool{}}
	}
	p.finger[pool.ID] = fp
	if p.pass[pool.ID] != nil {
		left, err = p.passRound(ctx, pool)
	} else {
		left, err = p.targeted(ctx, pool, every)
	}
	p.billChecks(ctx, pool)
	return left, err
}

func (p *Pusher) CheckOneBill(ctx context.Context, poolID int64, channelID, newAPIID int) (closed bool, retryAfter time.Duration, err error) {
	row, ok := channels.BillCheckByChannel(ctx, p.DB, channelID)
	if !ok || row.Done {
		return true, 0, nil
	}
	pools := p.Pools()
	pl := poolOf(pools, poolID)
	if pl == nil || pl.Reason != "" || pl.API == nil {
		return false, channels.BillCheckEvery, nil
	}
	rctx, slot, ok := p.takeRead(ctx, poolID)
	if !ok {
		return false, 30 * time.Second, nil
	}
	stat, err := pl.API.LogStat(rctx, newAPIID, newapi.LogQuery{})
	if err != nil {
		p.noteUpstreamErr(poolID, slot, err)
		return false, channels.BillCheckEvery, err
	}
	now := time.Now().Unix()
	if !channels.WriteWatchedBill(ctx, p.DB, pools, poolID, channelID, stat.Quota) {
		channels.DeferBillCheck(ctx, p.DB, channelID, now+int64(channels.BillCheckEvery.Seconds()))
		return false, channels.BillCheckEvery, nil
	}
	p.invalidateSnap(channelID)
	if channels.ReadBillCheck(ctx, p.DB, channelID, stat.Quota, now) {
		log.Printf("bill check: channel %d (%s) settled at %d", channelID, row.TargetName, stat.Quota)
		return true, 0, nil
	}
	return false, channels.BillCheckEvery, nil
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
			_ = p.Queue.EnqueueBillCheck(ctx, syncinfra.BillCheckPayload{
				PoolID: row.PoolId, ChannelID: row.ChannelId, NewAPIID: row.NewApiId,
			}, 0)
			continue
		}
		_, _, _ = p.CheckOneBill(ctx, row.PoolId, row.ChannelId, row.NewApiId)
	}
}

func (p *Pusher) drainBacklog(ctx context.Context, pool *connection.Pool, ids []int) (left int, err error) {
	idx, err := channels.PoolIndex(ctx, p.DB, pool.ID)
	if err != nil {
		return len(ids), err
	}
	want := make(map[int]int, len(idx))
	name := make(map[int]string, len(idx))
	for _, e := range idx {
		want[e.NewAPIID] = e.ChannelID
		name[e.NewAPIID] = e.Name
	}

	rows := map[int]*newapi.Channel{}
	remainingIDs := ids

	disabledTotal := p.probeCount[pool.ID].disabled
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
				log.Printf("push worker: pool %d %q: bulk disabled scan page %d failed, falling back to point reads: %s",
					pool.ID, pool.Name, page, logged(berr))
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
	if len(remainingIDs) > 0 {
		left, rerr = p.readStates(ctx, pool, remainingIDs, rows)
		p.backlog[pool.ID] = remainingIDs[len(remainingIDs)-left:]
	} else {
		p.backlog[pool.ID] = nil
		left = 0
	}

	if rerr != nil {
		log.Printf("push worker: pool %d %q: %d backlog ids left unread, retried next round: %s",
			pool.ID, pool.Name, left, logged(rerr))
		rerr = nil
	}
	p.mergeLogQuota(ctx, pool, rows)
	if len(rows) > 0 {
		for id, c := range rows {
			if c != nil && c.Status != 1 && want[id] > 0 {
				channels.RegisterBillCheck(ctx, p.DB, pool.ID, id, want[id], "disabled", name[id])
			}
		}
		if aerr := p.applyRows(ctx, pool, want, rows); aerr != nil {
			rerr = errors.Join(rerr, aerr)
		}
	}
	return left, rerr
}

// tryFastBulkPass accelerates large full passes (enabledTotal > 100) by
// pulling chunks of up to 2000 rows per call via /api/channel/search grouped
// by channel type (from probe's type_counts). If the upstream deployment caps
// /api/channel/search to <=100 items or errors, it flags bulkDisabled[pool.ID]
// and returns handled=false so passRound falls back cleanly to RecentEnabled.
func (p *Pusher) tryFastBulkPass(ctx context.Context, pool *connection.Pool, want map[int]int, pass *fullPass) (handled bool, err error) {
	if pass.page != 1 {
		return false, nil
	}
	pc := p.probeCount[pool.ID]
	if pc.enabled <= newapi.ChannelPageSize {
		return false, nil
	}
	p.mu.Lock()
	disabled := p.bulkDisabled[pool.ID]
	p.mu.Unlock()
	if disabled {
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
				p.mu.Lock()
				p.bulkDisabled[pool.ID] = true
				p.mu.Unlock()
				_ = flush()
				return false, nil
			}
			// Auto-detect forked deployments that clamp /search page_size <= 100.
			if page == 1 && total > newapi.ChannelPageSize && len(cs) <= newapi.ChannelPageSize {
				p.mu.Lock()
				p.bulkDisabled[pool.ID] = true
				p.mu.Unlock()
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

func (p *Pusher) passRound(ctx context.Context, pool *connection.Pool) (left int, err error) {
	idx, err := channels.PoolIndex(ctx, p.DB, pool.ID)
	if err != nil {
		return 0, err
	}
	want := make(map[int]int, len(idx))
	for _, e := range idx {
		want[e.NewAPIID] = e.ChannelID
	}
	pass := p.pass[pool.ID]

	// Fast path: bulk search by type (50x fewer HTTP calls on standard new-api).
	whole := false
	if handled, berr := p.tryFastBulkPass(ctx, pool, want, pass); handled {
		if berr != nil {
			return 1, berr
		}
		whole = true
	}

	if !whole {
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

		pagesRead := 0
		pendingFlush := 0
		knownTotal := -1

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
				type pageRes struct {
					page  int
					cs    []newapi.ListedChannel
					total int
					err   error
					ran   bool
				}
				results := make([]pageRes, batchN)
				g, gctx := errgroup.WithContext(ctx)
				for i := 0; i < batchN; i++ {
					pg := pass.page + i
					rctx, slot, ok := p.takeReadWait(gctx, pool.ID, smoothWaitCap)
					if !ok {
						break
					}
					results[i].page = pg
					results[i].ran = true
					idxI := i
					g.Go(func() error {
						cs, total, ferr := pool.API.RecentEnabled(rctx, pg)
						if ferr != nil {
							p.noteUpstreamErr(pool.ID, slot, ferr)
						}
						results[idxI].cs, results[idxI].total, results[idxI].err = cs, total, ferr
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
					if res.err != nil {
						_ = flush()
						return 1, res.err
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
					if len(res.cs) == 0 || res.page*newapi.ChannelPageSize >= res.total {
						whole = true
						break
					}
				}
				if pendingFlush >= passFlushPages {
					if ferr := flush(); ferr != nil {
						return 1, ferr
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
			page := pass.page
			cs, total, ferr := pool.API.RecentEnabled(rctx, page)
			if ferr != nil {
				p.noteUpstreamErr(pool.ID, slot, ferr)
				_ = flush()
				return 1, ferr
			}
			knownTotal = total
			pass.page = page + 1
			pagesRead++
			pendingFlush++
			for _, c := range cs {
				if _, mine := want[c.ID]; mine {
					row := c.Channel
					rows[c.ID] = &row
					pass.seen[c.ID] = true
					batchSeen = append(batchSeen, c.ID)
				}
			}
			if pendingFlush >= passFlushPages {
				if ferr := flush(); ferr != nil {
					return 1, ferr
				}
				pendingFlush = 0
			}
			if whole = len(cs) == 0 || page*newapi.ChannelPageSize >= total; whole {
				break
			}
		}

		if ferr := flush(); ferr != nil {
			return 1, ferr
		}
	}

	if whole {
		dirtyAgain := pass.dirtyAgain
		resumedPartial := pass.resumedPartial
		p.pass[pool.ID] = nil
		p.lastFull[pool.ID] = time.Now()
		p.tail[pool.ID] = pass.started.Unix()
		p.tailTop[pool.ID] = 0
		if p.Cursors != nil {
			p.Cursors.ClearPassSeen(ctx, pool.ID)
		}
		p.prunePoolCache(pool.ID, want)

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
			for _, e := range idx {
				if !pass.seen[e.NewAPIID] && !stale[e.NewAPIID] {
					rest = append(rest, e.NewAPIID)
				}
			}
			p.backlog[pool.ID] = rest
			if len(rest) > 0 {
				left = 1
			}
		}
		if dirtyAgain {
			p.pass[pool.ID] = &fullPass{started: time.Now(), page: 1, seen: map[int]bool{}}
			left = 1
		}
	} else {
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
	low := p.tail[pool.ID]
	top := p.tailTop[pool.ID]
	if top == 0 {
		if low == 0 {
			low = time.Now().Add(-every).Unix()
		}
		top = time.Now().Unix()
		p.tailTop[pool.ID] = top
	}
	enabledPages := (p.probeCount[pool.ID].enabled + newapi.ChannelPageSize - 1) / newapi.ChannelPageSize
	ids, oldest, complete, fallbackFull, terr := p.tailActive(ctx, pool, low, top, enabledPages)
	if terr != nil {
		p.pass[pool.ID] = &fullPass{started: time.Now(), page: 1, seen: map[int]bool{}}
		p.tailTop[pool.ID] = 0
		return 1, terr
	}
	if fallbackFull {
		p.pass[pool.ID] = &fullPass{started: time.Now(), page: 1, seen: map[int]bool{}}
		p.tailTop[pool.ID] = 0
		return 1, nil
	}
	idx, err := channels.PoolIndex(ctx, p.DB, pool.ID)
	if err != nil {
		return 0, err
	}
	want := make(map[int]int, len(idx))
	for _, e := range idx {
		want[e.NewAPIID] = e.ChannelID
	}
	var mine []int
	inSet := map[int]bool{}
	for _, id := range ids {
		if _, ok := want[id]; ok && !inSet[id] {
			inSet[id] = true
			mine = append(mine, id)
		}
	}
	rows := map[int]*newapi.Channel{}
	left, rerr := p.readStates(ctx, pool, mine, rows)
	p.backlog[pool.ID] = mine[len(mine)-left:]
	p.mergeLogQuota(ctx, pool, rows)
	if left == 0 && rerr == nil {
		if complete {
			p.tail[pool.ID] = top
			p.tailTop[pool.ID] = 0
		} else if oldest > low && oldest < top {
			p.tailTop[pool.ID] = oldest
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

// applyRows writes changed placement cache rows to MySQL FIRST and commits the
// in-memory diffCache hashes ONLY AFTER CacheStates succeeds — preventing a
// transient DB failure from silently dropping cache writes on future rounds.
func (p *Pusher) applyRows(ctx context.Context, pool *connection.Pool, want map[int]int, rows map[int]*newapi.Channel) error {
	changed, nextHashes := p.planDiffCache(pool.ID, rows)
	var err error
	if len(changed) > 0 {
		if cerr := channels.CacheStates(ctx, p.DB, pool.ID, changed); cerr != nil {
			err = errors.Join(err, cerr)
		} else {
			p.commitDiffCache(pool.ID, nextHashes)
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
	p.snapshots(ctx, ms, pool.ID, rows)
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
			log.Printf("push worker: pool %d %q: log stat of channel %d: %s", pool.ID, pool.Name, id, logged(err))
			return
		}
		if stat.Quota > c.UsedQuota {
			c.UsedQuota = stat.Quota
		}
	}
}

func (p *Pusher) planDiffCache(poolID int64, rows map[int]*newapi.Channel) (map[int]*newapi.Channel, map[int]uint64) {
	p.mu.Lock()
	prev := p.lastCache[poolID]
	out := map[int]*newapi.Channel{}
	updates := map[int]uint64{}
	for id, c := range rows {
		if c == nil {
			if v, ok := prev[id]; ok && v == 0 {
				continue
			}
			out[id] = nil
			updates[id] = 0
			continue
		}
		b, err := json.Marshal(c)
		if err != nil {
			out[id] = c
			continue
		}
		h := fnv64(b)
		if prev[id] != h {
			out[id] = c
			updates[id] = h
		}
	}
	p.mu.Unlock()
	return out, updates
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

// diffCache keeps compatibility for unit tests calling it directly.
func (p *Pusher) diffCache(poolID int64, rows map[int]*newapi.Channel) map[int]*newapi.Channel {
	out, updates := p.planDiffCache(poolID, rows)
	p.commitDiffCache(poolID, updates)
	return out
}

func fnv64(b []byte) uint64 {
	h := fnv.New64a()
	_, _ = h.Write(b)
	return h.Sum64()
}

func (p *Pusher) readStates(ctx context.Context, pool *connection.Pool, ids []int, rows map[int]*newapi.Channel) (left int, err error) {
	for i, id := range ids {
		rctx, slot, ok := p.takeReadWait(ctx, pool.ID, smoothWaitCap)
		if !ok {
			return len(ids) - i, nil
		}
		c, err := pool.API.Channel(rctx, id)
		if errors.Is(err, newapi.ErrNoChannel) {
			rows[id] = nil
			continue
		}
		if err == nil {
			rows[id] = &c
			continue
		}
		p.noteUpstreamErr(pool.ID, slot, err)
		return len(ids) - i, fmt.Errorf("channel %d: %w", id, err)
	}
	return 0, nil
}

func (p *Pusher) snapshots(ctx context.Context, ms []channels.Mapping, poolID int64, fresh map[int]*newapi.Channel) {
	pools := p.Pools()
	if pools == nil {
		return
	}
	found, down := channels.RowsOf(ms, pools)
	for id, c := range fresh {
		if c != nil {
			found[channels.PoolChannel{PoolID: poolID, NewAPIID: id}] = *c
		}
	}
	batch := make([]channels.SnapshotRow, 0, len(ms))
	p.mu.Lock()
	for _, m := range ms {
		t := channels.ResolveOf(m, found, down, pools)
		c, _ := channels.MergedOf(pools, t)
		if last, ok := p.lastSnap[m.ChannelID]; ok && last.Status == c.Status && last.UsedQuota == c.UsedQuota {
			continue
		}
		batch = append(batch, channels.SnapshotRow{ChannelID: m.ChannelID,
			Snapshot: channels.Snapshot{Status: c.Status, UsedQuota: c.UsedQuota}})
	}
	p.mu.Unlock()
	if len(batch) > 0 {
		if err := channels.WriteSnapshots(ctx, p.DB, batch); err != nil {
			log.Printf("push worker: write %d snapshots: %v", len(batch), err)
			return
		}
		p.mu.Lock()
		for _, r := range batch {
			p.lastSnap[r.ChannelID] = r.Snapshot
		}
		p.mu.Unlock()
	}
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
		want, err := ref.API.KeyStatuses(ctx, lead.NewAPIID)
		if rej := (*newapi.Rejected)(nil); errors.As(err, &rej) && rej.Status == 0 {
			log.Printf("push worker: channel %d: keys of pool %d refused, the next placement leads: %v", j.ChannelID, ref.ID, err)
			continue
		}
		if err != nil {
			return callErr(ref, err)
		}
		return p.copyKeys(ctx, pool, j, want)
	}
	return nil
}

func (p *Pusher) copyKeys(ctx context.Context, pool *connection.Pool, j channels.Job, want []newapi.KeyStatus) error {
	have, err := pool.API.KeyStatuses(ctx, j.NewAPIID)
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
		log.Printf("audit %s channel %d: %v", action, channelID, err)
	}
}
