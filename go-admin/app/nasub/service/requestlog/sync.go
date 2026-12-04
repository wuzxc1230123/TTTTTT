package requestlog

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"log"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/newapi"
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
	// indexTTL is how long a channel lookup is remembered. A channel of this
	// system that was pushed a moment ago is unknown for at most this long —
	// and the next window's overlap brings back what was dropped meanwhile.
	indexTTL = 300
)

// ErrWindowFull ends an export that reached maxRows. It is not a failure:
// what was read is stored and the cursor checkpointed, and the rest of the
// window is read by the next window of the pass, behind the checkpoint.
var ErrWindowFull = errors.New("request log window reached its row cap")

// Syncer copies one export stream at a time into the request-log tables. The
// worker drives it from its ten-minute pass — one pool at a time, and window
// after window while a pool is behind — with three calls in order per window:
// Plan, the export with Take as its row callback, then Commit (or Fail). It
// runs on that pass's goroutine and starts none, so the single-writer lock
// that guards the worker guards this too; a Syncer is not safe for
// concurrent passes.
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
	// Now is the clock.
	Now func() time.Time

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
	// index remembers this window's channel lookups, ChannelID 0 = not ours.
	index   map[int]ChannelRef
	indexAt int64
	buf     []models.RequestLog
	oldest  int64 // buf 里最旧的 created_at
	read    int   // 本轮收下的行数
	stored  int64 // 本轮入库的新行
	full    bool  // 本轮触顶（maxRows），窗口没有读完
	// discardFrom/To 是本轮丢弃的缺口，Commit 时写进游标行。
	discardFrom, discardTo int64
	errMsg                 string
	errAt                  int64
}

func (s *Syncer) state(poolID int64) *poolState {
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

// Retention is the resolved Keep (the default when none was set): what the
// worker hands the rollup so the rollup and the sync share one boundary.
func (s *Syncer) Retention() time.Duration { return s.keep() }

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
	if st.cursor == 0 {
		// The saved cursor wins over the backfill: a pool that synced before
		// continues where it stopped, however long this process was down.
		// Only a pool with no cursor anywhere starts Backfill back.
		st.cursor, st.persisted = hi-int64(s.backfill().Seconds()), false
		if saved, err := s.saved(ctx, poolID); err != nil {
			return Plan{}, err
		} else if saved > 0 {
			st.cursor, st.persisted = saved, true
		}
	}
	if hi-st.cursor > keep {
		st.discardFrom, st.discardTo = st.cursor, hi-keep
		st.cursor = hi - keep
	}
	lo := st.cursor - overlap
	floor := hi - keep
	if lo < floor {
		lo = floor
	}
	st.floor, st.read, st.stored, st.full = floor, 0, 0, false
	if hi-lo <= st.win {
		return Plan{Lo: lo, Hi: hi}, nil
	}
	return Plan{Lo: lo, Hi: lo + st.win, CatchUp: true}, nil
}

// saved answers the cursor the database holds for a pool, 0 when the pool has
// none that moved yet.
func (s *Syncer) saved(ctx context.Context, poolID int64) (int64, error) {
	// Find, not First: a pool with no row yet is the normal first window, not
	// an error for the log.
	var rows []models.RequestLogCursor
	if err := s.DB.WithContext(ctx).Where("pool_id = ?", poolID).Limit(1).Find(&rows).Error; err != nil {
		return 0, fmt.Errorf("read the request log cursor of pool %d: %w", poolID, err)
	}
	if len(rows) == 0 {
		return 0, nil
	}
	return rows[0].CursorAt, nil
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
	st, ok := s.pools[poolID]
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

// refOf answers what a site channel id maps to, remembered for indexTTL.
func (s *Syncer) refOf(ctx context.Context, st *poolState, remoteID int) (ChannelRef, error) {
	if st.index == nil || st.indexAt+indexTTL <= s.now() {
		st.index, st.indexAt = map[int]ChannelRef{}, s.now()
	}
	ref, ok := st.index[remoteID]
	if !ok {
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
			ref = found
		}
		st.index[remoteID] = ref // 没找到也记住：别人的渠道一行一查会把站点打爆
	}
	return ref, nil
}

// Commit finishes a window and answers how many rows it stored. complete
// says the export was read whole (the final envelope's count matched the
// lines): the cursor moves to the window's end — or to what the site's own
// clock (served) had reached, whichever is lower, so a site whose clock runs
// behind ours never has rows written into a window that was already read. An
// empty window that was read whole moves the cursor too: a pool with no
// traffic must not replay its backfill after every restart. A window that
// broke off is checkpointed at its oldest read second instead: the stream
// runs newest first, so everything newer is in, and the rest returns with
// the next window's overlap — unless it read nothing above the cursor: the
// stream then walked past all there is, so the window counts as read whole
// (a pool could never get past a row the site always breaks on).
func (s *Syncer) Commit(ctx context.Context, poolID int64, p Plan, served int64, complete bool) (int64, error) {
	st := s.state(poolID)
	at := p.Hi
	switch {
	case complete:
		if served > 0 && served-settle < at {
			at = served - settle
		}
	case st.oldest > 0:
		at = min(p.Hi, st.oldest-1)
		if st.persisted && at <= st.cursor {
			// 读到的行没有一行越过旧游标，流却已经走到它们下面（流是从新到旧
			// 的）：窗口里游标之后的行已经全部读到。再读一遍还是停在这里——
			// 报的行数对不上的站点、断在同一行的流都如此——按读全处理，不然
			// 游标永远停在这一点。
			at = p.Hi
			if served > 0 && served-settle < at {
				at = served - settle
			}
		}
	default:
		return 0, nil // 中断且一行没读到：游标不动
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
	if err := note(ctx, s.DB, poolID, cols); err != nil {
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
	if nerr := note(ctx, s.DB, poolID, map[string]any{"last_error": msg, "last_run_at": now}); nerr != nil {
		log.Printf("request log sync: note the failure of pool %d: %v", poolID, nerr)
	}
}

// flush stores the buffer and moves the cursor to cursorAt, in one
// transaction. A stored cursor that would not move stores nothing; a pool
// that never committed always writes, so a pool with no traffic does not
// replay its backfill after every restart.
func (s *Syncer) flush(ctx context.Context, st *poolState, cursorAt int64) (int64, error) {
	if len(st.buf) == 0 && st.persisted && cursorAt <= st.cursor {
		return 0, nil
	}
	n, err := commit(ctx, s.DB, st.poolID, st.buf, cursorAt)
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

// syntheticID stands in for the log id on a site that has none (ClickHouse
// keeps no ids): the negative hash of what the row says, so two rows that
// differ anywhere are two rows. Always negative, so it can never pass for a
// real id.
func syntheticID(r newapi.LogRow) int64 {
	h := fnv.New64a()
	fmt.Fprintf(h, "%d|%d|%d|%s|%d|%d|%d|%d|%d|%d|%s", r.CreatedAt, r.Type, r.ChannelID, r.ModelName,
		r.Quota, r.PromptTokens, r.CompletionTokens, r.UseTime, r.UserID, r.TokenID, r.RequestID)
	return -(int64(h.Sum64() & 0x7fffffffffffffff)) - 1
}
