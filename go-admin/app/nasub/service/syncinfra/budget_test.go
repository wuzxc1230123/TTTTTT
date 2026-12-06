package syncinfra

import (
	"context"
	"testing"
	"time"
)

func TestBudgetSmoothAndCooldown(t *testing.T) {
	ctx := context.Background()
	b := NewStrictBudget(3, time.Minute)
	for i := 0; i < 3; i++ {
		if !b.Allow(ctx, 1, 0, 1) {
			t.Fatalf("call %d unexpectedly denied", i)
		}
	}
	if b.Allow(ctx, 1, 0, 1) {
		t.Fatalf("4th call should be denied")
	}
	if rem := b.Remaining(ctx, 1, 0); rem != 0 {
		t.Fatalf("remaining = %d, want 0", rem)
	}
	// Pool 2 has its own independent bucket.
	if !b.Allow(ctx, 2, 0, 1) {
		t.Fatalf("pool 2 should not share pool 1's bucket")
	}
	// Cooldown blocks immediately even with remaining tokens.
	b.Cooldown(2, 0, time.Second)
	if !b.IsCooling(2, 0) {
		t.Fatalf("pool 2 slot 0 should be cooling")
	}
	if b.Allow(ctx, 2, 0, 1) {
		t.Fatalf("cooling slot must deny calls")
	}
}

func TestEgressPoolMultiSlotScaling(t *testing.T) {
	ctx := context.Background()
	eg := NewEgressPool([]string{"socks5://127.0.0.1:1080", "socks5://127.0.0.1:1081", "bad://ignored"})
	if eg.Size() != 3 {
		t.Fatalf("egress size = %d, want 3 (direct + 2 valid proxies)", eg.Size())
	}
	// Each slot gets 2 calls -> 6 total across 3 slots.
	b := NewStrictBudget(2, time.Minute)
	slotsHit := map[int]int{}
	for i := 0; i < 6; i++ {
		_, slot, ok := eg.TakeWait(ctx, b, 10, 0)
		if !ok {
			t.Fatalf("take %d failed; 3 slots * 2 calls should allow 6", i)
		}
		slotsHit[slot]++
	}
	if _, _, ok := eg.TakeWait(ctx, b, 10, 0); ok {
		t.Fatalf("7th take should be denied")
	}
	for s := 0; s < 3; s++ {
		if slotsHit[s] != 2 {
			t.Fatalf("slot %d hits = %d, want 2", s, slotsHit[s])
		}
	}
}

func TestCursorStoreMemoryRoundTrip(t *testing.T) {
	cs := NewCursorStore(nil)
	ctx := context.Background()
	if _, ok := cs.Load(ctx, 7); ok {
		t.Fatalf("empty store should return ok=false")
	}
	want := PoolCursor{Finger: "10/map[]|2/map[]", TailLow: 1000, TailTop: 2000, PassPage: 4, DirtyAgain: true}
	cs.Save(ctx, 7, want)
	got, ok := cs.Load(ctx, 7)
	if !ok || got != want {
		t.Fatalf("got %+v (ok=%v), want %+v", got, ok, want)
	}
	cs.AddPassSeen(ctx, 7, []int{101, 102, 103})
	seen, ok := cs.LoadPassSeen(ctx, 7)
	if !ok || !seen[101] || !seen[103] || len(seen) != 3 {
		t.Fatalf("LoadPassSeen = %v (ok=%v), want {101,102,103}", seen, ok)
	}
	cs.ClearPassSeen(ctx, 7)
	if _, ok := cs.LoadPassSeen(ctx, 7); ok {
		t.Fatalf("expected ClearPassSeen to empty set")
	}
	cs.SaveBacklog(ctx, 7, []int{55, 66})
	if bl := cs.LoadBacklog(ctx, 7); len(bl) != 2 || bl[0] != 55 || bl[1] != 66 {
		t.Fatalf("LoadBacklog = %v, want [55 66]", bl)
	}
}

func TestBudgetWaitSmoothReplenish(t *testing.T) {
	ctx := context.Background()
	// 20 calls per second -> 50ms per token. Exhaust initial burst, then Wait
	// should succeed smoothly within 200ms instead of failing immediately.
	b := NewStrictBudget(2, 100*time.Millisecond)
	if !b.Allow(ctx, 9, 0, 1) || !b.Allow(ctx, 9, 0, 1) {
		t.Fatalf("initial burst should allow 2")
	}
	if b.Allow(ctx, 9, 0, 1) {
		t.Fatalf("3rd immediate call should deny")
	}
	if !b.Wait(ctx, 9, 0, 200*time.Millisecond) {
		t.Fatalf("Wait should smoothly acquire replenished token within 200ms")
	}
}
