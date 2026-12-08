package worker

import (
	"context"
	"strconv"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

// SyncDriver is the orchestration layer shared by the sync domains (ADR-001's
// L4, executed): per-pool adaptive rhythm, per-pool singleflight, capability
// downgrade flags. It knows no business protocol — state_json, log windows
// and probe values stay in their domains (the boundary in
// docs/nasub-sync-architecture.md) — and it is strictly in-process: no RPC,
// no goroutine fan-out of its own, no connections. Callers hand in the
// per-pool lock they already share with their TryLock paths, so the mutex
// ownership never forks.
//
// Concurrency: every per-pool state (rhythm, flags) sits behind d.mu; the
// singleflight merges concurrent rounds of one pool — the first runs, the
// rest inherit its result without re-running. All methods tolerate a nil
// receiver so ad-hoc test fixtures work without wiring.
type SyncDriver struct {
	name string

	mu      sync.Mutex
	rhythms map[int64]*Rhythm
	flags   map[int64]map[string]flagMark
	sf      singleflight.Group

	// clock answers now for the flags' expiry; nil means the system clock.
	clock func() time.Time
}

// flagMark is one capability downgrade flag and when it was last concluded.
type flagMark struct {
	on bool
	at time.Time
}

// flagTTL is how long a capability downgrade holds. A flag records what the
// site answered once; a site that gains the capability (an upgrade, a
// permission granted) would otherwise stay downgraded until the worker
// restarts. After the TTL the pool takes the fast path again, and a site
// that still lacks the capability costs one refused call per TTL.
const flagTTL = 6 * time.Hour

// NewSyncDriver builds a driver under the given label (logs).
func NewSyncDriver(name string) *SyncDriver {
	return &SyncDriver{name: name,
		rhythms: map[int64]*Rhythm{},
		flags:   map[int64]map[string]flagMark{}}
}

func (d *SyncDriver) now() time.Time {
	if d.clock != nil {
		return d.clock()
	}
	return time.Now()
}

// Rhythm is one pool's adaptive interval state machine: a quiet round
// (changed == 0) doubles the interval from the base up to the cap; any
// change snaps it back to the base. base above cap is its own floor — a
// configured interval never comes out shorter than asked.
type Rhythm struct {
	base, cap, cur time.Duration // cur = 0 → not stretched yet
}

// NewRhythm builds one pool's rhythm; base above cap is its own floor.
func NewRhythm(base, max time.Duration) *Rhythm {
	if base <= 0 {
		base = time.Minute
	}
	if max < base {
		max = base
	}
	return &Rhythm{base: base, cap: max}
}

// Advance answers the next interval after a round that wrote `changed` rows.
func (r *Rhythm) Advance(changed int) time.Duration {
	if changed > 0 {
		r.cur = 0
		return r.base
	}
	if r.cur == 0 {
		r.cur = r.base * 2
	} else {
		r.cur *= 2
	}
	if ceil := max(r.base, r.cap); r.cur > ceil {
		r.cur = ceil
	}
	return r.cur
}

// Advance advances pool's rhythm (creating it on first use) and answers the
// pool's next interval.
func (d *SyncDriver) Advance(poolID int64, base, cap time.Duration, changed int) time.Duration {
	if d == nil {
		return NewRhythm(base, cap).Advance(changed)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	r, ok := d.rhythms[poolID]
	if !ok || r.base != base || r.cap != cap {
		r = NewRhythm(base, cap)
		d.rhythms[poolID] = r
	}
	return r.Advance(changed)
}

// Reset clears pool's stretch (an activity signal from outside the rounds:
// an audit-detected out-of-band change puts the pool back on the base beat).
func (d *SyncDriver) Reset(poolID int64) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.rhythms, poolID)
}

// Flag answers a pool's capability downgrade flag (e.g. "bulk", "export").
// A flag older than flagTTL reads as unset: the pool is asked again.
func (d *SyncDriver) Flag(poolID int64, key string) bool {
	if d == nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.flags[poolID][key].live(d.now())
}

// live answers whether the mark is set and still within the TTL.
func (m flagMark) live(now time.Time) bool {
	return m.on && now.Sub(m.at) < flagTTL
}

// SetFlag stores one capability downgrade flag, concluded now.
func (d *SyncDriver) SetFlag(poolID int64, key string, v bool) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.flags == nil {
		d.flags = map[int64]map[string]flagMark{}
	}
	if d.flags[poolID] == nil {
		d.flags[poolID] = map[string]flagMark{}
	}
	d.flags[poolID][key] = flagMark{on: v, at: d.now()}
}

// Flagged lists the pools whose flag `key` is set and not expired.
func (d *SyncDriver) Flagged(key string) []int64 {
	if d == nil {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	var out []int64
	for pid, flags := range d.flags {
		if flags[key].live(now) {
			out = append(out, pid)
		}
	}
	return out
}

// Do runs one pool's round under the shared singleflight: concurrent
// triggers of the same pool collapse — the first runs (holding `lock`, the
// caller's per-pool mutex, when non-nil), the rest inherit its result.
// Returns the round's error — ctx's own when ctx ended while the lock was
// still held elsewhere, in which case the round did not run.
func (d *SyncDriver) Do(ctx context.Context, poolID int64, lock *sync.Mutex, round func(ctx context.Context) (int, error)) error {
	if d == nil {
		// 未接线的（测试）装配：退化为直跑，语义不变。
		if !lockContext(ctx, lock) {
			return ctx.Err()
		}
		if lock != nil {
			defer lock.Unlock()
		}
		_, err := round(ctx)
		return err
	}
	_, err, _ := d.sf.Do(strconv.FormatInt(poolID, 10), func() (any, error) {
		if !lockContext(ctx, lock) {
			return nil, ctx.Err()
		}
		if lock != nil {
			defer lock.Unlock()
		}
		_, err := round(ctx)
		return nil, err
	})
	return err
}

// lockWait is how often a round waiting for its pool's lock looks again.
const lockWait = 20 * time.Millisecond

// lockContext takes lk for the caller — nil included, a round with no lock of
// its own — or answers false when ctx ends first: a round must not sit on the
// lock past its own deadline. The Asynq pool-sync task used to park on it for
// as long as a resync or a long pass held it, five minutes past its deadline
// and again on each retry, and ran on a spent context when the lock came.
func lockContext(ctx context.Context, lk *sync.Mutex) bool {
	if lk == nil {
		return true
	}
	tick := time.NewTicker(lockWait)
	defer tick.Stop()
	for {
		if lk.TryLock() {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-tick.C:
		}
	}
}
