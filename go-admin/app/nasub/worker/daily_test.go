package worker

import (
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
