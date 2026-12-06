package worker

import (
	"testing"
	"time"
)

// The adaptive refresh rhythm (shared SyncDriver.Rhythm): a quiet pool's
// targeted interval doubles from the base up to idleMax; activity (any cache
// write) resets it to the base.

func TestStretchIdleDoublesToCap(t *testing.T) {
	d := NewSyncDriver("test")
	base := time.Minute

	want := []time.Duration{2 * time.Minute, 4 * time.Minute, 8 * time.Minute,
		16 * time.Minute, 30 * time.Minute, 30 * time.Minute}
	for i, w := range want {
		if got := d.Advance(7, base, idleMax, 0); got != w {
			t.Fatalf("stretch %d = %v, want %v", i, got, w)
		}
	}
}

func TestAdaptiveResetAndFloor(t *testing.T) {
	d := NewSyncDriver("test")
	// Activity resets the pool back to the base.
	d.Advance(7, time.Minute, idleMax, 0)
	d.Reset(7)
	if got := d.Advance(7, time.Minute, idleMax, 0); got != 2*time.Minute {
		t.Fatalf("after reset = %v, want 2m (one doubling from base)", got)
	}
	// A change snaps the interval back to the base directly.
	d.Advance(7, time.Minute, idleMax, 0)
	if got := d.Advance(7, time.Minute, idleMax, 5); got != time.Minute {
		t.Fatalf("changed round = %v, want the base itself", got)
	}
	// A base above the cap is its own floor: no configured interval may come
	// out shorter than the operator asked for.
	d.Reset(7)
	if got := d.Advance(7, time.Hour, idleMax, 0); got != time.Hour {
		t.Fatalf("base above cap = %v, want the base itself", got)
	}
}
