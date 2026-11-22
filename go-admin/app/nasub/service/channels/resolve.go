package channels

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/logstore"
	"go-admin/app/nasub/service/newapi"
)

// A channel is one local record and a placement in every pool it goes to; each
// created placement is a new-api channel with that pool's own id. The local id
// is the only one any answer calls the channel by.
//
// Sync-only: a pool's own rows are read live nowhere — every live row below is
// the push worker's cached read of the placement (state_json), refreshed every
// few minutes and right after a write that went through that pool (recache).

var (
	errPushing  = errf(http.StatusConflict, "渠道正在推送到号池，请稍后再试")
	errPoolDown = errf(http.StatusServiceUnavailable, "号池暂时不可用，请稍后再试")
	errGone     = errf(http.StatusNotFound, "渠道已在 new-api 删除")
	errFailed   = errf(http.StatusConflict, "渠道推送到号池失败，请联系管理员重试")
)

// errNotRead: the push worker has not read the channels of a pool since one
// of them was created.
var errNotRead = errors.New("channel not read yet")

// staleAfter is how old a cached row is called stale: the worker refreshes
// each pool's rows every few minutes when it can.
const staleAfter = 15 * time.Minute

// stale says a cached row was read longer than staleAfter ago.
func stale(at int64) bool { return at > 0 && at < time.Now().Add(-staleAfter).Unix() }

// cached is the row a placement was last read with: nil if new-api no longer
// had it, errNotRead before the first read.
func cached(p Placement) (*newapi.Channel, error) {
	if p.CachedAt == 0 {
		return nil, errNotRead
	}
	// A placement that was read once and later dropped by new-api keeps its
	// state_at with a NULL state_json: that is "gone", not a damaged row —
	// CacheStates always writes the two together, and the channel being
	// absent is exactly what a refresh after its deletion records.
	if len(p.Cached) == 0 || string(p.Cached) == "null" {
		return nil, nil
	}
	var c *newapi.Channel
	if err := json.Unmarshal(p.Cached, &c); err != nil {
		return nil, fmt.Errorf("cached row of channel %d: %w", p.NewAPIID, err)
	}
	return c, nil
}

// rows reads the cached new-api rows of the channels of ms; a pool that is
// down marks its created placements down rather than answering with a hole.
func rows(ms []Mapping, pools *connection.Pools) (map[PoolChannel]newapi.Channel, map[PoolChannel]bool) {
	found := map[PoolChannel]newapi.Channel{}
	down := map[PoolChannel]bool{}
	if pools == nil {
		return found, down
	}
	for _, p := range pools.List() {
		ids := InPool(ms, p.ID)
		if len(ids) == 0 {
			continue
		}
		if p.Reason != "" {
			for _, id := range ids {
				down[PoolChannel{p.ID, id}] = true
			}
			continue
		}
		for _, m := range ms {
			for _, pl := range m.Placements {
				if pl.PoolID != p.ID || pl.State != "created" {
					continue
				}
				c, err := cached(pl)
				if err != nil {
					if err != errNotRead {
						log.Printf("cached row of pool %d: %v", p.ID, err)
					}
					down[PoolChannel{p.ID, pl.NewAPIID}] = true
					continue
				}
				if c != nil {
					found[PoolChannel{p.ID, pl.NewAPIID}] = *c
				}
			}
		}
	}
	return found, down
}

// recache keeps the cached row of a placement in step with a change that went
// through its pool; the push worker reads it again later anyway. The write
// that called it also updates the channel's snapshot columns (D16), so the
// list page sees the change at once.
func recache(ctx context.Context, orm *gorm.DB, pool *connection.Pool, newapiID int, c newapi.Channel, edit func(*newapi.Channel), snapshotFor int) {
	edit(&c)
	raw, err := json.Marshal(c)
	if err == nil {
		err = CacheStates(ctx, orm, pool.ID, map[int]*newapi.Channel{newapiID: &c})
	}
	if err != nil {
		log.Printf("cache channel %d of pool %d: %v", newapiID, pool.ID, err)
	}
	_ = raw
	if snapshotFor > 0 {
		// The snapshot columns hold the home pool's unit -- what merged() and
		// the settlements fallback read -- so scale this pool's live figure
		// before it overwrites the merged one. Units unknown: the figure is
		// written as is, the next snapshot pass corrects it once they are.
		used := c.UsedQuota
		if pools := runtime.Pools(); pools != nil {
			if f, ok := factor(pools, pool); ok {
				used = scale(used, f)
			}
		}
		WriteSnapshot(ctx, orm, snapshotFor, Snapshot{Status: c.Status, UsedQuota: used})
	}
}

// Snapshot is the merged view of one channel as the list columns hold it.
type Snapshot struct {
	Status    int
	UsedQuota int64
}

// WriteSnapshot stores the merged status/used quota of a channel in its row
// (D16): the list page reads only local columns, at most five minutes behind.
// Failures are logged, not returned: a stale list beats a failed write over a
// value the next refresh corrects anyway.
func WriteSnapshot(ctx context.Context, orm *gorm.DB, channelID int, s Snapshot) {
	if err := orm.WithContext(ctx).Model(&models.Channel{}).Where("id = ?", channelID).Updates(map[string]any{
		"cached_status": s.Status, "cached_used_quota": s.UsedQuota,
		"cached_updated_at": time.Now().Unix(),
	}).Error; err != nil {
		log.Printf("snapshot channel %d: %v", channelID, err)
	}
}

// live is a placement whose new-api channel is there.
type live struct {
	pool *connection.Pool
	p    Placement
	c    newapi.Channel
}

// target is a channel of the caller's scope as the pools have it now.
type target struct {
	m     Mapping
	lives []live  // by seq; the first leads
	down  []int64 // pools of created placements that could not be read
}

func resolve(m Mapping, rowsFound map[PoolChannel]newapi.Channel, down map[PoolChannel]bool, pools *connection.Pools) target {
	t := target{m: m}
	for _, p := range m.Placements {
		if p.State != "created" {
			continue
		}
		k := PoolChannel{PoolID: p.PoolID, NewAPIID: p.NewAPIID}
		if down[k] {
			t.down = append(t.down, p.PoolID)
		} else if c, ok := rowsFound[k]; ok {
			t.lives = append(t.lives, live{pools.Get(p.PoolID), p, c})
		}
	}
	return t
}

// pushing says some placement is not created yet.
func (t target) pushing() bool {
	return slices.ContainsFunc(t.m.Placements, func(p Placement) bool { return p.State == "pending" || p.State == "pushing" })
}

// gone: no pool has the channel or will get it.
func (t target) gone() bool { return len(t.lives) == 0 && len(t.down) == 0 && !t.pushing() }

// need is for what only a live new-api channel can do.
func (t target) need() error {
	switch {
	case len(t.lives) > 0:
		return nil
	case len(t.down) > 0:
		return errPoolDown
	case t.pushing():
		return errPushing
	case slices.ContainsFunc(t.m.Placements, func(p Placement) bool { return p.State == "failed" }):
		return errFailed
	}
	return errGone
}

// lead is the live placement an operation on one pool uses: the first, or for
// an admin asking for one with poolID (> 0), that pool's.
func lead(t target, poolID int64) (live, error) {
	if err := t.need(); err != nil {
		return live{}, err
	}
	if poolID == 0 {
		return t.lives[0], nil
	}
	for _, l := range t.lives {
		if poolID == l.pool.ID {
			return l, nil
		}
	}
	return live{}, errf(http.StatusNotFound, "该渠道在此号池没有可用的投放")
}

// fanOut runs fn on every live placement. pending are the pools it did not
// reach, those down included, which the push worker brings in line; err is the
// first failure, and the answer when it is the only outcome (failed).
func (t target) fanOut(fn func(live) error) (pending []int64, err error) {
	pending = slices.Clone(t.down)
	for _, l := range t.lives {
		if e := fn(l); e != nil {
			var ce *connection.Error
			if errors.As(e, &ce) {
				log.Printf("channel %d in pool %d: %s", t.m.ChannelID, l.pool.ID, ce.Msg)
			}
			pending, err = append(pending, l.pool.ID), cmp.Or(err, e)
		}
	}
	return pending, err
}

// failed says a change reached no pool and none is left to bring it to later:
// it did not happen, and is answered as the error it met.
func (t target) failed(pending []int64, err error) bool {
	return err != nil && len(pending) == len(t.lives) && len(t.down) == 0 && !t.pushing()
}

// Spec is what every pool gets of a channel: its key, name, remark and status
// are added when it is pushed.
type Spec struct {
	newapi.ChannelInput
	Mode         string `json:"mode"` // single or multi_to_single
	MultiKeyMode string `json:"multi_key_mode,omitempty"`
}

// parseSpec reads a channel's spec; unreadable logs and answers as an empty
// one (written by this package only).
func parseSpec(raw json.RawMessage) Spec {
	var sp Spec
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &sp); err != nil {
			log.Printf("unreadable channel spec: %v", err)
		}
	}
	return sp
}

// PlacementView shows the state and pool of each placement, an admin also why
// it failed, a full-data caller also its new-api id.
type PlacementView struct {
	State    string `json:"state"`
	PoolID   int64  `json:"pool_id,omitempty"`
	PoolName string `json:"pool_name,omitempty"`
	Error    string `json:"error,omitempty"`
	NewAPIID int    `json:"newapi_channel_id,omitempty"`
	StateAt  int64  `json:"state_at,omitempty"`
	Stale    bool   `json:"stale,omitempty"`
}

// pushState sums up the placements: pending before any is created, done when
// all are, failed when one failed and none is created, partial otherwise.
func pushState(ps []Placement) string {
	created, failed := 0, 0
	for _, p := range ps {
		switch p.State {
		case "created":
			created++
		case "failed":
			failed++
		}
	}
	switch {
	case len(ps) > 0 && created == len(ps):
		return "done"
	case created > 0:
		return "partial"
	case failed > 0:
		return "failed"
	}
	return "pending"
}

// merged is the one row the pages show of a channel: the lead pool's, enabled
// if any pool has it enabled, the used quota of all of them in the home pool's
// unit and the latest balance. Without any live row it is made of the local
// record.
func merged(pools *connection.Pools, t target) (c newapi.Channel, exists bool) {
	if len(t.lives) == 0 {
		sp := parseSpec(t.m.Spec)
		c = newapi.Channel{ID: t.m.ChannelID, Name: t.m.Name, Type: sp.Type, Models: sp.Models, Group: sp.Group,
			CreatedTime: t.m.CreatedAt, ChannelInfo: json.RawMessage("{}")}
		if t.pushing() { // the status it will be created with
			c.Status = t.m.WantStatus
		}
		if t.m.CachedUsedQuota != nil { // 号池读不到：消耗列保留最后一次同步的已使用
			c.UsedQuota = int64(math.Round(*t.m.CachedUsedQuota))
		}
		return c, len(t.down) > 0
	}
	c = t.lives[0].c
	c.ID, c.UsedQuota = t.m.ChannelID, 0
	statuses := map[int]bool{}
	for _, l := range t.lives {
		statuses[l.c.Status] = true
		if f, ok := factor(pools, l.pool); ok {
			c.UsedQuota += scale(l.c.UsedQuota, f)
		}
	}
	switch {
	case statuses[1]:
		c.Status = 1
	case statuses[3]:
		c.Status = 3
	default:
		c.Status = 2
	}
	return c, true
}

// factor converts a pool's quota into the home pool's, which the pages show
// money in; false while either is not known.
func factor(pools *connection.Pools, p *connection.Pool) (float64, bool) {
	home := pools.Home()
	if home == nil {
		return 0, false
	}
	return home.QuotaPerUnit / p.QuotaPerUnit, home.QuotaPerUnit > 0 && p.QuotaPerUnit > 0
}

func scale(quota int64, factor float64) int64 {
	if factor == 1 {
		return quota
	}
	return int64(math.Round(float64(quota) * factor))
}

// liveUsage is one channel's used quota answered by the log store.
type liveUsage struct {
	quota int64 // home pool units
	live  bool  // false: some pool's sum was unreadable, keep the snapshot
}

// quotaCacheTTL is how long a pool's per-channel usage sums are reused across
// list requests: the aggregate runs over the whole 30-day collection, and the
// figures are only as fresh as the sync interval anyway. quotaStaleGrace is
// how long the last good read keeps serving while Mongo is failing — the
// caller's own rule (a stale column beats a failed page), now across requests.
const (
	quotaCacheTTL   = time.Minute
	quotaStaleGrace = 5 * time.Minute
)

type quotaEntry struct {
	quotas map[int64]int64
	readAt time.Time
}

var quotaCache = struct {
	sync.Mutex
	m map[int64]quotaEntry
}{m: map[int64]quotaEntry{}}

// quotaInflight collapses concurrent refreshes of one pool into a single
// Mongo aggregation: without it, the TTL expiry moment fires one full 30-day
// $group per concurrent list request.
var quotaInflight singleflight.Group

// cachedQuotas answers the pool's per-channel sums, from cache while fresh;
// a failing refresh keeps serving the last good read for the grace period.
func cachedQuotas(ctx context.Context, store *logstore.Store, poolID int64) (map[int64]int64, error) {
	quotaCache.Lock()
	e, read := quotaCache.m[poolID]
	if read && time.Since(e.readAt) < quotaCacheTTL {
		quotaCache.Unlock()
		return e.quotas, nil
	}
	quotaCache.Unlock()
	v, err, _ := quotaInflight.Do(strconv.FormatInt(poolID, 10), func() (any, error) {
		return store.ChannelQuotas(ctx, poolID)
	})
	if err != nil {
		quotaCache.Lock()
		e, read := quotaCache.m[poolID]
		grace := read && time.Since(e.readAt) < quotaStaleGrace
		quotaCache.Unlock()
		if grace {
			return e.quotas, nil // the refresh failed; the old sums stay one minute more
		}
		return nil, err
	}
	quotas := v.(map[int64]int64)
	quotaCache.Lock()
	quotaCache.m[poolID] = quotaEntry{quotas: quotas, readAt: time.Now()}
	quotaCache.Unlock()
	return quotas, nil
}

// liveUsages answers each channel's used quota from the log store's
// per-channel sums — as fresh as the pool's sync interval (消耗实时更新),
// not the push worker's five-minute snapshot — scaled into the home pool's
// unit exactly as merged() scales its copy. A log store that is down answers
// no live values at all: a stale column beats a failed page.
func liveUsages(ctx context.Context, pools *connection.Pools, ms []Mapping) map[int]liveUsage {
	out := map[int]liveUsage{}
	lazy := runtime.Mongo()
	if lazy == nil || pools == nil {
		return out
	}
	store := lazy.Get()
	if store == nil {
		return out
	}
	quotasByPool := map[int64]map[int64]int64{}
	factors := map[int64]float64{}
	noLogs := map[int64]bool{} // 方言没有日志导出的池：Mongo 里永远没有它的日志，
	                          // live 聚合会把消耗清成 0，必须保留快照/merged 值
	readPool := func(poolID int64) map[int64]int64 {
		if quotas, read := quotasByPool[poolID]; read {
			return quotas
		}
		quotas, err := cachedQuotas(ctx, store, poolID)
		if err != nil {
			logf("usage of pool %d: %v", poolID, err)
			quotasByPool[poolID] = nil // unreadable: keep the snapshot value
			return nil
		}
		quotasByPool[poolID] = quotas
		if pool := pools.Get(poolID); pool != nil {
			if !pool.HasLogs {
				noLogs[poolID] = true
			}
			if f, ok := factor(pools, pool); ok {
				factors[poolID] = f
			}
		}
		return quotas
	}
	for _, m := range ms {
		total, live := int64(0), true
		for _, p := range m.Placements {
			if p.State != "created" || p.NewAPIID == 0 {
				continue
			}
			quotas := readPool(p.PoolID) // 先读池，factors 才会被填充
			f, scaled := factors[p.PoolID]
			if !scaled || quotas == nil || noLogs[p.PoolID] {
				live = false // 无日志能力的池：消耗保留 merged/快照值，不能用 0 覆盖
				break
			}
			total += scale(quotas[int64(p.NewAPIID)], f)
		}
		if live {
			out[m.ChannelID] = liveUsage{quota: total, live: true}
		}
	}
	return out
}

// applyUsage replaces each item's used quota with its live value, leaving the
// merged snapshot value where there is none. out is built of ms, in order.
// UsedDollar follows the quota: the home pool's quota_per_unit turns the
// home-unit sum into the dollar figure new-api's pages show.
func applyUsage(ctx context.Context, pools *connection.Pools, ms []Mapping, out []ListItem) {
	usages := liveUsages(ctx, pools, ms)
	var home *connection.Pool
	if pools != nil {
		home = pools.Home()
	}
	for i := range ms {
		if u, ok := usages[ms[i].ChannelID]; ok {
			out[i].UsedQuota = u.quota
			if home != nil && home.QuotaPerUnit > 0 {
				out[i].UsedDollar = float64(u.quota) / home.QuotaPerUnit
			}
		}
	}
}

// LiveUsageTotal sums the live used quota of the channels of ms — the
// reconciliation pages' 消耗 — answering false when any of them has none, so
// the caller falls back to the snapshot columns whole.
func LiveUsageTotal(ctx context.Context, pools *connection.Pools, ms []Mapping) (int64, bool) {
	usages := liveUsages(ctx, pools, ms)
	if len(usages) == 0 {
		return 0, false
	}
	var total int64
	for _, m := range ms {
		u, ok := usages[m.ChannelID]
		if !ok {
			return 0, false
		}
		total += u.quota
	}
	return total, true
}

// LiveUsageOf is LiveUsageTotal for one owner's channels, soft-deleted ones
// included — the reconciliation pages' 消耗: a deleted channel's usage still
// happened and still owes, so dropping it would quietly shrink the bill
// ( deleting a channel must never write off what it consumed ). Lean: the
// supplier list calls this once per row, and the live sums need only the
// placements' routing columns — not each channel's fat Spec. ok=false to
// fall back to the snapshot columns whole.
func LiveUsageOf(ctx context.Context, orm *gorm.DB, pools *connection.Pools, ownerUserID int64) (int64, bool) {
	ms, err := Mappings(ctx, orm, Filter{UserID: ownerUserID, IncludeDeleted: true, Lean: true})
	if err != nil {
		logf("usage of owner %d: %v", ownerUserID, err)
		return 0, false
	}
	return LiveUsageTotal(ctx, pools, ms)
}

// usageSummary sums the used quota of every channel of ms — the channels
// page's 消耗汇总, the settlement figure for the current filter. The 口径 is
// LiveUsageTotal's: all live, else the snapshot columns whole, never a mix
// that would undercount. An empty set is 0 live (an empty filter is not a
// degraded log store).
func usageSummary(ctx context.Context, pools *connection.Pools, ms []Mapping) (quota int64, live bool) {
	if len(ms) == 0 {
		return 0, true
	}
	if total, live := LiveUsageTotal(ctx, pools, ms); live {
		return total, true
	}
	var sum float64
	for _, m := range ms {
		if m.CachedUsedQuota != nil {
			sum += *m.CachedUsedQuota
		}
	}
	return int64(math.Round(sum)), false
}

// UpstreamErr turns a failed new-api call into a 502. new-api's own refusal,
// from which the client has hidden any quoted key, is passed on so the user
// sees why. Any other failure names new-api's internal address, and this text
// reaches users and the audit log they read, so the full error goes to the
// server log only.
func UpstreamErr(err error) error {
	var rej *newapi.Rejected
	if errors.As(err, &rej) {
		return errf(http.StatusBadGateway, "%s", rej.Message)
	}
	log.Printf("new-api call failed: %v", err)
	if strings.Contains(err.Error(), ": HTTP 429:") {
		return errf(http.StatusBadGateway, "new-api 限流，请约 3 分钟后再试")
	}
	return errf(http.StatusBadGateway, "new-api 暂时不可用")
}

var _ = strconv.Itoa
var _ = sync.WaitGroup{}
var _ = gorm.ErrRecordNotFound

// CachedRow is the row a placement was last read with, exported for the push
// worker's own reads: nil if new-api no longer had it, errNotRead before the
// first read.
func CachedRow(p Placement) (*newapi.Channel, error) { return cached(p) }

// ErrNotRead says the push worker has not read the placement's row yet.
var ErrNotRead = errNotRead

// Recache is recache for the push worker: after a write that went through a
// pool, keep that placement's cached row and the channel's snapshot columns
// in step.
func Recache(ctx context.Context, orm *gorm.DB, pool *connection.Pool, newapiID int, c newapi.Channel, edit func(*newapi.Channel), snapshotFor int) {
	recache(ctx, orm, pool, newapiID, c, edit, snapshotFor)
}

// ParseSpec is parseSpec for the push worker.
func ParseSpec(raw json.RawMessage) Spec { return parseSpec(raw) }

// RowsOf is rows for the push worker's snapshot pass.
func RowsOf(ms []Mapping, pools *connection.Pools) (map[PoolChannel]newapi.Channel, map[PoolChannel]bool) {
	return rows(ms, pools)
}

// ResolveOf is resolve for the push worker's snapshot pass.
func ResolveOf(m Mapping, found map[PoolChannel]newapi.Channel, down map[PoolChannel]bool, pools *connection.Pools) target {
	return resolve(m, found, down, pools)
}

// MergedOf is merged for the push worker's snapshot pass: the second return
// says whether any pool had the channel.
func MergedOf(pools *connection.Pools, t target) (newapi.Channel, bool) { return merged(pools, t) }
