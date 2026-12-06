package requestlog

import (
	"context"
	"errors"
	"log"
	"os"
	"testing"
	"time"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/newapi"
)

// 吞吐与百万级追赶，全部打在内存 sqlite 上，数字对账——不多、不少、不重：
//
//   - 触顶窗口：20 万行（maxRows 的上限）挤在一个窗口里，触顶、存档点、
//     重叠重读去重一路走到追平；
//   - 百万行追赶（NASUB_SYNC_BULK=1 时才跑全量一百万行，平时 CI 只跑上面
//     那条）：存量 100 万行消费日志积压 3 小时，按生产同款的驱动循环
//     （每轮至多 12 个窗口、窗口内触顶即续）在十分钟节奏内追平，游标落到
//     当前，墙钟时间与吞吐率打进测试日志；
//   - 并发分组：同一个 Syncer 被两个站点分组同时驱动（每站点分组的形状），
//     各站状态互不串、行各归各。
//
// 共用 bulkStream（假站点的导出流：按 [start,end) 现算现发，从新到旧，行
// 均匀铺在整个积压区间上，不驻留内存）与窗口协议驱动（worker
// syncRequestLogs 的同款：Plan → 流式 Take → Commit/Fail，触顶续读，读全
// 才追下一窗）。

// passWindows mirrors the worker's passWindows: the most exports
// one site's pass makes.
const passWindows = 12

// bulkStream is a site whose export answers rows generated on the fly: n
// rows spread evenly over [b0, b1), delivered newest first for the asked
// window. No rows are held in memory.
type bulkStream struct {
	b0, b1    int64 // 积压区间（unix 秒）
	n         int64 // 积压总行数
	asks      int   // 被问过几个窗口
	delivered int64 // 一共交出去多少行（对账用）
}

func (b *bulkStream) window(start, end int64, fn func(newapi.LogRow) error) (newapi.ExportStat, error) {
	b.asks++
	stat := newapi.ExportStat{Reported: -1}
	if b.n <= 0 || b.b1 <= b.b0 {
		stat.Reported = 0
		return stat, nil
	}
	span := b.b1 - b.b0
	// 行 k（0 起，从最老到最新）在 b0 + k*span/n 处；窗口 [start,end) 覆盖
	// 行号 [first, last]，从新到旧发，范围靠 at 本身复核。同一秒可以有多
	// 行，靠 id 区分。
	first := (start - b.b0) * b.n / span
	if first < 0 {
		first = 0
	}
	last := (end - b.b0) * b.n / span
	if last > b.n-1 {
		last = b.n - 1 // 行号只到 n-1
	}
	for k := last; k >= first; k-- {
		at := b.b0 + k*span/b.n
		if at < start || at >= end {
			continue
		}
		r := newapi.LogRow{ID: k + 1, CreatedAt: at, Type: newapi.LogTypeConsume, ChannelID: 5,
			ModelName: "gpt-x", Quota: 500, PromptTokens: 10, CompletionTokens: 5, UseTime: 2}
		if err := fn(r); err != nil {
			return stat, err
		}
		stat.Lines++
		b.delivered++
	}
	stat.Reported = stat.Lines
	return stat, nil
}

// drivePass runs one pass the way the worker's syncRequestLogs does: window
// after window while the site is behind, at most passWindows of
// them, settling each exactly as logWindowDone does.
func drivePass(t *testing.T, s *Syncer, stream *bulkStream, poolID, now int64) {
	t.Helper()
	ctx := context.Background()
	for range passWindows {
		plan, err := s.Plan(ctx, poolID, now)
		if err != nil {
			t.Fatalf("plan: %v", err)
		}
		if plan.Hi <= plan.Lo {
			return
		}
		stat, err := stream.window(plan.Lo, plan.Hi, func(r newapi.LogRow) error {
			return s.Take(ctx, poolID, r)
		})
		broke := err != nil && !errors.Is(err, ErrWindowFull)
		if _, cerr := s.Commit(ctx, poolID, plan, stat.Served, err == nil && stat.Complete(), err != nil && !errors.Is(err, ErrWindowFull)); cerr != nil {
			t.Fatalf("commit: %v", cerr)
		}
		if broke {
			s.Fail(ctx, poolID, err)
			return
		}
		if errors.Is(err, ErrWindowFull) {
			continue // 触顶：同一轮的下一个窗口从存档点接着读
		}
		if !stat.Complete() {
			return
		}
		if !plan.CatchUp {
			return // 追上了
		}
	}
}

// driveUntilCurrent runs passes until the cursor reaches now-settle, bounded.
func driveUntilCurrent(t *testing.T, s *Syncer, stream *bulkStream, poolID, now int64, maxPasses int) {
	t.Helper()
	for range maxPasses {
		drivePass(t, s, stream, poolID, now)
		if s.Cursor(poolID) >= now-settle {
			return
		}
	}
	t.Fatalf("still behind after %d passes: cursor = %d, want >= %d", maxPasses, s.Cursor(poolID), now-settle)
}

func TestCatchUp200kRowsThroughACappedWindow(t *testing.T) {
	if raceEnabled {
		t.Skip("吞吐断言在 -race 插桩下必然超时（sqlite 慢 10–20 倍）；跳过时序测试，正确性断言由常规套件覆盖")
	}
	db := testDB(t)
	const now = 1_800_000_000
	// 20 万行全部挤在积压的第一个小时里：窗口触发 maxRows 上限，走存档点
	// 与重叠重读；后面三小时是空的，窗口照常推进。
	stream := &bulkStream{b0: now - 4*3600, b1: now - 3*3600, n: 200_000}
	if err := db.Create(&models.RequestLogCursor{PoolId: 7, CursorAt: now - 4*3600}).Error; err != nil {
		t.Fatalf("seed cursor: %v", err)
	}
	s := newSyncer(db, now, 0)

	started := time.Now()
	driveUntilCurrent(t, s, stream, 7, now, 10)
	elapsed := time.Since(started)

	n, dup := countRows(t, db)
	if n != 200_000 {
		t.Fatalf("stored %d rows, want exactly 200000", n)
	}
	if dup != 0 {
		t.Fatalf("found %d duplicate keys", dup)
	}
	if c := cursorOf(t, db, 7); c.CursorAt != now-settle {
		t.Fatalf("cursor = %d, want %d", c.CursorAt, now-settle)
	}
	log.Printf("catch-up 200k capped rows: %v total, %.0f rows/s, %d windows asked", elapsed, float64(n)/elapsed.Seconds(), stream.asks)
	if elapsed > 2*time.Minute {
		t.Fatalf("200k catch-up took %v, way past any ten-minute rhythm", elapsed)
	}
}

func TestMillionRowCatchUpInsideTheTenMinuteRhythm(t *testing.T) {
	if os.Getenv("NASUB_SYNC_BULK") == "" {
		t.Skip("全量一百万行追赶只随 NASUB_SYNC_BULK=1 跑（平时 CI 用 200k 那条测吞吐）")
	}
	db := testDB(t)
	const now = 1_800_000_000
	const total = 1_000_000
	// 100 万行积压 3 小时（≈93 行/秒的持续写入量）：窗口是行数触顶约束
	// （20 万/窗），追赶至少要 5 个窗口，正好压满一轮的预算。
	stream := &bulkStream{b0: now - 3*3600, b1: now - settle - 1, n: total}
	if err := db.Create(&models.RequestLogCursor{PoolId: 7, CursorAt: now - 3*3600}).Error; err != nil {
		t.Fatalf("seed cursor: %v", err)
	}
	s := newSyncer(db, now, 0)

	started := time.Now()
	driveUntilCurrent(t, s, stream, 7, now, 10)
	elapsed := time.Since(started)

	n, dup := countRows(t, db)
	t.Logf("delivered by the stream = %d, stored = %d, windows = %d", stream.delivered, n, stream.asks)
	if n != total {
		var miss []struct {
			LogId     int64
			CreatedAt int64
		}
		db.Raw(`SELECT l.log_id AS log_id, l.created_at AS created_at FROM (
				WITH RECURSIVE seq(k) AS (SELECT 1 UNION ALL SELECT k+1 FROM seq WHERE k < ?)
				SELECT k AS log_id, ? + (k-1)*?/? AS created_at FROM seq) l
			LEFT JOIN nasub_request_log r ON r.log_id = l.log_id AND r.created_at = l.created_at
			WHERE r.log_id IS NULL LIMIT 20`, total, stream.b0, stream.b1-stream.b0, total).Scan(&miss)
		t.Logf("missing sample: %+v", miss)
		t.Fatalf("stored %d rows, want exactly %d", n, total)
	}
	if dup != 0 {
		t.Fatalf("found %d duplicate keys", dup)
	}
	if c := cursorOf(t, db, 7); c.CursorAt != now-settle {
		t.Fatalf("cursor = %d, want %d", c.CursorAt, now-settle)
	}
	log.Printf("catch-up %d rows: %v total (%.0f rows/s), %d windows asked — ten-minute budget: %v",
		total, elapsed, float64(total)/elapsed.Seconds(), stream.asks, 10*time.Minute)
	if elapsed > 10*time.Minute {
		t.Fatalf("a million-row catch-up took %v, past the ten-minute rhythm", elapsed)
	}
}

// TestSyncerServesTwoSiteGroupsConcurrently drives the same Syncer from two
// site groups at once — the shape the per-site worker loops run — and
// proves the per-site states stay apart and the rows land once.
func TestSyncerServesTwoSiteGroupsConcurrently(t *testing.T) {
	db := testDB(t)
	const now = 1_800_000_000
	const perSite = 20_000
	streams := map[int64]*bulkStream{
		7: {b0: now - 2*3600, b1: now - settle - 1, n: perSite},
		9: {b0: now - 2*3600, b1: now - settle - 1, n: perSite},
	}
	s := newSyncer(db, now, 0)
	for poolID := range streams {
		// 两站各欠 2 小时的存量：有游标才从积压起点接着读（新站点从「现在」
		// 起记，不回读历史）。
		if err := db.Create(&models.RequestLogCursor{PoolId: poolID, CursorAt: now - 2*3600}).Error; err != nil {
			t.Fatalf("seed cursor of pool %d: %v", poolID, err)
		}
	}
	done := make(chan struct{}, len(streams))
	for poolID, stream := range streams {
		go func(poolID int64, stream *bulkStream) {
			defer func() { done <- struct{}{} }()
			ctx := context.Background()
			for range passWindows {
				plan, err := s.Plan(ctx, poolID, now)
				if err != nil {
					t.Errorf("plan pool %d: %v", poolID, err)
					return
				}
				if plan.Hi <= plan.Lo {
					break
				}
				stat, werr := stream.window(plan.Lo, plan.Hi, func(r newapi.LogRow) error {
					return s.Take(ctx, poolID, r)
				})
				if _, cerr := s.Commit(ctx, poolID, plan, stat.Served, werr == nil && stat.Complete(), werr != nil && !errors.Is(werr, ErrWindowFull)); cerr != nil {
					t.Errorf("commit pool %d: %v", poolID, cerr)
					return
				}
				if errors.Is(werr, ErrWindowFull) {
					continue
				}
				if werr != nil || !stat.Complete() || !plan.CatchUp {
					break
				}
			}
		}(poolID, stream)
	}
	for range len(streams) {
		select {
		case <-done:
		case <-time.After(2 * time.Minute):
			t.Fatal("a site group never finished")
		}
	}
	n, dup := countRows(t, db)
	if n != 2*perSite {
		t.Fatalf("stored %d rows across two sites, want %d", n, 2*perSite)
	}
	if dup != 0 {
		t.Fatalf("found %d duplicate keys", dup)
	}
	for _, poolID := range []int64{7, 9} {
		if s.Cursor(poolID) != now-settle {
			t.Fatalf("pool %d cursor = %d, want %d", poolID, s.Cursor(poolID), now-settle)
		}
	}
}
