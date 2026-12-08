package worker

import (
	"context"
	"testing"
	"time"
)

// 出账节奏：固定在 UTC 00:05（不做时区配置）；一轮失败后按 dailyRetry 重试，
// 重试时刻早于下一次出账时先重试。
func TestNextRoundAt(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	next := time.Date(2026, 12, 6, 0, 5, 0, 0, time.UTC)
	if got := nextRoundAt(now, time.Time{}); !got.Equal(next) {
		t.Fatalf("no retry pending = %s, want the next UTC 00:05 %s", got, next)
	}
	retry := now.Add(dailyRetry)
	if got := nextRoundAt(now, retry); !got.Equal(retry) {
		t.Fatalf("a pending retry = %s, want it %s", got, retry)
	}
	// 重试排在出账之后（或时刻已过）：按出账时刻 / 立即重试。
	if got := nextRoundAt(now, next.Add(time.Hour)); !got.Equal(next) {
		t.Fatalf("a retry after the next round = %s, want the round %s", got, next)
	}
	if got := nextRoundAt(now, now.Add(-time.Minute)); got.After(now) {
		t.Fatalf("an overdue retry = %s, want it at once", got)
	}
	// 00:05 整点之后一分钟：仍是第二天的 00:05。
	justAfter := time.Date(2026, 12, 6, 0, 6, 0, 0, time.UTC)
	if got := nextRoundAt(justAfter, time.Time{}); !got.Equal(time.Date(2026, 12, 7, 0, 5, 0, 0, time.UTC)) {
		t.Fatalf("just after the round = %s, want the next day's 00:05", got)
	}
}

// 窗口硬边界：00:05 的常规轮预算恰好到当天 UTC 00:30；窗内更晚开跑的轮按
// 剩余时间给；过窗后的补跑轮单轮封 10 分钟——当天续跑但始终有界。
func TestRoundBudget(t *testing.T) {
	day := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	if got := roundBudget(day.Add(5 * time.Minute)); got != 25*time.Minute {
		t.Fatalf("the 00:05 round = %v, want exactly 25m to the 00:30 wall", got)
	}
	if got := roundBudget(day.Add(20 * time.Minute)); got != 10*time.Minute {
		t.Fatalf("a 00:20 round = %v, want the 10m left to the 00:30 wall", got)
	}
	if got := roundBudget(day.Add(30 * time.Minute)); got != afterWindowBudget {
		t.Fatalf("a 00:30 sharp round = %v, want the %v cap", got, afterWindowBudget)
	}
	if got := roundBudget(day.Add(40 * time.Minute)); got != afterWindowBudget {
		t.Fatalf("a past-the-wall round = %v, want the %v cap", got, afterWindowBudget)
	}
}

// 清扫每天一遍：冻结失败的重试（两分钟一拍）不再把 48 小时窗口向站点重读
// 一遍——读过的行到那时又到期了，读回的只是同一批数字。当天首轮（含重启后
// 的追赶轮）扫，同一天的重试不扫，第二天照旧。
func TestDaySweepsRunOnceADay(t *testing.T) {
	var s daySweeps
	first := time.Date(2026, 12, 6, 0, 5, 0, 0, time.UTC)
	if !s.due(first) {
		t.Fatal("the day's first round owes its sweep")
	}
	s.done(first)
	for _, at := range []time.Time{first.Add(dailyRetry), first.Add(12 * time.Hour), first.Add(23*time.Hour + 50*time.Minute)} {
		if s.due(at) {
			t.Fatalf("a retry at %s must not sweep again", at)
		}
	}
	next := first.Add(24 * time.Hour)
	if !s.due(next) {
		t.Fatal("the next day's round owes its sweep")
	}
	s.done(next)
	if s.due(next.Add(dailyRetry)) {
		t.Fatal("the next day's retry must not sweep again")
	}
}

// sweep 的时间盒：整轮剩余预算扣掉冻结预留——积压天的常规轮里 sweep 一直
// 读到 00:25（墙 00:30 − 5 分钟），不再卡老的 3 分钟盒；剩余不足预留的短轮
// 退到保底盒；剩余比保底还小的裸上下文整个剩余给 sweep；没有 deadline 的
// 上下文原样放行。
func TestSweepBox(t *testing.T) {
	sweepBoxOf := func(budget time.Duration) time.Duration {
		ctx, cancel := context.WithTimeout(context.Background(), budget)
		defer cancel()
		boxCtx, boxCancel := sweepBox(ctx)
		defer boxCancel()
		deadline, ok := boxCtx.Deadline()
		if !ok {
			t.Fatalf("a %v budget lost its deadline in the box", budget)
		}
		return time.Until(deadline)
	}
	if got := sweepBoxOf(25 * time.Minute); got > 20*time.Minute+2*time.Second || got < 20*time.Minute-2*time.Second {
		t.Fatalf("sweep box with 25m left = %v, want 25m - %v freeze reserve", got, freezeReserve)
	}
	if got := sweepBoxOf(8 * time.Minute); got > billSweepBudget+2*time.Second || got < billSweepBudget-2*time.Second {
		t.Fatalf("sweep box with 8m left = %v, want the %v floor", got, billSweepBudget)
	}
	if got := sweepBoxOf(2 * time.Minute); got > 2*time.Minute {
		t.Fatalf("sweep box with 2m left = %v, want the whole remaining", got)
	}
	plain, cancel := context.WithCancel(context.Background())
	defer cancel()
	boxCtx, boxCancel := sweepBox(plain)
	defer boxCancel()
	if _, ok := boxCtx.Deadline(); ok {
		t.Fatal("a bare context must pass through unchanged")
	}
}
