package channels

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"sync"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/newapi"
)

// syncedLogSpan is how far back the synced logs go (the store's retention).
const syncedLogSpan = 30 * 86400

// DegradedPool is a pool an answer left out, and why (a fixed text).
type DegradedPool struct {
	PoolID int64  `json:"pool_id"`
	Name   string `json:"name,omitempty"`
	Reason string `json:"reason"`
}

// RetentionNotice says which pools had nothing before Since.
type RetentionNotice struct {
	Since   int64   `json:"since"`
	PoolIDs []int64 `json:"pool_ids"`
}

// Notices go next to the rows of an answer: the pools left out of it, and
// those with nothing before since. A supplier's copy says only that a pool is
// unavailable, never why (their reason can name an address).
type Notices struct {
	Degraded  []DegradedPool   `json:"degraded,omitempty"`
	Retention *RetentionNotice `json:"retention,omitempty"`
}

// poolQuery is the part of a log query one pool answers: the filter with that
// pool's own channel ids, and the factor turning its quota into the home
// pool's.
type poolQuery struct {
	pool   PoolRef
	f      newapi.Filter
	factor float64
}

// PoolRef is what the log side needs of a live pool.
type PoolRef struct {
	ID           int64
	Name         string
	Reason       string
	Logs         newapi.LogSource
	QuotaPerUnit float64
}

// logPlan is a log query cut into pools.
type logPlan struct {
	qs     []poolQuery
	index  map[PoolChannel]int // a pool's new-api channel -> its local id
	names  map[int]string      // local id -> name
	owners map[int]string      // local id -> 归属 (owner username, admin view only)
	mu     sync.Mutex
	Notices
	supplier bool
}

func (q *logPlan) degrade(p PoolRef, reason string) {
	if q.supplier {
		reason = "号池暂时不可用"
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.Degraded = append(q.Degraded, DegradedPool{p.ID, p.Name, reason})
}

// local is the local id of a pool's new-api channel, 0 for one that is not
// ours: its id there is someone else's and must not pass for one of ours.
func (q *logPlan) local(poolID int64, id int) int {
	return q.index[PoolChannel{PoolID: poolID, NewAPIID: id}]
}

// PlacementIndex maps the new-api channels of ms to their local ids.
func PlacementIndex(ms []Mapping) map[PoolChannel]int {
	out := map[PoolChannel]int{}
	for _, m := range ms {
		for _, p := range m.Placements {
			if p.State == "created" {
				out[PoolChannel{p.PoolID, p.NewAPIID}] = m.ChannelID
			}
		}
	}
	return out
}

// poolRefs is the live set in the shape the log side takes.
func poolRefs() []PoolRef {
	pools := runtime.Pools()
	if pools == nil {
		return nil
	}
	list := pools.List()
	out := make([]PoolRef, len(list))
	for i, p := range list {
		out[i] = PoolRef{ID: p.ID, Name: p.Name, Reason: p.Reason, Logs: p.Logs, QuotaPerUnit: p.QuotaPerUnit}
	}
	return out
}

func homeQuotaPerUnit() float64 {
	if pools := runtime.Pools(); pools != nil {
		if home := pools.Home(); home != nil {
			return home.QuotaPerUnit
		}
	}
	return 0
}

// split cuts f, whose channel ids are local, into a query per pool, or for
// poolID > 0 into that pool's alone. Only the open log pages (allChannels)
// asking for no channel in particular take a pool whole; any other query
// takes only the new-api ids its channels have there, never an id as it came.
func split(ctx context.Context, orm *gorm.DB, f newapi.Filter, ms []Mapping, only int64, supplier bool) (*logPlan, error) {
	if only != 0 {
		found := false
		for _, p := range poolRefs() {
			if p.ID == only {
				found = true
				break
			}
		}
		if !found || (supplier && len(InPool(ms, only)) == 0) {
			return nil, errf(http.StatusBadRequest, "号池不存在")
		}
	}
	q := &logPlan{index: PlacementIndex(ms), names: make(map[int]string, len(ms)),
		owners: make(map[int]string, len(ms)), supplier: supplier}
	asked := make(map[int]bool, len(f.ChannelIDs))
	for _, id := range f.ChannelIDs {
		asked[id] = true
	}
	for _, m := range ms {
		q.names[m.ChannelID] = m.Name
		// 归属 as the channel pages show it: the supplier, else the admin who
		// self-onboarded
		q.owners[m.ChannelID] = m.OwnerUsername
		if q.owners[m.ChannelID] == "" {
			q.owners[m.ChannelID] = m.AdminUsername
		}
	}
	home := homeQuotaPerUnit()
	for _, p := range poolRefs() {
		if only != 0 && p.ID != only {
			continue
		}
		var ids []int
		for _, m := range ms {
			if asked[m.ChannelID] {
				ids = append(ids, InPool([]Mapping{m}, p.ID)...)
			}
		}
		pf, ok := f.ForPool(ids)
		if !ok {
			continue
		}
		switch {
		case p.Reason != "":
			q.degrade(p, p.Reason)
		case p.Logs == nil:
			q.degrade(p, "号池没有可读取的日志")
		case home <= 0 || p.QuotaPerUnit <= 0:
			q.degrade(p, "号池的额度单位未知")
		default:
			q.qs = append(q.qs, poolQuery{p, pf, home / p.QuotaPerUnit})
		}
	}
	if now := time.Now().Unix(); len(q.qs) > 0 && f.Start < now-syncedLogSpan {
		var ids []int64
		for _, pq := range q.qs {
			ids = append(ids, pq.pool.ID)
		}
		q.Retention = &RetentionNotice{now - syncedLogSpan, ids}
	}
	return q, nil
}

// ask runs fn on every pool of q at once and returns the answers of those
// that gave one; the others become notices.
// ask runs fn on every pool of q at once and returns the answers of those
// that gave one; the others become notices. Each pool gets its own deadline:
// one slow store (a big aggregation, a Mongo hiccup) degrades that pool
// instead of hanging the whole response on wg.Wait.
func ask[T any](ctx context.Context, q *logPlan, fn func(context.Context, poolQuery) (T, error)) []T {
	var wg sync.WaitGroup
	out := make([]T, len(q.qs))
	errs := make([]error, len(q.qs))
	for i, pq := range q.qs {
		wg.Go(func() {
			pctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			defer cancel()
			out[i], errs[i] = fn(pctx, pq)
		})
	}
	wg.Wait()
	var kept []T
	for i, err := range errs {
		if err != nil {
			log.Printf("logs of pool %d: %v", q.qs[i].pool.ID, err)
			q.degrade(q.qs[i].pool, "号池查询失败")
			continue
		}
		kept = append(kept, out[i])
	}
	return kept
}

// LogScope is the channel set a log query runs over: the caller's own, or
// every channel's for the nasub:logs:scopeAll permission (design doc §4.4,
// B4). A supplier without it sees only their channels; an admin's own chain
// comes from the scope resolver; allData sees everything. An explicit
// ?user_id= (the 号商 filter) narrows any of these: it only ever shrinks the
// scope, so it is honoured for allData callers too.
//
// Soft-deleted channels are in (IncludeDeleted): their logs are the
// reconciliation evidence — usage that still owes — so the log pages, the
// stat strips and the CSV all stay on the same 口径 the settlement figures
// read (a deleted channel must not vanish from its own bill).
func LogScope(ctx context.Context, orm *gorm.DB, c Caller, scopeAll bool, userID int64) ([]Mapping, error) {
	// Lean everywhere on the log path: the scope feeds identity and routing
	// only (IDs/InPool/names), never the fat spec/state_json payloads.
	if c.Supplier && !scopeAll {
		return Mappings(ctx, orm, Filter{UserID: c.UserID, Lean: true, IncludeDeleted: true})
	}
	if scopeAll {
		if userID == 0 {
			// The all-channels snapshot is a full-table read per log/stat
			// request otherwise; served from a short-lived cache instead.
			// Downstream consumers treat the slice read-only, and a refresh
			// swaps the whole slice — no one mutates the shared one.
			logScopeCache.Lock()
			if time.Since(logScopeCache.at) < logScopeTTL {
				ms := logScopeCache.all
				logScopeCache.Unlock()
				return ms, nil
			}
			logScopeCache.Unlock()
			ms, err := Mappings(ctx, orm, Filter{Lean: true, IncludeDeleted: true})
			if err != nil {
				return nil, err
			}
			logScopeCache.Lock()
			logScopeCache.all, logScopeCache.at = ms, time.Now()
			logScopeCache.Unlock()
			return ms, nil
		}
		// An explicit user filter is per-admin interactive use: not cached.
		return Mappings(ctx, orm, Filter{UserID: userID, Lean: true, IncludeDeleted: true})
	}
	f := c.scope()
	f.Lean = true
	f.IncludeDeleted = true
	if userID > 0 {
		f = Filter{UserID: userID, Lean: true, IncludeDeleted: true}
	}
	return Mappings(ctx, orm, f)
}

// logScopeCache backs LogScope's scopeAll snapshot.
var logScopeCache = struct {
	sync.Mutex
	at  time.Time
	all []Mapping
}{}

const logScopeTTL = 60 * time.Second

// LogsPage is one page of merged logs, with the strip and the notices.
type LogsPage struct {
	Logs    []newapi.Log   `json:"logs"`
	Total   int64          `json:"total"`
	Stat    newapi.LogStat `json:"stat"`
	Notices Notices        `json:"notices,omitempty"`
	Names   map[int]string `json:"channel_names,omitempty"`
	// Owners maps a local channel id to its 归属 (owner); admins only, as the
	// end-user columns are.
	Owners map[int]string `json:"owners,omitempty"`
}

// Logs answers one page of the merged logs of the scope's channels.
func Logs(ctx context.Context, orm *gorm.DB, c Caller, scopeAll bool, f newapi.Filter, ms []Mapping, only int64) (*LogsPage, error) {
	if err := f.Restrict(IDs(ms)); err != nil {
		return nil, errf(http.StatusNotFound, "渠道不存在")
	}
	if !c.Supplier || !scopeAll {
		f.DropEndUserSearch()
	}
	if c.Supplier {
		f.DropEndUserSearch() // double for clarity: never searchable by end user
	}
	q, err := split(ctx, orm, f, ms, only, c.Supplier)
	if err != nil {
		return nil, err
	}
	type pageRes struct {
		logs []newapi.Log
		total int64
	}
	pages := ask(ctx, q, func(ctx context.Context, pq poolQuery) (pageRes, error) {
		logs, total, err := pq.pool.Logs.Logs(ctx, pq.f, c.Supplier)
		return pageRes{logs, total}, err
	})
	parts := make([][]newapi.Log, 0, len(pages))
	for _, pg := range pages {
		parts = append(parts, pg.logs)
	}
	usage := ask(ctx, q, func(ctx context.Context, pq poolQuery) (newapi.Usage, error) {
		u, err := pq.pool.Logs.Usage(ctx, pq.f)
		// the strip's quota in the home pool's unit too -- one unit for the
		// whole answer, the same normalization the rows below get
		u.Quota = int64(float64(u.Quota) * pq.factor)
		return u, err
	})
	home := homeQuotaPerUnit()
	out := &LogsPage{Stat: newapi.SumUsage(usage, time.Now().Unix()), Notices: q.Notices, Names: q.names}
	if home > 0 {
		out.Stat.QuotaUSD = float64(out.Stat.Quota) / home
	}
	if !c.Supplier {
		out.Owners = q.owners
	}
	var total int64
	for _, pg := range pages {
		total += pg.total
	}
	out.Total = total
	out.Logs = newapi.MergeLogs(parts, f.Offset(), f.PageSize)
	full := !c.Supplier
	for i := range out.Logs {
		l := &out.Logs[i]
		l.PoolID = poolIDOfLocal(q, l.ChannelID, l.PoolID)
		l.ChannelID = q.local(l.PoolID, l.ChannelID)
		l.PoolName = poolName(q, l.PoolID)
		// the row's channel in this system's terms: the local id with the
		// mapping's name when the pool's copy of the row did not carry one
		if l.ChannelName == "" {
			l.ChannelName = q.names[l.ChannelID]
		}
		if !full {
			l.UserID, l.Username, l.TokenID, l.IP = 0, "", 0, ""
			if l.TokenName != newapi.TestTokenName {
				l.TokenName = ""
			}
		}
		// quota in the home pool's unit, what the page shows money in
		if fct := factorOf(q, l.PoolID); fct != 1 {
			l.Quota = int64(float64(l.Quota) * fct)
		}
		// and that money in dollars: a field named Usd really divides here
		if home > 0 {
			l.QuotaUSD = float64(l.Quota) / home
		}
	}
	if out.Logs == nil {
		out.Logs = []newapi.Log{}
	}
	return out, nil
}

// poolIDOfLocal keeps PoolID set on each row (the reader already set it).
func poolIDOfLocal(q *logPlan, channelID int, poolID int64) int64 { return poolID }

func poolName(q *logPlan, poolID int64) string {
	for _, pq := range q.qs {
		if pq.pool.ID == poolID {
			return pq.pool.Name
		}
	}
	return ""
}

func factorOf(q *logPlan, poolID int64) float64 {
	for _, pq := range q.qs {
		if pq.pool.ID == poolID {
			return pq.factor
		}
	}
	return 1
}

// Groups lists the groups the scope's channels serve, from the pools' cached
// group lists.
func Groups(ctx context.Context, ms []Mapping) []string {
	pools := runtime.Pools()
	if pools == nil {
		return []string{}
	}
	ours := map[int64]bool{}
	for _, m := range ms {
		for _, p := range m.Placements {
			if p.State == "created" {
				ours[p.PoolID] = true
			}
		}
	}
	var lists []string
	for _, p := range poolRefs() {
		if ours[p.ID] {
			// the cached group list lives on the pool's sync row
			if gs := cachedGroups(p.ID); len(gs) > 0 {
				lists = append(lists, joinGroups(gs))
			}
		}
	}
	return newapi.Groups(lists...)
}

func joinGroups(gs []string) string {
	out := ""
	for i, g := range gs {
		if i > 0 {
			out += ","
		}
		out += g
	}
	return out
}

// cachedGroups reads the pool's cached group list (nil if never read).
func cachedGroups(poolID int64) []string {
	var raw []byte
	if err := runtime.Orm().Raw("SELECT `groups` FROM nasub_pool_sync WHERE pool_id = ? AND channels_at > 0", poolID).Scan(&raw).Error; err != nil || len(raw) == 0 {
		return nil
	}
	var out []string
	if err := jsonUnmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}

// Stats answers the hour-by-model rows of the scope's channels, merged.
func Stats(ctx context.Context, c Caller, scopeAll bool, f newapi.Filter, ms []Mapping) ([]newapi.StatRow, Notices, error) {
	if err := f.Restrict(IDs(ms)); err != nil {
		return nil, Notices{}, errf(http.StatusNotFound, "渠道不存在")
	}
	q, err := split(context.Background(), runtime.Orm(), f, ms, 0, c.Supplier)
	if err != nil {
		return nil, Notices{}, err
	}
	parts := ask(context.Background(), q, func(ctx context.Context, pq poolQuery) ([]newapi.StatRow, error) {
		return pq.pool.Logs.Stats(ctx, pq.f)
	})
	for _, rows := range parts {
		for i := range rows {
			poolID := poolIDOfRows(q, rows[i])
			rows[i].ChannelID = q.local(poolID, rows[i].ChannelID)
			// quota in the home pool's unit, what the log rows and the strip
			// show money in; a pool answering in its own unit skews the sum
			if fct := factorOf(q, poolID); fct != 1 {
				rows[i].Quota = int64(float64(rows[i].Quota) * fct)
			}
		}
	}
	return newapi.MergeStats(parts), q.Notices, nil
}

// ChannelUsage answers each local channel's used quota over f's window, the
// statement's per-channel breakdown. The same split / factor / local-id
// translation Stats does, over the log store's per-channel aggregation;
// quota comes home-unit, the caller turns it into dollars. Channels of ms
// that used nothing in the window are simply absent from the answer.
func ChannelUsage(ctx context.Context, f newapi.Filter, ms []Mapping) (map[int]int64, Notices, error) {
	if err := f.Restrict(IDs(ms)); err != nil {
		return nil, Notices{}, errf(http.StatusNotFound, "渠道不存在")
	}
	q, err := split(ctx, runtime.Orm(), f, ms, 0, false)
	if err != nil {
		return nil, Notices{}, err
	}
	parts := ask(ctx, q, func(ctx context.Context, pq poolQuery) ([]newapi.StatRow, error) {
		return pq.pool.Logs.ChannelStats(ctx, pq.f)
	})
	out := make(map[int]int64)
	for _, rows := range parts {
		for _, r := range rows {
			poolID := poolIDOfRows(q, r)
			local := q.local(poolID, r.ChannelID)
			if local == 0 {
				continue // someone else's channel id in a shared pool
			}
			quota := r.Quota
			if fct := factorOf(q, poolID); fct != 1 {
				quota = int64(float64(quota) * fct)
			}
			out[local] += quota
		}
	}
	return out, q.Notices, nil
}

func poolIDOfRows(q *logPlan, r newapi.StatRow) int64 {
	// StatRows carry no pool: merged by hour they were per pool already, the
	// channel id translated below by whichever pool holds it first.
	for _, pq := range q.qs {
		if q.index[PoolChannel{pq.pool.ID, r.ChannelID}] != 0 {
			return pq.pool.ID
		}
	}
	if len(q.qs) > 0 {
		return q.qs[0].pool.ID
	}
	return 0
}

// Export streams the scope's logs as CSV rows to fn (log.export audited by the
// handler). Rows are localized the way the page's are -- pool name, the local
// channel id, the mapping's channel name and the home quota unit -- so the CSV
// says the same things the page does.
func Export(ctx context.Context, c Caller, f newapi.Filter, ms []Mapping, fn func(newapi.Log) error) error {
	if err := f.Restrict(IDs(ms)); err != nil {
		return errf(http.StatusNotFound, "渠道不存在")
	}
	if c.Supplier {
		f.DropEndUserSearch()
	}
	q, err := split(ctx, runtime.Orm(), f, ms, 0, c.Supplier)
	if err != nil {
		return err
	}
	var exports []func(func(newapi.Log) error) error
	home := homeQuotaPerUnit()
	for _, pq := range q.qs {
		pq := pq
		exports = append(exports, func(sink func(newapi.Log) error) error {
			return pq.pool.Logs.ExportLogs(ctx, pq.f, !c.Supplier, sink)
		})
	}
	return newapi.MergeExport(exports, func(l newapi.Log) error {
		l.PoolName = poolName(q, l.PoolID)
		l.ChannelID = q.local(l.PoolID, l.ChannelID)
		if l.ChannelName == "" {
			l.ChannelName = q.names[l.ChannelID]
		}
		// quota in the home pool's unit, what the page shows money in
		if fct := factorOf(q, l.PoolID); fct != 1 {
			l.Quota = int64(float64(l.Quota) * fct)
		}
		if home > 0 {
			l.QuotaUSD = float64(l.Quota) / home
		}
		return fn(l)
	})
}

var _ = strconv.Itoa

func jsonUnmarshal(raw []byte, out any) error { return json.Unmarshal(raw, out) }
