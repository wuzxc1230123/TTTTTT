// Package syncinfra holds the shared rate-limiting, egress-proxy pooling,
// cursor persistence, and Asynq distributed task-queue primitives for nasub's
// sync loops. When Redis is configured (extend.nasub.redisaddr), it uses
// go-redis/redis_rate (GCRA) + hibiken/asynq + Redis Hash/Set cursors; without
// Redis (unit tests or minimal setups), it degrades cleanly to in-process
// token buckets (golang.org/x/time/rate) and memory cursors.
package syncinfra

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-redis/redis_rate/v10"
	"github.com/redis/go-redis/v9"
	"golang.org/x/time/rate"

	"go-admin/app/nasub/service/newapi"
)

// DefaultWindow is upstream new-api's GLOBAL_API_RATE_LIMIT window (180s).
const DefaultWindow = 180 * time.Second

// Budget is a unified, smooth per-(pool, egress) rate limiter shared across
// all sync callers (pusher reads/writes, probes, bill checks, board, site
// health, realtime log export). With Redis it enforces GCRA atomically via
// redis_rate; without Redis it falls back to a smooth in-process token bucket
// (x/time/rate).
type Budget struct {
	limit  int
	window time.Duration
	burst  int

	rdb     *redis.Client
	limiter *redis_rate.Limiter

	mu       sync.Mutex
	local    map[string]*rate.Limiter
	cooldown map[string]time.Time
}

// NewBudget creates a unified limiter allowing limit calls per window for each
// (pool, egress) slot. rdb may be nil for local-only mode.
func NewBudget(rdb *redis.Client, limit int, window time.Duration) *Budget {
	if limit <= 0 {
		limit = 240
	}
	if window <= 0 {
		window = DefaultWindow
	}
	burst := max(min(limit/4, 60), 10)
	if limit < burst {
		burst = limit
	}
	b := &Budget{
		limit:    limit,
		window:   window,
		burst:    burst,
		rdb:      rdb,
		local:    map[string]*rate.Limiter{},
		cooldown: map[string]time.Time{},
	}
	if rdb != nil {
		b.limiter = redis_rate.NewLimiter(rdb)
	}
	return b
}

// NewStrictBudget creates a local-only limiter whose initial burst equals
// limit (used by deterministic unit tests that expect an exact call count in
// one synchronous round).
func NewStrictBudget(limit int, window time.Duration) *Budget {
	if limit <= 0 {
		limit = 240
	}
	if window <= 0 {
		window = DefaultWindow
	}
	return &Budget{
		limit:    limit,
		window:   window,
		burst:    limit,
		local:    map[string]*rate.Limiter{},
		cooldown: map[string]time.Time{},
	}
}

func budgetKey(poolID int64, egress int) string {
	return fmt.Sprintf("nasub:rl:%d:%d", poolID, egress)
}

func (b *Budget) localLimiter(key string) *rate.Limiter {
	b.mu.Lock()
	defer b.mu.Unlock()
	if l, ok := b.local[key]; ok {
		return l
	}
	r := rate.Every(b.window / time.Duration(b.limit))
	l := rate.NewLimiter(r, b.burst)
	b.local[key] = l
	return l
}

// IsCooling reports whether (poolID, egress) is currently in 429 cooldown.
func (b *Budget) IsCooling(poolID int64, egress int) bool {
	if b == nil {
		return false
	}
	key := budgetKey(poolID, egress)
	b.mu.Lock()
	until := b.cooldown[key]
	b.mu.Unlock()
	return time.Now().Before(until)
}

// Cooldown pauses (poolID, egress) for d after an upstream HTTP 429.
func (b *Budget) Cooldown(poolID int64, egress int, d time.Duration) {
	if b == nil || d <= 0 {
		return
	}
	key := budgetKey(poolID, egress)
	until := time.Now().Add(d)
	b.mu.Lock()
	if until.After(b.cooldown[key]) {
		b.cooldown[key] = until
	}
	b.mu.Unlock()
}

// Allow tries to consume n units immediately without blocking.
func (b *Budget) Allow(ctx context.Context, poolID int64, egress int, n int) bool {
	ok, _ := b.allowHint(ctx, poolID, egress, n)
	return ok
}

// allowHint attempts to consume n units and, when denied, returns the minimum
// duration until the next token becomes available (used by Wait).
func (b *Budget) allowHint(ctx context.Context, poolID int64, egress int, n int) (bool, time.Duration) {
	if b == nil || n <= 0 {
		return true, 0
	}
	if b.IsCooling(poolID, egress) {
		key := budgetKey(poolID, egress)
		b.mu.Lock()
		wait := time.Until(b.cooldown[key])
		b.mu.Unlock()
		if wait < 0 {
			wait = 0
		}
		return false, wait
	}
	key := budgetKey(poolID, egress)
	if b.limiter != nil {
		lim := redis_rate.Limit{
			Rate:   b.limit,
			Burst:  b.burst,
			Period: b.window,
		}
		res, err := b.limiter.AllowN(ctx, key, lim, n)
		if err == nil {
			if res.Allowed >= n {
				return true, 0
			}
			return false, res.RetryAfter
		}
		log.Printf("syncinfra: redis_rate fallback for %s: %v", key, err)
	}
	l := b.localLimiter(key)
	res := l.ReserveN(time.Now(), n)
	if !res.OK() {
		return false, b.window
	}
	delay := res.Delay()
	if delay <= 0 {
		return true, 0
	}
	res.Cancel()
	return false, delay
}

// Wait acquires 1 unit on (poolID, egress), sleeping up to maxWait for smooth
// token replenishment instead of giving up the moment the burst empties.
// This ensures full utilization of the configured statecalls rate without
// bursting into upstream 429s.
func (b *Budget) Wait(ctx context.Context, poolID int64, egress int, maxWait time.Duration) bool {
	if b == nil {
		return true
	}
	ok, retryAfter := b.allowHint(ctx, poolID, egress, 1)
	if ok {
		return true
	}
	if maxWait <= 0 || retryAfter <= 0 || retryAfter > maxWait {
		return false
	}
	t := time.NewTimer(retryAfter)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
	}
	return b.Allow(ctx, poolID, egress, 1)
}

// Remaining estimates how many calls are currently available on (poolID, egress)
// without consuming them. Thread-safe and window-aware.
func (b *Budget) Remaining(ctx context.Context, poolID int64, egress int) int {
	if b == nil {
		return 0
	}
	if b.IsCooling(poolID, egress) {
		return 0
	}
	key := budgetKey(poolID, egress)
	if b.limiter != nil {
		lim := redis_rate.Limit{
			Rate:   b.limit,
			Burst:  b.burst,
			Period: b.window,
		}
		if res, err := b.limiter.AllowN(ctx, key, lim, 0); err == nil {
			return res.Remaining
		}
	}
	tok := int(b.localLimiter(key).Tokens())
	if tok < 0 {
		return 0
	}
	return tok
}

// Limit returns the configured per-window call limit.
func (b *Budget) Limit() int {
	if b == nil {
		return 0
	}
	return b.limit
}

// EgressPool manages the direct route (slot 0) plus any configured SOCKS5
// egress proxies (slots 1..N).
type EgressPool struct {
	proxies []string // slot 0 is "" (direct), slots 1..N are socks5 URLs
	rr      atomic.Uint64
}

// NewEgressPool validates and registers the optional sync proxies alongside
// slot 0 (direct).
func NewEgressPool(proxies []string) *EgressPool {
	slots := []string{""}
	for _, raw := range proxies {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if _, err := newapi.WithProxy(context.Background(), raw); err != nil {
			log.Printf("syncinfra: ignoring invalid sync proxy %q: %v", raw, err)
			continue
		}
		slots = append(slots, raw)
	}
	return &EgressPool{proxies: slots}
}

// Size returns the number of egress slots (always >= 1).
func (e *EgressPool) Size() int {
	if e == nil || len(e.proxies) == 0 {
		return 1
	}
	return len(e.proxies)
}

func (e *EgressPool) attach(ctx context.Context, slot int) context.Context {
	if e != nil && slot >= 0 && slot < len(e.proxies) && e.proxies[slot] != "" {
		if pctx, err := newapi.WithProxy(ctx, e.proxies[slot]); err == nil {
			return pctx
		}
	}
	return ctx
}

// Take acquires 1 call unit immediately on an available egress slot.
func (e *EgressPool) Take(ctx context.Context, budget *Budget, poolID int64) (context.Context, int, bool) {
	return e.TakeWait(ctx, budget, poolID, 0)
}

// TakeWait acquires 1 call unit on an available egress slot, waiting up to
// maxWait on the soonest-replenishing slot when all slots' immediate bursts
// are spent.
func (e *EgressPool) TakeWait(ctx context.Context, budget *Budget, poolID int64, maxWait time.Duration) (context.Context, int, bool) {
	n := e.Size()
	start := int(e.rr.Add(1)-1) % n
	bestSlot := -1
	bestDelay := maxWait + time.Second
	for i := 0; i < n; i++ {
		slot := (start + i) % n
		if budget == nil {
			return e.attach(ctx, slot), slot, true
		}
		ok, delay := budget.allowHint(ctx, poolID, slot, 1)
		if ok {
			return e.attach(ctx, slot), slot, true
		}
		if maxWait > 0 && delay > 0 && delay <= maxWait && delay < bestDelay {
			bestDelay = delay
			bestSlot = slot
		}
	}
	if bestSlot >= 0 && budget.Wait(ctx, poolID, bestSlot, maxWait) {
		return e.attach(ctx, bestSlot), bestSlot, true
	}
	return ctx, 0, false
}

// TotalRemaining returns the sum of currently available calls across all slots.
func (e *EgressPool) TotalRemaining(ctx context.Context, budget *Budget, poolID int64) int {
	if budget == nil {
		return 0
	}
	total := 0
	for slot := 0; slot < e.Size(); slot++ {
		total += budget.Remaining(ctx, poolID, slot)
	}
	return total
}
