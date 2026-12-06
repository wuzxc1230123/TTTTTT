package requestlog

import (
	"context"
	"testing"

	"go-admin/app/nasub/models"
)

// 欠账（debt）的持久化契约：断流/触顶截断的窗口把未读底段记成 [debtLo,
// debtHi]，与游标同事务落库（commit）；重启后 Plan 先把欠账补读干净再向前
// ——欠账只活在内存里的话，断流和下一次补读之间一次崩溃就把这段永久跳过
// （overlap 只有 120 秒，够不到）。

func TestCommitPersistsDebtAndARestartResumesIt(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	const now = 1_800_000_000

	// 断流的窗口：流从新到旧，截在 now-140 秒上——存档点 = 最旧读秒 − 1，
	// 窗口起点之下的行全欠着。
	s := newSyncer(db, now, 0)
	p, _ := s.Plan(ctx, 7, now)
	for _, at := range []int64{now - 60, now - 100, now - 140} {
		if err := s.Take(ctx, 7, consume(at, at)); err != nil {
			t.Fatalf("take: %v", err)
		}
	}
	if _, err := s.Commit(ctx, 7, p, 0, false, true); err != nil {
		t.Fatalf("commit broken window: %v", err)
	}
	c := cursorOf(t, db, 7)
	if c.CursorAt != now-141 || c.DebtLo != now-150 || c.DebtHi != now-140 {
		t.Fatalf("cursor row = (at %d, debt [%d, %d]), want (at %d, debt [%d, %d])",
			c.CursorAt, c.DebtLo, c.DebtHi, now-141, now-150, now-140)
	}

	// 重启（新 Syncer 同一库）：欠账跟着游标一起回来，Plan 先往下补。
	s2 := newSyncer(db, now+10, 0)
	p2, err := s2.Plan(ctx, 7, now+10)
	if err != nil {
		t.Fatalf("plan after restart: %v", err)
	}
	if !p2.CatchUp || p2.Lo != now-150 || p2.Hi != now-139 {
		t.Fatalf("debt window = %+v, want [%d, %d) catch-up", p2, now-150, now-139)
	}

	// 补读窗读全（站点重放的截断秒由明细键去重）：欠账了结，列清零。
	if err := s2.Take(ctx, 7, consume(501, now-145)); err != nil {
		t.Fatalf("take replay: %v", err)
	}
	if _, err := s2.Commit(ctx, 7, p2, 0, true, false); err != nil {
		t.Fatalf("commit the debt window: %v", err)
	}
	if c = cursorOf(t, db, 7); c.DebtLo != 0 || c.DebtHi != 0 || c.CursorAt != now-139 {
		t.Fatalf("cursor row after settling = (at %d, debt [%d, %d]), want the debt cleared",
			c.CursorAt, c.DebtLo, c.DebtHi)
	}

	// 欠账清了：下一窗回到正常节奏，不再往下补。
	p3, err := s2.Plan(ctx, 7, now+20)
	if err != nil {
		t.Fatalf("plan after settling: %v", err)
	}
	if p3.CatchUp || p3.Lo != now-259 || p3.Hi != now-10 {
		t.Fatalf("next window = %+v, want steady [%d, %d)", p3, now-259, now-10)
	}
}

// 窗口中途 flush 过缓冲（存档点已落、缓冲已空）之后立刻断流或触顶：
// Commit 的 default 分支必须把存档点之下的底段记成欠账并落库——不记的话
// 这段连内存里都不剩，游标向前就把它永久跳过。
func TestCommitRecordsDebtAfterAMidWindowFlushCut(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	const now = 1_800_000_000

	s := newSyncer(db, now, 0)
	p, _ := s.Plan(ctx, 7, now)
	// 恰好填满一整个缓冲（每秒 20 行，跨 100 秒）：第 flushRows 行触发中途
	// flush，存档点落在最旧读秒 − 1，缓冲清空（oldest 归 0）。
	for i := 0; i < flushRows; i++ {
		if err := s.Take(ctx, 7, consume(int64(i+1), now-31-int64(i)/20)); err != nil {
			t.Fatalf("take row %d: %v", i, err)
		}
	}
	if _, err := s.Commit(ctx, 7, p, 0, false, true); err != nil {
		t.Fatalf("commit the cut window: %v", err)
	}
	if n, _ := countRows(t, db); n != int64(flushRows) {
		t.Fatalf("%d rows stored, want the flushed buffer (%d)", n, flushRows)
	}
	c := cursorOf(t, db, 7)
	if c.CursorAt != now-131 || c.DebtLo != now-150 || c.DebtHi != now-130 {
		t.Fatalf("cursor row = (at %d, debt [%d, %d]), want (at %d, debt [%d, %d])",
			c.CursorAt, c.DebtLo, c.DebtHi, now-131, now-150, now-130)
	}

	// 重启：欠账段从存档点下沿原样回来。
	s2 := newSyncer(db, now+10, 0)
	p2, err := s2.Plan(ctx, 7, now+10)
	if err != nil {
		t.Fatalf("plan after restart: %v", err)
	}
	if !p2.CatchUp || p2.Lo != now-150 || p2.Hi != now-129 {
		t.Fatalf("debt window = %+v, want [%d, %d) catch-up", p2, now-150, now-129)
	}
}

// 一个读都没开始就败掉的窗口什么都不欠：Plan 写下的起点书签在（重启有处
// 可续），但欠账列必须还是 0。
func TestCommitWithoutRowsRecordsNoDebt(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	const now = 1_800_000_000

	s := newSyncer(db, now, 0)
	p, _ := s.Plan(ctx, 7, now)
	if _, err := s.Commit(ctx, 7, p, 0, false, true); err != nil {
		t.Fatalf("commit an empty cut window: %v", err)
	}
	var n int64
	if err := db.Model(&models.RequestLogCursor{}).Count(&n).Error; err != nil {
		t.Fatalf("count cursors: %v", err)
	}
	if n != 1 {
		t.Fatalf("%d cursor rows, want 1 — Plan stores the pool's starting bookmark", n)
	}
	c := cursorOf(t, db, 7)
	if c.CursorAt != now-settle || c.DebtLo != 0 || c.DebtHi != 0 {
		t.Fatalf("cursor row = (at %d, debt [%d, %d]), want the bookmark at %d with no debt",
			c.CursorAt, c.DebtLo, c.DebtHi, now-settle)
	}
}

// 首窗书签让「崩在第一次 flush 之前」可恢复：起点在 Plan 时就落库，重启后
// 重放窗从书签 − 重叠起，盖住原窗全部在途缓冲——而不是骑着「现在」把停机
// 那一段的首窗行跳过去。
func TestPlanPersistsTheFirstCursorForTheRestart(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	const now = 1_800_000_000

	// 首个 Plan：起点书签落库，在途缓冲一行（崩在 flush 之前）。
	s := newSyncer(db, now, 0)
	if _, err := s.Plan(ctx, 7, now); err != nil {
		t.Fatalf("plan: %v", err)
	}
	if err := s.Take(ctx, 7, consume(1, now-149)); err != nil {
		t.Fatalf("take: %v", err)
	}

	// 停 5 秒后重启：重放窗必须从书签 − 重叠（now-150）起——骑着「现在」的话
	// 下沿是 now-145，now-149 的在途行就没了。
	s2 := newSyncer(db, now+5, 0)
	p2, err := s2.Plan(ctx, 7, now+5)
	if err != nil {
		t.Fatalf("plan after restart: %v", err)
	}
	if p2.CatchUp || p2.Lo != now-150 || p2.Hi != now-25 {
		t.Fatalf("replay window = %+v, want [%d, %d) from the bookmark", p2, now-150, now-25)
	}
	// 重放把在途行带回来，明细键收下一份。
	if err := s2.Take(ctx, 7, consume(1, now-149)); err != nil {
		t.Fatalf("take replay: %v", err)
	}
	if _, err := s2.Commit(ctx, 7, p2, 0, true, false); err != nil {
		t.Fatalf("commit the replay: %v", err)
	}
	if n, dup := countRows(t, db); n != 1 || dup != 0 {
		t.Fatalf("rows = %d dup = %d, want the buffered row recovered exactly once", n, dup)
	}
}
