package requestlog

import (
	"context"
	"testing"
	"time"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/newapi"
)

// countingLookup answers from a map and counts the lookups.
type countingLookup struct {
	known   map[int]ChannelRef
	lookups int
}

func (f *countingLookup) do(_ context.Context, _ int64, remoteID int) (ChannelRef, bool, error) {
	f.lookups++
	r, ok := f.known[remoteID]
	return r, ok, nil
}

func bufferedRows(s *Syncer, poolID int64) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.pools[poolID].buf)
}

// 刚推上站的渠道：查不到只记 missTTL，下一个窗口（requestlogevery 之后）就
// 认得它，overlap 把这期间丢的行带回来。记满 indexTTL 的话它要连丢三个窗口
// 的行，最后一个窗口的 overlap 也够不回来——新渠道头几分钟的用量永久缺失。
func TestANewlyPushedChannelIsKnownByTheNextWindow(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	const now = 1_800_000_000
	lookup := &countingLookup{known: map[int]ChannelRef{}}
	s := newSyncer(db, now, 0)
	s.Lookup = lookup.do

	// 第一个窗口：渠道还没推上站（投放行还没有）。
	if _, err := s.Plan(ctx, 7, now); err != nil {
		t.Fatalf("plan: %v", err)
	}
	for i := range 50 {
		if err := s.Take(ctx, 7, consume(int64(i+1), now-settle-10-int64(i))); err != nil {
			t.Fatalf("take: %v", err)
		}
	}
	if got := bufferedRows(s, 7); got != 0 {
		t.Fatalf("%d rows buffered for a channel that is not ours, want none", got)
	}
	if lookup.lookups != 1 {
		t.Fatalf("the channel was looked up %d times in one window, want once — a row each would hammer the database", lookup.lookups)
	}

	// 推上站了。下一个窗口在 requestlogevery（120s）之后、indexTTL（300s）
	// 之内：必须认得它。
	lookup.known[5] = ours
	s.Now = func() time.Time { return time.Unix(now+120, 0) }
	if _, err := s.Plan(ctx, 7, now+120); err != nil {
		t.Fatalf("plan: %v", err)
	}
	if err := s.Take(ctx, 7, consume(100, now+100)); err != nil {
		t.Fatalf("take: %v", err)
	}
	if got := bufferedRows(s, 7); got != 1 {
		t.Fatalf("%d rows buffered after the channel was pushed, want 1 — the next window must know a channel pushed since the last one", got)
	}
}

// 别人的渠道：missTTL 内不重复查库；过了就再查一次（它可能刚被推上站）。
func TestAForeignChannelIsLookedUpOncePerWindow(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	const now = 1_800_000_000
	lookup := &countingLookup{known: map[int]ChannelRef{}}
	s := newSyncer(db, now, 0)
	s.Lookup = lookup.do
	foreign := newapi.LogRow{ID: 1, CreatedAt: now - settle - 5, Type: models.RequestLogConsume, ChannelID: 9, ModelName: "gpt-x", Quota: 1}

	if _, err := s.Plan(ctx, 7, now); err != nil {
		t.Fatalf("plan: %v", err)
	}
	for i := range 200 {
		foreign.ID = int64(i + 1)
		if err := s.Take(ctx, 7, foreign); err != nil {
			t.Fatalf("take: %v", err)
		}
	}
	if lookup.lookups != 1 || bufferedRows(s, 7) != 0 {
		t.Fatalf("%d lookups, %d rows for a foreign channel, want 1 lookup and no rows", lookup.lookups, bufferedRows(s, 7))
	}

	// 同一个窗口稍后再来一批（missTTL 之内）：不查。
	s.Now = func() time.Time { return time.Unix(now+10, 0) }
	if err := s.Take(ctx, 7, foreign); err != nil {
		t.Fatalf("take: %v", err)
	}
	if lookup.lookups != 1 {
		t.Fatalf("%d lookups within missTTL, want still 1", lookup.lookups)
	}

	// 下一个窗口：再查一次——别人的渠道也可能刚变成我们的。
	s.Now = func() time.Time { return time.Unix(now+120, 0) }
	if err := s.Take(ctx, 7, foreign); err != nil {
		t.Fatalf("take: %v", err)
	}
	if lookup.lookups != 2 {
		t.Fatalf("%d lookups after missTTL, want the channel asked again", lookup.lookups)
	}
}
