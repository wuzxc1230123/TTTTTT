// Package board builds the platform board's data package (首页数据看板).
//
// The division of labor is the module's high-concurrency story: the worker's
// single writer fetches every live pool once per round and stores the whole
// aggregated package as one cached row; the read API serves that row and
// never talks to a pool. Readers can stampede as much as they like — the
// pools see at most two calls per pool per round (SiteStat and QuotaData),
// whatever the page count, and a quiet pool one: the usage series is read
// again only when the site's stat fingerprint moved or an hour boundary
// rolled. The row is rewritten (and its version bumped) only when the
// package's content actually changed — a quiet board costs a heartbeat
// UPDATE, not a fat payload rewrite, and readers polling with the version
// get {unchanged: true} instead of the re-download an always-restamped
// version forced. The heartbeat (the row's updated_at, touched every round)
// is what tells a quiet-but-alive writer from a dead one.
package board

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/funds"
	"go-admin/app/nasub/service/newapi"
)

// WindowHours is how far back the metric cards read (近 24 小时, the
// reference board's reading). ChartHours is how far back the hourly chart
// series reaches — the page offers 近 24/36/48 小时 views over it, and the
// cards still sum only the 24h slice. WindowDays is how far back the daily
// chart reaches — new-api's dashboard spans 29 days at day granularity, so
// one round fetches that whole window and slices all three series out of it.
const (
	WindowHours = 24
	ChartHours  = 48
	WindowDays  = 29
)

// topModels caps the per-site series: the Top-N models by quota stay named,
// everything else folds into 其他, so a site with hundreds of models cannot
// bloat the package (and the page's legend) unbounded.
const topModels = 20

// otherModel is the fold-label for models beyond the Top-N.
const otherModel = "其他"

// ModelHour is one hour×model slice of a site's usage: the chart's stacked
// unit. QuotaUsd converts the site's quota via its quota_per_unit.
type ModelHour struct {
	Hour     int64   `json:"hour"` // Unix seconds of the bucket's start
	Model    string  `json:"model"`
	Count    int64   `json:"count"`
	Tokens   int64   `json:"tokens"`
	QuotaUsd float64 `json:"quota_usd"`
}

// SiteBoard is one pool's board slice: the cards' numbers (24h sums, live
// rpm/tpm), the placement count the site currently runs, the 24h hourly
// series and the 29-day calendar-day series (the page buckets weeks out of
// it). A pool that missed its fetch keeps its last numbers with Stale set
// and Up cleared, so the page shows age instead of silently dropping a site.
type SiteBoard struct {
	PoolID         int64       `json:"pool_id"`
	Name           string      `json:"name"`
	Up             bool        `json:"up"`
	Stale          bool        `json:"stale"`
	Requests       int64       `json:"requests"` // 24h, from the site's quota_data
	Tokens         int64       `json:"tokens"`   // 24h, ditto
	QuotaUsd       float64     `json:"quota_usd"`
	Rpm            int64       `json:"rpm"` // the site's own live rate (/api/log/stat)
	Tpm            int64       `json:"tpm"`
	OnlineAccounts int         `json:"online_accounts"`
	Series         []ModelHour `json:"series"` // ChartHours, hour buckets
	Daily          []ModelHour `json:"daily"`  // 29d, local calendar-day buckets
}

// Totals sums the up sites: the 所有站点 view's cards without re-adding on
// the page (and the sanity baseline for a per-site view).
type Totals struct {
	Requests       int64   `json:"requests"`
	Tokens         int64   `json:"tokens"`
	QuotaUsd       float64 `json:"quota_usd"`
	Rpm            int64   `json:"rpm"`
	Tpm            int64   `json:"tpm"`
	OnlineAccounts int     `json:"online_accounts"`
}

// TotalsOf sums the sites that are up and not stale — the 所有站点 cards of
// whatever set of sites a view holds. The worker's package totals and a
// supplier's narrowed view (View) both come out of here, so they add up the
// same way: order of sites is the order of the additions.
func TotalsOf(sites []SiteBoard) Totals {
	var t Totals
	for _, s := range sites {
		if !s.Up || s.Stale {
			continue
		}
		t.Requests += s.Requests
		t.Tokens += s.Tokens
		t.QuotaUsd += s.QuotaUsd
		t.Rpm += s.Rpm
		t.Tpm += s.Tpm
		t.OnlineAccounts += s.OnlineAccounts
	}
	t.QuotaUsd = roundUsd(t.QuotaUsd)
	return t
}

// Package is the whole cached board: one JSON the worker writes and the read
// API serves as-is. GeneratedAt is the freshness stamp the front end polls
// with (its version parameter).
type Package struct {
	GeneratedAt int64 `json:"generated_at"`
	// WindowHours is how far back the hourly series reaches (ChartHours) —
	// the page clips its 近 24/36/48 小时 views to at most this.
	WindowHours int         `json:"window_hours"`
	Sites       []SiteBoard `json:"sites"`
	Totals      Totals      `json:"totals"`
}

// fetchConcurrency bounds one round's in-flight pools; every pool gets
// perSiteTimeout for both of its calls combined.
const (
	fetchConcurrency = 4
	perSiteTimeout   = 10 * time.Second
)

// FetchState carries what one round needs from the previous ones to decide
// whether a pool's usage series must be read again: that pool's last SiteStat
// answer — the site's change fingerprint, which any spend, request or token
// in the card window moves (old traffic aging out of the window moves it
// too) — and the hour floor of its last usage read, the series' slice
// boundaries moving on the hour (midnight included). The zero state reads
// everything, which is also what a restart wants. Guarded by a mutex: a
// round fetches its pools concurrently.
type FetchState struct {
	mu   sync.Mutex
	stat map[int64]statTriple
	hour map[int64]int64

	// Take hands out the context for one upstream call of poolID and answers
	// whether the caller's budget lets it go; Note receives the outcome of
	// every call that went (a rate limit cools the slot it left on). The
	// writer wires both to the shared read budget — the board is one more of
	// its sources, and one site is asked twice a round. Both optional: a
	// round without them calls freely.
	Take func(ctx context.Context, poolID int64) (context.Context, bool)
	Note func(poolID int64, err error)
}

// errBoardBudget is what a call answers that the budget did not let go.
var errBoardBudget = errors.New("no read budget left this round")

// budgeted answers whether poolID may make one more upstream call, with the
// context to make it in.
func (f *FetchState) budgeted(ctx context.Context, poolID int64) (context.Context, bool) {
	if f == nil || f.Take == nil {
		return ctx, true
	}
	return f.Take(ctx, poolID)
}

// noted reports the outcome of one upstream call of poolID (err nil = it
// answered).
func (f *FetchState) noted(poolID int64, err error) {
	if f != nil && f.Note != nil {
		f.Note(poolID, err)
	}
}

// statTriple is a pool's SiteStat answer as a fingerprint: the card window's
// quota sum plus the live rates as ints. A consume log cannot move less than
// one of the three — a request with neither quota nor tokens is a failure,
// and failures are not consume logs (type 2).
type statTriple struct {
	Quota, Rpm, Tpm int64
}

// reuse notes this round's stat answer for poolID and answers whether the
// usage series may be carried from the previous read: the fingerprint has
// not moved and the hour floor (every slice boundary) is the same one the
// series was read under.
func (f *FetchState) reuse(poolID int64, t statTriple, hour int64) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.stat == nil {
		f.stat, f.hour = map[int64]statTriple{}, map[int64]int64{}
	}
	same := f.stat[poolID] == t && f.hour[poolID] == hour
	f.stat[poolID] = t
	return same
}

// fetched records that poolID's usage series was read under hour.
func (f *FetchState) fetched(poolID, hour int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.hour == nil {
		f.hour = map[int64]int64{}
	}
	f.hour[poolID] = hour
}

// RoundWith carries the writer's FetchState across rounds: with it
// a pool whose stat fingerprint did not move since its last usage read, in
// the same hour, keeps that read's series and card sums — exactly what a
// fresh /api/data/ call would compute, at none of its cost. The returned
// package carries no stamp: the writer versions and stores it only when its
// content moved (SameContent), so GeneratedAt stays what it names — the
// moment the data last changed.
func RoundWith(ctx context.Context, orm *gorm.DB, live []*connection.Pool, prev *Package, fs *FetchState) *Package {
	// Sites 非空切片起步：空轮次也要下发 [] 而不是 null（前端契约）。
	pkg := &Package{WindowHours: ChartHours, Sites: []SiteBoard{}}
	online := onlineAccounts(ctx, orm)

	// 卡片看近 24 小时，小时序列铺到近 48 小时（页面的 24/36/48 小时档）；
	// 一次调用抓满 29 天（new-api 看板的周粒度跨度），小时/天序列从同一份
	// 数据里本地聚出——站点侧每轮仍只有一个 /api/data/ 请求。
	now := time.Now()
	hourFloor := now.Truncate(time.Hour).Unix()
	chartHourStart := now.Add(-ChartHours * time.Hour).Truncate(time.Hour)
	cardHourStart := now.Add(-WindowHours * time.Hour).Truncate(time.Hour)
	dayStart := midnight(now.AddDate(0, 0, -(WindowDays - 1)))
	end := now.Unix()

	// Keep the previous row of every pool this round cannot fetch.
	var prevByID map[int64]SiteBoard
	if prev != nil {
		prevByID = make(map[int64]SiteBoard, len(prev.Sites))
		for _, s := range prev.Sites {
			prevByID[s.PoolID] = s
		}
	}

	results := make([]SiteBoard, len(live))
	var wg sync.WaitGroup
	sem := make(chan struct{}, fetchConcurrency)
	for i, p := range live {
		if p.Reason != "" || p.API == nil {
			results[i] = staleSite(p, prevByID[p.ID])
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, p *connection.Pool) {
			defer wg.Done()
			defer func() { <-sem }()
			results[i] = fetchSite(ctx, p, prevByID[p.ID], online[p.ID], cardHourStart, chartHourStart, dayStart, end, hourFloor, fs)
		}(i, p)
	}
	wg.Wait()

	for _, s := range results {
		pkg.Sites = append(pkg.Sites, s)
	}
	// Summed in fetch order (before the sort), as the totals always were.
	pkg.Totals = TotalsOf(results)
	sort.Slice(pkg.Sites, func(i, j int) bool { return pkg.Sites[i].PoolID < pkg.Sites[j].PoolID })
	return pkg
}

// fetchSite reads one live pool: its live rates (SiteStat) and its usage
// series (QuotaData over the whole 29-day window), merged into a SiteBoard.
// cardStart/chartStart slice that window into the hourly series the page
// charts (chartStart, the 48h reach) and the 24h sums the cards read
// (cardStart); dayStart bounds the calendar-day series. A failed call
// degrades its own slice — the rates alone still fill the cards, the series
// alone still fills the chart — and only a pool refusing both ends up stale.
//
// The usage read is the event-driven half: when this round's stat answer
// matches the one the series was last read under, in the same hour (so every
// slice boundary is unchanged), the previous row's series and card sums are
// exactly what a fresh read would compute — a quiet pool costs the one stat
// call, not the 29-day aggregation. The live gauges stay live: rpm/tpm come
// from this round's stat either way.
func fetchSite(ctx context.Context, p *connection.Pool, prev SiteBoard, online int, cardStart, chartStart, dayStart time.Time, end int64, hourFloor int64, fs *FetchState) SiteBoard {
	unit := p.QuotaPerUnit
	s := SiteBoard{
		PoolID: p.ID, Name: p.Name, Up: true,
		OnlineAccounts: online,
	}
	fctx, cancel := context.WithTimeout(ctx, perSiteTimeout)
	defer cancel()

	statOK := false
	var triple statTriple
	if cctx, ok := fs.budgeted(fctx, p.ID); ok {
		stat, err := p.API.SiteStat(cctx, newapi.LogQuery{Start: cardStart.Unix(), End: end})
		fs.noted(p.ID, err)
		if err == nil {
			statOK = true
			triple = statTriple{stat.Quota, int64(stat.Rpm), int64(stat.Tpm)}
			s.Rpm, s.Tpm = triple.Rpm, triple.Tpm
			if unit > 0 {
				s.QuotaUsd = roundUsd(float64(stat.Quota) / unit)
			}
		} else if ctx.Err() == nil {
			log.Printf("board round: site stat of pool %d: %v", p.ID, err)
		}
	} else if ctx.Err() == nil {
		log.Printf("board round: site stat of pool %d: %v", p.ID, errBoardBudget)
	}

	// The carry needs a previous row of this pool and a fingerprint+hour
	// match; "the previous row has data" is deliberately NOT required — an
	// idle site's empty series is exactly what a fresh read would return, and
	// a previously failed read leaves the hour stale, which reuse already
	// refuses. (hasBoardData here re-fetched a quiet no-history site every
	// round — found on the real rig.)
	if statOK && fs != nil && fs.reuse(p.ID, triple, hourFloor) && prev.PoolID == p.ID {
		kept := prev
		kept.Name, kept.Up, kept.Stale, kept.OnlineAccounts = p.Name, true, false, online
		kept.Rpm, kept.Tpm = triple.Rpm, triple.Tpm
		return kept
	}

	var rows []newapi.QuotaDataRow
	var err error
	if cctx, ok := fs.budgeted(fctx, p.ID); ok {
		rows, err = p.API.QuotaData(cctx, dayStart.Unix(), end)
		fs.noted(p.ID, err)
	} else {
		err = errBoardBudget
	}
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("board round: usage series of pool %d: %v", p.ID, err)
		}
		if !statOK {
			// Neither call answered: keep the previous numbers, marked stale,
			// so the page ages the site instead of zeroing it.
			if prev.PoolID == p.ID && hasBoardData(prev) {
				kept := prev
				kept.Up, kept.Stale, kept.OnlineAccounts = false, true, online
				return kept
			}
			s.Up, s.Stale = false, true
		}
		return s
	}
	if fs != nil {
		fs.fetched(p.ID, hourFloor)
	}

	// The quota_data slice owns the cards when it answers: it has the true
	// request/token sums, and its quota sum is the same numbers the chart
	// stacks (log/stat's is the fallback).
	hourly, daily := splitUsage(rows, unit, chartStart, cardStart)
	s.Requests, s.Tokens, s.QuotaUsd = 0, 0, 0
	for _, m := range hourly {
		if m.Hour < cardStart.Unix() {
			continue // 卡片只算近 24 小时切片
		}
		s.Requests += m.Count
		s.Tokens += m.Tokens
		s.QuotaUsd += m.QuotaUsd
	}
	s.QuotaUsd = roundUsd(s.QuotaUsd)

	s.Series = capSeries(hourly)
	s.Daily = capSeries(daily)
	return s
}

// splitUsage buckets the site's hour×model rows two ways: hourly keeps the
// last ChartHours hours (the page's 24/36/48 小时 chart views), daily folds
// everything into local calendar days (dayStart's window bound is enforced
// by the fetch itself). QuotaUsd converts via the site's unit.
func splitUsage(rows []newapi.QuotaDataRow, unit float64, chartStart, cardStart time.Time) (hourly, daily []ModelHour) {
	chartFloor := chartStart.Unix()
	byHour := make(map[hourModel]*ModelHour)
	byDay := make(map[hourModel]*ModelHour)
	for _, r := range rows {
		usd := 0.0
		if unit > 0 {
			usd = float64(r.Quota) / unit
		}
		if r.CreatedAt >= chartFloor {
			key := hourModel{r.CreatedAt, r.ModelName}
			m, ok := byHour[key]
			if !ok {
				m = &ModelHour{Hour: r.CreatedAt, Model: r.ModelName}
				byHour[key] = m
			}
			m.Count += r.Count
			m.Tokens += r.TokenUsed
			m.QuotaUsd += usd
		}
		day := midnight(time.Unix(r.CreatedAt, 0))
		key := hourModel{day.Unix(), r.ModelName}
		m, ok := byDay[key]
		if !ok {
			m = &ModelHour{Hour: day.Unix(), Model: r.ModelName}
			byDay[key] = m
		}
		m.Count += r.Count
		m.Tokens += r.TokenUsed
		m.QuotaUsd += usd
	}
	for _, m := range byHour {
		hourly = append(hourly, *m)
	}
	for _, m := range byDay {
		daily = append(daily, *m)
	}
	return hourly, daily
}

// midnight answers the local calendar-day start of t — Truncate would count
// 24h blocks from the epoch, not from local midnight.
func midnight(t time.Time) time.Time {
	t = t.Local()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

// hourModel keys one usage row: a site's series is per bucket AND per model.
type hourModel struct {
	hour  int64
	model string
}

// capSeries folds the bucket×model rows, renaming every model outside the
// Top-N (by quota) to 其他; rows keep their buckets, sorted by bucket then
// model. Works for any bucket size — hours and days alike.
func capSeries(rows []ModelHour) []ModelHour {
	type total struct {
		name string
		usd  float64
	}
	totalsMap := make(map[string]float64)
	for _, m := range rows {
		totalsMap[m.Model] += m.QuotaUsd
	}
	totals := make([]total, 0, len(totalsMap))
	for name, usd := range totalsMap {
		totals = append(totals, total{name, usd})
	}
	// The Top-N cut needs a total order: models tie on quota all the time
	// (every $0-round ties at zero), and an unstable sort would fold a
	// different set of names round over round — flapping content that the
	// version guard then reports as change. Ties break by name.
	sort.Slice(totals, func(i, j int) bool {
		if totals[i].usd != totals[j].usd {
			return totals[i].usd > totals[j].usd
		}
		return totals[i].name < totals[j].name
	})
	keep := make(map[string]bool, topModels)
	for i, t := range totals {
		if i < topModels {
			keep[t.name] = true
		}
	}
	folded := make(map[hourModel]*ModelHour)
	for _, m := range rows {
		name := m.Model
		if !keep[name] {
			name = otherModel
		}
		key := hourModel{m.Hour, name}
		f := folded[key]
		if f == nil {
			f = &ModelHour{Hour: m.Hour, Model: name}
			folded[key] = f
		}
		f.Count += m.Count
		f.Tokens += m.Tokens
		f.QuotaUsd += m.QuotaUsd
	}
	out := make([]ModelHour, 0, len(folded))
	for _, f := range folded {
		f.QuotaUsd = roundUsd(f.QuotaUsd)
		out = append(out, *f)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Hour != out[j].Hour {
			return out[i].Hour < out[j].Hour
		}
		return out[i].Model < out[j].Model
	})
	return out
}

// hasBoardData reports the row carries anything worth aging on the page —
// cards numbers or either series.
func hasBoardData(s SiteBoard) bool {
	return s.Requests != 0 || s.Tokens != 0 || s.QuotaUsd != 0 ||
		len(s.Series) != 0 || len(s.Daily) != 0
}

// staleSite carries a down pool's previous row forward, flagged: the page
// shows it aged (last known values) rather than dropping the site silently.
func staleSite(p *connection.Pool, prev SiteBoard) SiteBoard {
	if prev.PoolID == p.ID {
		kept := prev
		kept.Name, kept.Up, kept.Stale = p.Name, false, true
		return kept
	}
	return SiteBoard{PoolID: p.ID, Name: p.Name, Stale: true}
}

// onlineAccounts counts, per pool, the placements standing on it whose
// channel's cached snapshot says enabled — the board's 在线账号, from local
// rows only.
func onlineAccounts(ctx context.Context, orm *gorm.DB) map[int64]int {
	out := make(map[int64]int)
	if orm == nil {
		return out
	}
	var rows []struct {
		PoolId int64
		N      int64
	}
	err := orm.WithContext(ctx).
		Table("nasub_channel_placement p").
		Select("p.pool_id AS pool_id, COUNT(*) AS n").
		Joins("JOIN nasub_channel c ON c.id = p.channel_id").
		Where("p.state = ? AND c.cached_status = ? AND p.deleted_at = 0 AND c.deleted_at = 0", models.PlacementCreated, 1).
		Group("p.pool_id").
		Scan(&rows).Error
	if err != nil {
		log.Printf("board round: online accounts: %v", err)
		return out
	}
	for _, r := range rows {
		out[r.PoolId] = int(r.N)
	}
	return out
}

// SameContent answers whether two packages carry the same board, stamps
// aside: sites and totals field for field. Round over round most of a
// package is idle (a quiet site's numbers move only as its windows age), and
// rewriting — and re-versioning, forcing every reader to re-download — what
// did not change is the write amplifier this guard removes. The stored
// floats round to 6 decimals on every path, so equal data compares equal
// regardless of accumulation order.
func SameContent(a, b *Package) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.WindowHours == b.WindowHours &&
		reflect.DeepEqual(a.Sites, b.Sites) && reflect.DeepEqual(a.Totals, b.Totals)
}

// View is the board as one supplier reads it (方案决策点 D2): only the sites
// in allowed — the ones their channels sit on — and Totals summed over those
// sites alone. The package's own Totals covers every site on the platform,
// which is not theirs to read; a site's own row keeps its site-wide numbers
// (the board has no per-supplier cut of a site's usage). allowed nil means
// the reader is not narrowed and gets the package as stored. The stored
// package is shared by every reader on a replica and is never modified.
func View(pkg *Package, allowed map[int64]struct{}) *Package {
	if pkg == nil || allowed == nil {
		return pkg
	}
	out := &Package{GeneratedAt: pkg.GeneratedAt, WindowHours: pkg.WindowHours, Sites: []SiteBoard{}}
	for _, s := range pkg.Sites {
		if _, ok := allowed[s.PoolID]; ok {
			out.Sites = append(out.Sites, s)
		}
	}
	out.Totals = TotalsOf(out.Sites)
	return out
}

// ScopeStamp names a set of sites: the pool ids sorted and comma-joined. The
// version a reader polls with (GeneratedAt) moves with the platform's
// content; a supplier's view also moves when their channels reach or leave a
// site, with the package standing still — so the reader echoes this back
// with the version and both have to match for an unchanged answer (Settled).
func ScopeStamp(allowed map[int64]struct{}) string {
	ids := make([]int64, 0, len(allowed))
	for id := range allowed {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.FormatInt(id, 10)
	}
	return strings.Join(parts, ",")
}

// Settled answers whether a reader already holds the board the server would
// send now: version must name the package's content stamp and haveScope the
// reader's site set (ScopeStamp; "" for a reader who is not narrowed).
func Settled(version, haveScope string, pkg *Package, scope string) bool {
	if pkg == nil {
		return false
	}
	v, err := strconv.ParseInt(version, 10, 64)
	return err == nil && v == pkg.GeneratedAt && haveScope == scope
}

// Save rewrites the single cached package row (id fixed at 1): the read API's
// whole source, on every replica. Update first, create on miss — a gorm Save
// with the PK set would write zero created_at over the UPDATE path and MySQL
// strict mode refuses it.
func Save(ctx context.Context, orm *gorm.DB, pkg *Package) error {
	raw, err := json.Marshal(pkg)
	if err != nil {
		return err
	}
	res := orm.WithContext(ctx).Model(&models.BoardCache{}).
		Where("id = ?", 1).
		Updates(map[string]any{"generated_at": pkg.GeneratedAt, "payload": raw})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected > 0 {
		return nil
	}
	row := models.BoardCache{GeneratedAt: pkg.GeneratedAt, Payload: raw}
	row.Id = 1
	return orm.WithContext(ctx).Create(&row).Error
}

// Touch is the writer's heartbeat: a self-assignment that moves the row's
// updated_at (gorm's auto-touch) and nothing else. The version moves only
// with the content now, so the read side tells a quiet-but-alive writer from
// a dead one by this stamp's age, never by the version's.
func Touch(ctx context.Context, orm *gorm.DB) error {
	return orm.WithContext(ctx).Model(&models.BoardCache{}).
		Where("id = ?", 1).
		Update("generated_at", gorm.Expr("generated_at")).Error
}

// Load reads the cached package and the row's heartbeat (its updated_at,
// touched every round the writer lives, content or not). ok is false before
// the first round ever stored one (fresh install, or the board disabled).
func Load(ctx context.Context, orm *gorm.DB) (pkg *Package, beat time.Time, ok bool) {
	if orm == nil {
		return nil, time.Time{}, false
	}
	var row models.BoardCache
	if err := orm.WithContext(ctx).Where("id = ?", 1).First(&row).Error; err != nil {
		return nil, time.Time{}, false
	}
	var p Package
	if err := json.Unmarshal(row.Payload, &p); err != nil {
		log.Printf("board cache: unreadable package: %v", err)
		return nil, time.Time{}, false
	}
	return &p, row.UpdatedAt, true
}

// roundUsd trims float noise beyond 6 decimals — the same DECIMAL(18,6)
// storage grid service/funds owns (量化出账同一张网格). Two was a display
// decision that destroyed real money: a 150-quota call on a 500000 unit is
// $0.0003, and rounding it away made the cards read $0.00 and the chart go
// flat while the bill page still showed the spend at the same 6 decimals.
// 6 keeps single-quota granularity ($0.000002) visible.
func roundUsd(v float64) float64 { return funds.Quantize6(v) }
