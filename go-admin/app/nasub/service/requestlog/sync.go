package requestlog

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"log"
	"sync"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/naslog"
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/syncinfra"
)

// The window protocol's numbers, all in seconds.
const (
	// settle keeps the window's upper end off "now": a log is written when
	// its request ends, a little after the timestamp it carries.
	settle = 30
	// overlap is how far back every window starts. Rows committed late — or
	// on a site whose clock runs behind ours — land in it, and the detail key
	// drops the copy already stored.
	overlap = 120
	// maxWindow / minWindow bound one export's time span. The sync runs every
	// ten minutes, so a current pool's window is about that long; a pool that
	// fell behind is read maxWindow a window — an hour — as many windows as a
	// pass's budget allows. A window that fails halves, down to minWindow, so
	// a site too slow for ten minutes of logs still syncs.
	maxWindow = 3600
	minWindow = 15
	// flushRows is how many rows the buffer holds before it is stored with a
	// checkpoint: a long stream never holds more, and never loses what it read.
	flushRows = 2000
	// maxRows ends an export however long its window, on a burst. The rest is
	// read from the checkpoint by the next window of the same pass.
	maxRows = 200000
	// errNoteEvery throttles how often a failing pool's reason reaches its
	// cursor row: the same failure every pass is one write, not one a window.
	errNoteEvery = 60
	// modelNameMax is the model_name column's width; a longer name is cut.
	modelNameMax = 64
	// indexTTL is how long a channel lookup that found the channel is
	// remembered: its owner and batch do not change from window to window.
	indexTTL = 300
	// missTTL is how long a channel the lookup did not find stays "not ours".
	// Far shorter than indexTTL, and shorter than the sync interval
	// (requestlogevery): a channel of this system pushed to the site a moment
	// ago is unknown only until the next window, whose overlap brings back
	// every row dropped meanwhile. Kept for indexTTL it stayed unknown for up
	// to three windows, and the rows before the last overlap — minutes of a
	// new channel's traffic — were dropped for good. It still spares the
	// lookup within a window, which is what a site's foreign channels would
	// otherwise ask once per row.
	missTTL = 30
)

// ErrWindowFull ends an export that reached maxRows. It is not a failure:
// what was read is stored and the cursor checkpointed, and the rest of the
// window is read by the next window of the pass, behind the checkpoint.
var ErrWindowFull = errors.New("request log window reached its row cap")

// Syncer copies one export stream at a time into the request-log tables. The
// worker drives it from its per-site pass — one sync group per site, and
// window after window while a site is behind — with three calls in order per
// window: Plan, the export with Take as its row callback, then Commit (or
// Fail). Each site's group runs on its own goroutine, so a backlogged or
// slow site spends only its own budget; the single-writer lock that guards
// the worker guards the whole set. A Syncer is safe for one concurrent pass
// per pool — the per-site state belongs to that site's group alone, and the
// state table itself is locked.
//
// The cursor lives in the database (nasub_request_log_cursor) and is read
// back on the first pass after a restart, so the rows written while this
// process was down are read, not skipped.
type Syncer struct {
	DB *gorm.DB
	// Keep is the retention: a row older than now-Keep is dropped on its way
	// in, and a pool that falls further behind loses the gap. Zero = default.
	Keep time.Duration
	// Backfill is how far back a pool's first window starts. Zero = start at
	// now: a pool's history before it was first synced is not read.
	Backfill time.Duration
	// Lookup answers a pool's site channel id → local channel; ChannelLookup
	// when nil.
	Lookup func(ctx context.Context, poolID int64, remoteID int) (ChannelRef, bool, error)
	// Fence 是单写者的 DB 侧 fencing 租约（syncinfra.LeaseGuard）：每次
	// commit 事务内原子续约，失败 = 写者已被顶替，本轮窗口不入库。nil（测
	// 试/旧装配）= 不检查。
	Fence *syncinfra.LeaseGuard
	// Now is the clock.
	Now func() time.Time

	mu    sync.Mutex
	pools map[int64]*poolState
}

// poolState is one pool's sync state. cursor is the part that outlives a
// window, and the cursor row in the database is its durable copy; everything
// else is the window's own bookkeeping.
type poolState struct {
	poolID int64
	cursor int64 // 已落库的时间上界；0 = 未开始（或尚未从库里读回）
	// persisted says the cursor row in the database holds cursor. Until a
	// pool's first commit it does not: the cursor variable sits at where the
	// pool starts, and nothing before its first window is owed.
	persisted bool
	win       int64 // 一次导出的时间上限：失败减半，成功加倍
	floor     int64 // 本轮的保留期下界：早于它的行入库前丢弃
	// index remembers this window's channel lookups, ChannelID 0 = not ours;
	// miss remembers, for missTTL only, the ids the lookup did not find.
	index   map[int]ChannelRef
	indexAt int64
	miss    map[int]int64
	buf     []models.RequestLog
	oldest  int64 // buf 里最旧的 created_at
	read    int   // 本轮收下的行数
	stored  int64 // 本轮入库的新行
	full    bool  // 本轮触顶（maxRows），窗口没有读完
	// discardFrom/To 是本轮丢弃的缺口，Commit 时写进游标行。
	discardFrom, discardTo int64
	// 欠账（debt）：一个没读完的窗口把流截在存档点上，窗口底下的行还欠
	// 着——记成独立的一段 [debtLo, debtHi]。它不挂在游标上：游标是「以上
	// 都已入库」的单调上界，而欠账在游标之下，补读窗自己触顶时游标动不
	// 了，欠账顶要独立下压。Plan 先把欠账补读干净再向前——不补的话，下一
	// 个窗口从游标往前伸，把没读完的底段永久跳过（积压站的流量密度高过
	// 窗口行数上限时，每窗漏一段，累计成大缺口）。
	debtOn         bool
	debtLo, debtHi int64
	errMsg         string
	errAt          int64
}

// noteDebt records what a window that did not read through left unread: the
// rows from the window's start up to and including the second the stream was
// cut in. The cut lands mid-second (the stream runs newest first and many
// rows share a timestamp), so the cut second itself is owed whole — the rows
// of it already read come back and are dropped by the detail key. A replay
// window that breaks again presses the debt's top down; a fresh window opens
// the debt.
func (st *poolState) noteDebt(p Plan, at int64) {
	top := at + 1
	if st.debtOn {
		if top < st.debtHi {
			st.debtHi = top
		}
		return
	}
	if p.Lo < top {
		st.debtOn = true
		st.debtLo, st.debtHi = p.Lo, top
	}
}

// settleDebt folds a window that read whole (or was treated as whole) into
// the debt: its span covered the debt's bottom, so what is left of the debt
// ends above the window's start.
func (st *poolState) settleDebt(p Plan) {
	if !st.debtOn {
		return
	}
	st.debtHi = min(st.debtHi, p.Lo-1)
	if st.debtHi < st.debtLo {
		st.debtOn = false
	}
}

func (s *Syncer) state(poolID int64) *poolState {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pools == nil {
		s.pools = map[int64]*poolState{}
	}
	st, ok := s.pools[poolID]
	if !ok {
		st = &poolState{poolID: poolID, win: maxWindow}
		s.pools[poolID] = st
	}
	return st
}

func (s *Syncer) keep() time.Duration {
	if s.Keep <= 0 {
		return DefaultKeepDays * 24 * time.Hour
	}
	return s.Keep
}

func (s *Syncer) backfill() time.Duration {
	if s.Backfill <= 0 {
		return 0
	}
	return s.Backfill
}

func (s *Syncer) now() int64 {
	if s.Now != nil {
		return s.Now().Unix()
	}
	return time.Now().Unix()
}

// Cursor answers how far poolID's logs are stored in this process, 0 when it
// never synced here.
func (s *Syncer) Cursor(poolID int64) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st, ok := s.pools[poolID]; ok {
		return st.cursor
	}
	return 0
}

// Plan is one read window for a pool, [Lo, Hi). CatchUp says the pool is
// more than one window behind: this reads the oldest window only, and the
// caller repeats until Plan stops saying so — or the pass's budget is spent.
type Plan struct {
	Lo, Hi  int64
	CatchUp bool
}

// Plan answers what to read for poolID and resets the window's bookkeeping.
// now is our clock; the window's upper end keeps the settle off it, and its
// lower end never reaches before the retention. A pool synced for the first
// time anywhere starts Backfill back; one that fell more than the retention
// behind loses the gap — recorded on the cursor row, not read.
func (s *Syncer) Plan(ctx context.Context, poolID int64, now int64) (Plan, error) {
	st := s.state(poolID)
	keep := int64(s.keep().Seconds())
	hi := now - settle
	firstUse := false
	if st.cursor == 0 {
		// The saved cursor wins over the backfill: a pool that synced before
		// continues where it stopped, however long this process was down.
		// Only a pool with no cursor anywhere starts Backfill back. The saved
		// debt rides along: a window cut by the previous process owes its
		// unread bottom here — the overlap alone would not reach it.
		st.cursor, st.persisted = hi-int64(s.backfill().Seconds()), false
		if saved, dlo, dhi, err := s.saved(ctx, poolID); err != nil {
			return Plan{}, err
		} else if saved > 0 {
			st.cursor, st.persisted = saved, true
			if dhi > 0 && dlo > 0 && dlo <= dhi {
				st.debtOn, st.debtLo, st.debtHi = true, dlo, dhi
			}
		} else {
			firstUse = true
		}
	}
	if hi-st.cursor > keep {
		st.discardFrom, st.discardTo = st.cursor, hi-keep
		st.cursor = hi - keep
	}
	if firstUse {
		// 新池的起点先落库（书签）：不然崩在第一次 flush 之前，重启的起点重新
		// 骑上「现在」，重放窗的下沿高过原窗——停机多久，首窗的在途缓冲就丢
		// 多久。书签夹过保留期之后再写（上面可能的丢弃已把它拉到位）。它只是
		// 起点，不是「读透过」的凭据：st.persisted 仍是 false——「按读全处理」
		// 的逃逸和 flush 的同值跳过都留给真的对这个游标读过一轮的窗。
		if _, err := commit(ctx, s.DB, s.Fence, poolID, nil, st.cursor, 0, 0); err != nil {
			return Plan{}, fmt.Errorf("store the first request log cursor of pool %d: %w", poolID, err)
		}
	}
	floor := hi - keep
	if st.debtOn {
		if st.debtLo < floor {
			st.debtLo = floor // 欠账掉进保留期外的部分：过期，不必补
		}
		if st.debtLo > st.debtHi {
			st.debtOn = false
		}
	}
	// 上一窗欠着账：先往下补。欠的是 [debtLo, debtHi] 这段（顶在存档点上，
	// 底是欠账窗的起点）；从顶往下读，最远退到欠账底，一段补不完就多窗，
	// 补读窗自己触顶时欠账顶照常下压——收敛，不死循环。
	if st.debtOn {
		rhi := st.debtHi + 1
		rlo := max(st.debtLo, rhi-st.win)
		st.floor, st.read, st.stored, st.full = floor, 0, 0, false
		return Plan{Lo: rlo, Hi: rhi, CatchUp: true}, nil
	}
	lo := st.cursor - overlap
	if lo < floor {
		lo = floor
	}
	st.floor, st.read, st.stored, st.full = floor, 0, 0, false
	if hi-lo <= st.win {
		return Plan{Lo: lo, Hi: hi}, nil
	}
	return Plan{Lo: lo, Hi: lo + st.win, CatchUp: true}, nil
}

// saved answers the cursor the database holds for a pool — and the debt that
// hangs from it, (0, 0) when there is none — 0 when the pool has no row that
// moved yet.
func (s *Syncer) saved(ctx context.Context, poolID int64) (cursorAt, debtLo, debtHi int64, err error) {
	// Find, not First: a pool with no row yet is the normal first window, not
	// an error for the log.
	var rows []models.RequestLogCursor
	if err := s.DB.WithContext(ctx).Where("pool_id = ?", poolID).Limit(1).Find(&rows).Error; err != nil {
		return 0, 0, 0, fmt.Errorf("read the request log cursor of pool %d: %w", poolID, err)
	}
	if len(rows) == 0 {
		return 0, 0, 0, nil
	}
	return rows[0].CursorAt, rows[0].DebtLo, rows[0].DebtHi, nil
}

// Take is the export's row callback. It keeps the rows that have an owner —
// consume logs (a successful request's usage) of this system's channels,
// inside the retention — and buffers them; a full buffer is stored with a
// checkpoint. Everything else is dropped here and never reaches the table:
// error and refund logs are not a request's usage, a channel of somebody
// else's on the site has no 归属人. Any error ends the stream.
func (s *Syncer) Take(ctx context.Context, poolID int64, r newapi.LogRow) error {
	if r.Type != models.RequestLogConsume {
		return nil // 只保存有归属的消费日志
	}
	s.mu.Lock()
	st, ok := s.pools[poolID]
	s.mu.Unlock()
	if !ok || r.CreatedAt < st.floor {
		return nil // 超出保留期：丢弃（没有本轮状态的调用同样不算）
	}
	ref, err := s.refOf(ctx, st, r.ChannelID)
	if err != nil {
		return err
	}
	if ref.ChannelID == 0 {
		return nil // 站点上不属于本系统的渠道：丢弃
	}
	row := models.RequestLog{
		PoolId: poolID, CreatedAt: r.CreatedAt, LogId: r.ID,
		OwnerUserId: ref.OwnerUserID, SupplyId: ref.SupplyID, ChannelId: ref.ChannelID,
		Type: r.Type, ModelName: r.ModelName,
		PromptTokens: r.PromptTokens, CompletionTokens: r.CompletionTokens,
		Quota: r.Quota, UseTime: r.UseTime,
	}
	if len(row.ModelName) > modelNameMax {
		row.ModelName = row.ModelName[:modelNameMax]
	}
	if row.LogId == 0 {
		row.LogId = syntheticID(r)
	}
	st.buf = append(st.buf, row)
	st.read++
	if st.oldest == 0 || r.CreatedAt < st.oldest {
		st.oldest = r.CreatedAt
	}
	if st.read >= maxRows {
		st.full = true
		return ErrWindowFull
	}
	if len(st.buf) >= flushRows {
		// 存档点只能记「已读到的最旧时间」：流是从新到旧的，按最新时间
		// 推进会让崩溃后的中间一段永久丢失。
		if _, err := s.flush(ctx, st, st.oldest-1); err != nil {
			return err
		}
	}
	return nil
}

// refOf answers what a site channel id maps to: a found channel for
// indexTTL, a channel the lookup did not find for missTTL (see both).
func (s *Syncer) refOf(ctx context.Context, st *poolState, remoteID int) (ChannelRef, error) {
	now := s.now()
	if st.index == nil || st.indexAt+indexTTL <= now {
		st.index, st.indexAt, st.miss = map[int]ChannelRef{}, now, nil
	}
	if ref, ok := st.index[remoteID]; ok {
		return ref, nil
	}
	if at, ok := st.miss[remoteID]; ok && at+missTTL > now {
		return ChannelRef{}, nil // 刚查过：不是本系统的渠道
	}
	lookup := s.Lookup
	if lookup == nil {
		lookup = func(ctx context.Context, poolID int64, remoteID int) (ChannelRef, bool, error) {
			return ChannelLookup(ctx, s.DB, poolID, remoteID)
		}
	}
	found, ok, err := lookup(ctx, st.poolID, remoteID)
	if err != nil {
		return ChannelRef{}, fmt.Errorf("request log channel lookup of pool %d channel %d: %w", st.poolID, remoteID, err)
	}
	if ok {
		st.index[remoteID] = found
		return found, nil
	}
	if st.miss == nil {
		st.miss = map[int]int64{}
	}
	st.miss[remoteID] = now // 没找到也记一小会儿：别人的渠道一行一查会把库打爆
	return ChannelRef{}, nil
}

// Commit finishes a window and answers how many rows it stored. complete
// says the export was read whole (the final envelope's count matched the
// lines): the cursor moves to the window's end — or to what the site's own
// clock (served) had reached, whichever is lower, so a site whose clock runs
// behind ours never has rows written into a window that was already read. An
// empty window that was read whole moves the cursor too: a pool with no
// traffic must not replay its backfill after every restart. A window that
// broke off — or hit the row cap — is checkpointed at its oldest read second
// instead: the stream runs newest first, so everything newer is in, and what
// the checkpoint left behind is owed: the unread span is remembered as the
// debt ([debtLo, debtHi]) and Plan reads downward through it before moving
// on — the overlap alone would not reach it, and the cursor moving on would
// skip it for good. The debt lands in the database with the checkpoint (the
// flush's transaction), so a crash between the cut and its makeup window
// resumes it instead of skipping it. A window that read nothing above the
// cursor and walked past them counts as read whole (a pool could never get
// past a row the site always breaks on).
func (s *Syncer) Commit(ctx context.Context, poolID int64, p Plan, served int64, complete, broke bool) (int64, error) {
	st := s.state(poolID)
	at := p.Hi
	switch {
	case complete:
		st.settleDebt(p)
		if served > 0 && served-settle < at {
			at = served - settle
		}
	case st.oldest > 0:
		at = min(p.Hi, st.oldest-1)
		if st.full {
			// 行数触顶截断：流不是走到了底，是停在上限上——窗口底下的行还欠
			// 着。「按读全处理」的逃逸在这里不成立，否则游标越过未读段，底下
			// 的行永久丢失。
			st.noteDebt(p, at)
		} else if st.persisted && at <= st.cursor {
			// 读到的行没有一行越过旧游标，流却已经走到它们下面（流是从新到旧
			// 的）：窗口里游标之后的行已经全部读到。再读一遍还是停在这里——
			// 报的行数对不上的站点、断在同一行的流都如此——按读全处理，不然
			// 游标永远停在这一点。
			at = p.Hi
			st.settleDebt(p)
			if served > 0 && served-settle < at {
				at = served - settle
			}
		} else if broke {
			// 真断流（传输中断）：截在存档点上，窗口底下的行还欠着，记下欠
			// 账段，Plan 先往下补读再向前。报数不对但走完的流不算断：站点发
			// 了结尾信封，只是数错——底下没有欠的，不记账。
			st.noteDebt(p, at)
		}
	default:
		// 中断且缓冲一行没剩（全在窗口中途 flush 过了）：游标不动，但本窗读过
		// 行——存档点（st.cursor）之下的底段还欠着，记下欠账并落库。不然断流
		// 或触顶恰逢 flush 边界时，这段连内存里都不剩。一行没读过（读都没开始
		// 就败了）才真正什么都不欠。
		if st.read > 0 {
			st.noteDebt(p, st.cursor)
			if err := s.flushDebt(ctx, st); err != nil {
				return 0, err
			}
		}
		return 0, nil
	}
	// 游标不回退。对从未提交过的站点，「退」的底线是本轮窗口的起点：
	// 窗口之前的东西本来就不欠——否则首次同步遇到中断，断点会被夹回
	// 窗口上界，中间那一段永久丢失。
	if st.persisted {
		at = max(at, st.cursor)
	} else {
		at = max(at, p.Lo)
	}
	if _, err := s.flush(ctx, st, at); err != nil {
		return 0, err
	}
	// 一次成功的提交同时说明站点有导出：之前记下的「不支持」就此撤掉。
	cols := map[string]any{"last_run_at": s.now(), "last_rows": st.stored, "last_error": "", "unsupported": false}
	if st.discardTo > st.discardFrom {
		cols["discarded_from"], cols["discarded_to"] = st.discardFrom, st.discardTo
		st.discardFrom, st.discardTo = 0, 0
	}
	if err := note(ctx, s.DB, poolID, cols, s.Fence); err != nil {
		return 0, fmt.Errorf("note the request log cursor of pool %d: %w", poolID, err)
	}
	stored := st.stored
	st.errMsg = ""
	st.win = min(maxWindow, st.win*2)
	return stored, nil
}

// Fail notes a window that did not go through: the cursor stays where it was,
// and the window halves — one that timed out or broke off is read smaller on
// the next window. The reason reaches the cursor row at most once a minute.
func (s *Syncer) Fail(ctx context.Context, poolID int64, err error) {
	st := s.state(poolID)
	st.win = max(minWindow, st.win/2)
	s.Note(ctx, poolID, err)
}

// Note puts a reason on the pool's cursor row and leaves the window alone:
// for a stream that got through but is not whole on the site's own count.
// Like Fail, the same reason as last time is written at most once a minute.
func (s *Syncer) Note(ctx context.Context, poolID int64, err error) {
	st := s.state(poolID)
	now := s.now()
	msg := err.Error()
	if len(msg) > 500 {
		msg = msg[:500]
	}
	quiet := msg == st.errMsg && now-st.errAt < errNoteEvery
	st.errMsg, st.errAt = msg, now
	if quiet {
		return
	}
	if nerr := note(ctx, s.DB, poolID, map[string]any{"last_error": msg, "last_run_at": now}, s.Fence); nerr != nil {
		log.Printf("request log sync: note the failure %s: %v", naslog.KV("pool", poolID), nerr)
	}
}

// flush stores the buffer and moves the cursor to cursorAt, in one
// transaction. The pool's current debt rides along (cleared or not): it
// derives from the rows this transaction stores, so it must not outlive them
// in memory only. A stored cursor that would not move stores nothing; a pool
// that never committed always writes, so a pool with no traffic does not
// replay its backfill after every restart.
func (s *Syncer) flush(ctx context.Context, st *poolState, cursorAt int64) (int64, error) {
	if len(st.buf) == 0 && st.persisted && cursorAt <= st.cursor {
		return 0, nil
	}
	dlo, dhi := st.debtSpan()
	n, err := commit(ctx, s.DB, s.Fence, st.poolID, st.buf, cursorAt, dlo, dhi)
	if err != nil {
		return 0, fmt.Errorf("store the request logs of pool %d: %w", st.poolID, err)
	}
	if st.persisted {
		st.cursor = max(st.cursor, cursorAt)
	} else {
		st.cursor = cursorAt // the row now says so
	}
	st.persisted = true
	st.stored += n
	st.buf = st.buf[:0]
	st.oldest = 0
	return n, nil
}

// flushDebt persists the pool's current debt with the cursor it hangs from,
// for a window cut after its mid-window flush: the cursor itself does not
// move there, so the plain flush's skip-guard would hold the debt back —
// and the debt is the one thing a crash must not lose.
func (s *Syncer) flushDebt(ctx context.Context, st *poolState) error {
	dlo, dhi := st.debtSpan()
	if _, err := commit(ctx, s.DB, s.Fence, st.poolID, nil, st.cursor, dlo, dhi); err != nil {
		return fmt.Errorf("store the request log debt of pool %d: %w", st.poolID, err)
	}
	return nil
}

// debtSpan answers the pool's outstanding debt as it lands in the cursor row:
// (0, 0) when there is none.
func (st *poolState) debtSpan() (int64, int64) {
	if !st.debtOn {
		return 0, 0
	}
	return st.debtLo, st.debtHi
}

// syntheticID stands in for the log id on a site that has none (ClickHouse
// keeps no ids): the negative hash of what the row says, so two rows that
// differ anywhere are two rows. Always negative, so it can never pass for a
// real id.
func syntheticID(r newapi.LogRow) int64 {
	h := fnv.New64a()
	_, _ = fmt.Fprintf(h, "%d|%d|%d|%s|%d|%d|%d|%d|%d|%d|%s", r.CreatedAt, r.Type, r.ChannelID, r.ModelName,
		r.Quota, r.PromptTokens, r.CompletionTokens, r.UseTime, r.UserID, r.TokenID, r.RequestID)
	return -(int64(h.Sum64() & 0x7fffffffffffffff)) - 1
}
