package syncinfra

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// inFlight counts how many units run at once, overall and per key.
type inFlight[K comparable] struct {
	now, peak atomic.Int64
	mu        sync.Mutex
	perKey    map[K]int64
	peakKey   map[K]int64
}

func newInFlight[K comparable]() *inFlight[K] {
	return &inFlight[K]{perKey: map[K]int64{}, peakKey: map[K]int64{}}
}

func (c *inFlight[K]) enter(key K) {
	if n := c.now.Add(1); n > c.peak.Load() {
		c.peak.Store(n)
	}
	c.mu.Lock()
	c.perKey[key]++
	if c.perKey[key] > c.peakKey[key] {
		c.peakKey[key] = c.perKey[key]
	}
	c.mu.Unlock()
}

func (c *inFlight[K]) exit(key K) {
	c.now.Add(-1)
	c.mu.Lock()
	c.perKey[key]--
	c.mu.Unlock()
}

// runAll dispatches one unit per key of keys and waits, answering how many
// units ran.
func runAll[K comparable](t *testing.T, max, perKey int, keys []K) (ran int, peak int64, peakKey map[K]int64) {
	t.Helper()
	count := newInFlight[K]()
	var done atomic.Int64
	f := NewFanout[K](max, perKey)
	for _, key := range keys {
		k := key
		if !f.Go(context.Background(), k, func() {
			count.enter(k)
			time.Sleep(2 * time.Millisecond)
			count.exit(k)
			done.Add(1)
		}) {
			t.Fatalf("Go refused a unit with a live context")
		}
	}
	f.Wait()
	count.mu.Lock()
	defer count.mu.Unlock()
	out := make(map[K]int64, len(count.peakKey))
	for k, v := range count.peakKey {
		out[k] = v
	}
	return int(done.Load()), count.peak.Load(), out
}

func TestFanoutRunsEveryUnitWithinItsCaps(t *testing.T) {
	keys := make([]string, 0, 60)
	for i := 0; i < 40; i++ {
		keys = append(keys, "a") // a busy site: forty units
	}
	for i := 0; i < 20; i++ {
		keys = append(keys, "b")
	}
	ran, peak, peakKey := runAll(t, 4, 2, keys)
	if ran != len(keys) {
		t.Fatalf("ran %d units, want %d: a unit was dropped", ran, len(keys))
	}
	if peak > 4 {
		t.Fatalf("%d units in flight at once, want at most the overall cap 4", peak)
	}
	for key, p := range peakKey {
		if p > 2 {
			t.Fatalf("%d units of key %q in flight at once, want at most the per-key cap 2", p, key)
		}
	}
	// The busy key must not have starved the other one: with 2 of 4 slots
	// its cap leaves room for the rest.
	if peakKey["a"] != 2 || peakKey["b"] == 0 {
		t.Fatalf("per-key peaks a=%d b=%d: want the busy key held at 2 and the other served", peakKey["a"], peakKey["b"])
	}
}

func TestFanoutClampsItsCaps(t *testing.T) {
	for _, tc := range []struct {
		max, perKey      int
		wantMax, wantKey int64
	}{
		{0, 0, 1, 1},  // nothing asked: one at a time
		{-3, 7, 1, 1}, // a negative overall cap
		{3, 10, 3, 3}, // a per-key cap above the overall one
		{2, 1, 2, 1},  // the ordinary case
	} {
		keys := []int{1, 1, 2, 2, 1, 2, 1, 2}
		ran, peak, peakKey := runAll(t, tc.max, tc.perKey, keys)
		if ran != len(keys) {
			t.Fatalf("max=%d perKey=%d: ran %d, want %d", tc.max, tc.perKey, ran, len(keys))
		}
		if peak > tc.wantMax || peakKey[1] > tc.wantKey || peakKey[2] > tc.wantKey {
			t.Fatalf("max=%d perKey=%d: peaks overall=%d per key=%v, want at most %d and %d",
				tc.max, tc.perKey, peak, peakKey, tc.wantMax, tc.wantKey)
		}
	}
}

func TestFanoutStopsDispatchingOnACancelledContext(t *testing.T) {
	f := NewFanout[string](1, 1)
	ctx, cancel := context.WithCancel(context.Background())
	release := make(chan struct{})
	var ran atomic.Int64
	if !f.Go(ctx, "a", func() { <-release; ran.Add(1) }) {
		t.Fatal("the first unit must be admitted")
	}
	// The one slot is taken: a second unit waits for it — until ctx ends.
	waited := make(chan bool, 1)
	go func() { waited <- f.Go(ctx, "a", func() { ran.Add(1) }) }()
	time.Sleep(10 * time.Millisecond)
	cancel()
	if <-waited {
		t.Fatal("Go admitted a unit after its context ended")
	}
	close(release)
	f.Wait()
	if ran.Load() != 1 {
		t.Fatalf("ran %d units, want only the one admitted before the cancel", ran.Load())
	}
	// The slot the refused unit gave back is free again.
	if !f.Go(context.Background(), "a", func() { ran.Add(1) }) {
		t.Fatal("the overall slot was not released by the refused unit")
	}
	f.Wait()
	if ran.Load() != 2 {
		t.Fatalf("ran %d units after the cancel, want 2", ran.Load())
	}
}

func TestFanoutContainsAPanicAndGoesOn(t *testing.T) {
	f := NewFanout[int](2, 2)
	var panicked []string
	f.OnPanic = func(name string) { panicked = append(panicked, name) }
	var after atomic.Int64
	if !f.Go(context.Background(), 7, func() { panic("a bad row") }) {
		t.Fatal("Go refused the unit")
	}
	if !f.Go(context.Background(), 8, func() { after.Add(1) }) {
		t.Fatal("Go refused the unit after the panicking one")
	}
	f.Wait() // returns: the panic neither killed the process nor hung the wait
	if len(panicked) != 1 || panicked[0] != "fanout:7" {
		t.Fatalf("OnPanic got %v, want [fanout:7]", panicked)
	}
	if after.Load() != 1 {
		t.Fatal("the unit after the panicking one did not run")
	}
}

func TestFanoutDefaultGuardRecovers(t *testing.T) {
	// No OnPanic: the default guard logs. Reaching the assertion means the
	// panic was recovered.
	f := NewFanout[int](1, 1)
	_ = f.Go(context.Background(), 1, func() { panic(errors.New("boom")) })
	f.Wait()
}
