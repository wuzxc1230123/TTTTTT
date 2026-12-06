package worker

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The shared SyncDriver's own contracts: singleflight merging, per-pool flag
// isolation, nil-safety.

func TestDriverDoMergesConcurrentRounds(t *testing.T) {
	ctx := context.Background()
	d := NewSyncDriver("test")
	var runs atomic.Int64
	round := func(ctx context.Context) (int, error) {
		runs.Add(1)
		time.Sleep(20 * time.Millisecond) // hold the round so the others queue
		return 0, nil
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = d.Do(ctx, 1, nil, round)
		}()
	}
	wg.Wait()
	if runs.Load() != 1 {
		t.Fatalf("concurrent Do of one pool ran %d rounds, want exactly 1 (the rest share the result)", runs.Load())
	}
}

func TestDriverDoRoundHoldsThePoolMutex(t *testing.T) {
	ctx := context.Background()
	d := NewSyncDriver("test")
	lk := &sync.Mutex{}
	err := d.Do(ctx, 1, lk, func(ctx context.Context) (int, error) {
		if lk.TryLock() {
			return 0, errFenceLost // marker: the round must hold its pool's mutex
		}
		return 0, nil
	})
	// errFenceLost repurposed here purely as a sentinel for the assertion.
	if err != nil && err.Error() == errFenceLost.Error() {
		t.Fatalf("round did not hold the pool mutex handed to Do")
	}
}

func TestDriverFlagsIsolatedPerPoolAndKey(t *testing.T) {
	d := NewSyncDriver("test")
	d.SetFlag(1, "bulk", true)
	if !d.Flag(1, "bulk") {
		t.Fatalf("set flag must read back true")
	}
	if d.Flag(2, "bulk") {
		t.Fatalf("flag leaked to another pool")
	}
	if d.Flag(1, "export") {
		t.Fatalf("flag leaked to another key")
	}
	flagged := d.Flagged("bulk")
	if len(flagged) != 1 || flagged[0] != 1 {
		t.Fatalf("Flagged(bulk) = %v, want [1]", flagged)
	}
}

func TestDriverNilSafe(t *testing.T) {
	var d *SyncDriver
	if d.Flag(1, "bulk") {
		t.Fatalf("nil driver must answer flags false")
	}
	d.SetFlag(1, "bulk", true) // must not panic
	d.Reset(1)                 // must not panic
	if got := d.Advance(1, time.Minute, idleMax, 0); got != 2*time.Minute {
		t.Fatalf("nil driver Advance = %v, want a computed rhythm", got)
	}
	if err := (d).Do(context.Background(), 1, nil, func(ctx context.Context) (int, error) {
		return 0, nil
	}); err != nil {
		t.Fatalf("nil driver Do must still run the round: %v", err)
	}
}

// 旗标记录的是站点当时怎么回答的。站点升级后补上了能力，旗标不能跟着
// worker 的生命周期一直亮着：到期即失效，池子回到快路径上再问一次；站点
// 仍然不支持则再亮一次，每次 TTL 只多花一次被拒的调用。
func TestDriverFlagsExpire(t *testing.T) {
	d := NewSyncDriver("test")
	now := time.Unix(1_700_000_000, 0)
	d.clock = func() time.Time { return now }

	d.SetFlag(1, "bulk", true)
	d.SetFlag(1, "export", true)
	d.SetFlag(2, "batchstatus", true)
	if !d.Flag(1, "bulk") || !d.Flag(1, "export") || !d.Flag(2, "batchstatus") {
		t.Fatal("a flag just set must read back true")
	}

	now = now.Add(flagTTL - time.Second)
	if !d.Flag(1, "bulk") || len(d.Flagged("batchstatus")) != 1 {
		t.Fatal("inside the TTL the flag must still hold")
	}

	now = now.Add(2 * time.Second)
	if d.Flag(1, "bulk") || d.Flag(1, "export") || d.Flag(2, "batchstatus") {
		t.Fatal("past the TTL the flag must read as unset — the pool has to be asked again")
	}
	if got := d.Flagged("batchstatus"); len(got) != 0 {
		t.Fatalf("Flagged(batchstatus) = %v past the TTL, want none", got)
	}

	// 再问一次得到同样的回答：旗标重新计时，而不是一经失效永久失效。
	d.SetFlag(1, "bulk", true)
	if !d.Flag(1, "bulk") {
		t.Fatal("a re-concluded flag must hold again")
	}
	if d.Flag(1, "export") {
		t.Fatal("a flag nobody re-concluded must stay expired")
	}

	// 明确清掉的旗标立即失效，不受 TTL 影响。
	d.SetFlag(1, "bulk", false)
	if d.Flag(1, "bulk") {
		t.Fatal("a cleared flag must read false at once")
	}
}
