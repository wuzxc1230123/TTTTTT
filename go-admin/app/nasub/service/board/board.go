// Package board builds the platform board's data package (首页数据看板).
//
// The division of labor is the module's high-concurrency story: the worker's
// single writer fetches every enabled site once per round and stores the whole
// aggregated package as one cached row; the read API serves that row and
// never talks to a site. Readers can stampede as much as they like — the
// sites see at most three calls per site per round (status + stat + usage),
// whatever the page count, and a quiet site one: the usage series is read
// again only when the site's stat fingerprint moved or an hour boundary
// rolled. The row is rewritten (and its version bumped) only when the
// package's content actually changed — a quiet board costs a heartbeat
// UPDATE, not a fat payload rewrite, and readers polling with the version
// get {unchanged: true} instead of the re-download an always-restamped
// version forced. The heartbeat (the row's updated_at, touched every round)
// is what tells a quiet-but-alive writer from a dead one.
//
// 与旧体系（git 历史 service/board + worker）的差异：数据源从运行时连接池
// 换成 nasub_site 行 + service 层组的 client；在线账号与供应商视角随体系
// 退场；其余口径（窗口、Top-N 归并、指纹携带、版本语义）不变。
package board

import (
	"context"
	"math"
	"reflect"
	"sort"
	"strconv"
	"sync"
	"time"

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

// SiteBoard is one site's board slice: the cards' numbers (24h sums, live
// rpm/tpm), the 24h hourly series and the 29-day calendar-day series (the
// page buckets weeks out of it). A site that missed its fetch keeps its last
// numbers with Stale set and Up cleared, so the page shows age instead of
// silently dropping a site.
type SiteBoard struct {
	SiteID   int64       `json:"site_id"`
	Name     string      `json:"name"`
	Up       bool        `json:"up"`
	Stale    bool        `json:"stale"`
	Requests int64       `json:"requests"` // 24h, from the site's quota_data
	Tokens   int64       `json:"tokens"`   // 24h, ditto
	QuotaUsd float64     `json:"quota_usd"`
	Rpm      int64       `json:"rpm"` // the site's own live rate (/api/log/stat)
	Tpm      int64       `json:"tpm"`
	Series   []ModelHour `json:"series"` // ChartHours, hour buckets
	Daily    []ModelHour `json:"daily"`  // 29d, local calendar-day buckets
}

// Totals sums the up sites: the 所有站点 view's cards without re-adding on
// the page (and the sanity baseline for a per-site view).
type Totals struct {
	Requests int64   `json:"requests"`
	Tokens   int64   `json:"tokens"`
	QuotaUsd float64 `json:"quota_usd"`
	Rpm      int64   `json:"rpm"`
	Tpm      int64   `json:"tpm"`
}

// TotalsOf sums the sites that are up and not stale — the 所有站点 cards of
// whatever set of sites a round fetched. Summed in fetch order, so the same
// data always adds up the same way.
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
	}
	t.QuotaUsd = roundUsd(t.QuotaUsd)
	return t
}

// Package is the whole cached board: one JSON the worker writes and the read
// API serves as-is. GeneratedAt is the freshness stamp the front end polls
// with (its version parameter) and moves only when the content moves.
type Package struct {
	GeneratedAt int64 `json:"generated_at"`
	// WindowHours is how far back the hourly series reaches (ChartHours) —
	// the page clips its 近 24/36/48 小时 views to at most this.
	WindowHours int         `json:"window_hours"`
	Sites       []SiteBoard `json:"sites"`
	Totals      Totals      `json:"totals"`
}

// SiteReader is the slice of the site client one board round needs. *newapi.
// Client satisfies it; tests answer with fakes.
type SiteReader interface {
	SiteStat(ctx context.Context, q newapi.LogQuery) (newapi.LogStat, error)
	QuotaData(ctx context.Context, start, end int64) ([]newapi.QuotaDataRow, error)
}

// Target is one site a round fetches: identity for the page, Unit for the
// quota→USD conversion (its /api/status quota_per_unit), Client for the two
// reads. A nil Client is a site this round could not open (credential/主密钥
// 失败) — it is carried stale, not dropped.
type Target struct {
	Id     int64
	Name   string
	Unit   float64
	Client SiteReader
}

// fetchConcurrency bounds one round's in-flight sites; every site gets
// perSiteTimeout for all of its calls combined.
const (
	fetchConcurrency = 4
	perSiteTimeout   = 10 * time.Second
)

// FetchState carries what one round needs from the previous ones to decide
// whether a site's usage series must be read again: that site's last SiteStat
// answer — the site's change fingerprint, which any spend, request or token
// in the card window moves (old traffic aging out of the window moves it
// too) — and the hour floor of its last usage read, the series' slice
// boundaries moving on the hour (midnight included). The zero state reads
// everything, which is also what a restart wants.
type FetchState struct {
	mu   sync.Mutex
	stat map[int64]statTriple
	hour map[int64]int64
}

// statTriple is a site's SiteStat answer as a fingerprint: the card window's
// quota sum plus the live rates as ints. A consume log cannot move less than
// one of the three — a request with neither quota nor tokens is a failure,
// and failures are not consume logs (type 2).
type statTriple struct {
	Quota, Rpm, Tpm int64
}

// reuse notes this round's stat answer for siteID and answers whether the
// usage series may be carried from the previous read: the fingerprint has
// not moved and the hour floor (every slice boundary) is the same one the
// series was read under.
func (f *FetchState) reuse(siteID int64, t statTriple, hour int64) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.stat == nil {
		f.stat, f.hour = map[int64]statTriple{}, map[int64]int64{}
	}
	same := f.stat[siteID] == t && f.hour[siteID] == hour
	f.stat[siteID] = t
	return same
}

// fetched records that siteID's usage series was read under hour.
func (f *FetchState) fetched(siteID, hour int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.hour == nil {
		f.hour = map[int64]int64{}
	}
	f.hour[siteID] = hour
}

// RoundWith carries the writer's FetchState across rounds: with it a site
// whose stat fingerprint did not move since its last usage read, in the same
// hour, keeps that read's series and card sums — exactly what a fresh
// /api/data/ call would compute, at none of its cost. The returned package
// carries no stamp: the writer versions and stores it only when its content
// moved (SameContent), so GeneratedAt stays what it names — the moment the
// data last changed.
func RoundWith(ctx context.Context, targets []Target, prev *Package, fs *FetchState) *Package {
	// Sites 非空切片起步：空轮次也要下发 [] 而不是 null（前端契约）。
	pkg := &Package{WindowHours: ChartHours, Sites: []SiteBoard{}}

	// 卡片看近 24 小时，小时序列铺到近 48 小时（页面的 24/36/48 小时档）；
	// 一次调用抓满 29 天（new-api 看板的周粒度跨度），小时/天序列从同一份
	// 数据里本地聚出——站点侧每轮仍只有一个 /api/data/ 请求。
	now := time.Now()
	hourFloor := now.Truncate(time.Hour).Unix()
	chartHourStart := now.Add(-ChartHours * time.Hour).Truncate(time.Hour)
	cardHourStart := now.Add(-WindowHours * time.Hour).Truncate(time.Hour)
	dayStart := midnight(now.AddDate(0, 0, -(WindowDays - 1)))
	end := now.Unix()

	// Keep the previous row of every site this round cannot fetch.
	var prevByID map[int64]SiteBoard
	if prev != nil {
		prevByID = make(map[int64]SiteBoard, len(prev.Sites))
		for _, s := range prev.Sites {
			prevByID[s.SiteID] = s
		}
	}

	results := make([]SiteBoard, len(targets))
	var wg sync.WaitGroup
	sem := make(chan struct{}, fetchConcurrency)
	for i, tgt := range targets {
		if tgt.Client == nil {
			results[i] = staleSite(tgt, prevByID[tgt.Id])
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, tgt Target) {
			defer wg.Done()
			defer func() { <-sem }()
			results[i] = fetchSite(ctx, tgt, prevByID[tgt.Id], cardHourStart, chartHourStart, dayStart, end, hourFloor, fs)
		}(i, tgt)
	}
	wg.Wait()

	for _, s := range results {
		pkg.Sites = append(pkg.Sites, s)
	}
	// Summed in fetch order (before the sort), as the totals always were.
	pkg.Totals = TotalsOf(results)
	sort.Slice(pkg.Sites, func(i, j int) bool { return pkg.Sites[i].SiteID < pkg.Sites[j].SiteID })
	return pkg
}

// fetchSite reads one live site: its live rates (SiteStat) and its usage
// series (QuotaData over the whole 29-day window), merged into a SiteBoard.
// cardStart/chartStart slice that window into the hourly series the page
// charts (chartStart, the 48h reach) and the 24h sums the cards read
// (cardStart); dayStart bounds the calendar-day series. A failed call
// degrades its own slice — the rates alone still fill the cards, the series
// alone still fills the chart — and only a site refusing both ends up stale.
//
// The usage read is the event-driven half: when this round's stat answer
// matches the one the series was last read under, in the same hour (so every
// slice boundary is unchanged), the previous row's series and card sums are
// exactly what a fresh read would compute — a quiet site costs the one stat
// call, not the 29-day aggregation. The live gauges stay live: rpm/tpm come
// from this round's stat either way.
func fetchSite(ctx context.Context, t Target, prev SiteBoard, cardStart, chartStart, dayStart time.Time, end int64, hourFloor int64, fs *FetchState) SiteBoard {
	unit := t.Unit
	s := SiteBoard{
		SiteID: t.Id, Name: t.Name, Up: true,
	}
	fctx, cancel := context.WithTimeout(ctx, perSiteTimeout)
	defer cancel()

	statOK := false
	var triple statTriple
	stat, err := t.Client.SiteStat(fctx, newapi.LogQuery{Start: cardStart.Unix(), End: end})
	if err == nil {
		statOK = true
		triple = statTriple{stat.Quota, int64(stat.Rpm), int64(stat.Tpm)}
		s.Rpm, s.Tpm = triple.Rpm, triple.Tpm
		if unit > 0 {
			s.QuotaUsd = roundUsd(float64(stat.Quota) / unit)
		}
	}

	// The carry needs a previous row of this site and a fingerprint+hour
	// match; "the previous row has data" is deliberately NOT required — an
	// idle site's empty series is exactly what a fresh read would return, and
	// a previously failed read leaves the hour stale, which reuse already
	// refuses. (hasBoardData here re-fetched a quiet no-history site every
	// round — found on the real rig.)
	if statOK && fs.reuse(t.Id, triple, hourFloor) && prev.SiteID == t.Id {
		kept := prev
		kept.Name, kept.Up, kept.Stale = t.Name, true, false
		kept.Rpm, kept.Tpm = triple.Rpm, triple.Tpm
		return kept
	}

	rows, err := t.Client.QuotaData(fctx, dayStart.Unix(), end)
	if err != nil {
		if !statOK {
			// Neither call answered: keep the previous numbers, marked stale,
			// so the page ages the site instead of zeroing it.
			if prev.SiteID == t.Id && hasBoardData(prev) {
				kept := prev
				kept.Up, kept.Stale = false, true
				return kept
			}
			s.Up, s.Stale = false, true
		}
		return s
	}
	if fs != nil {
		fs.fetched(t.Id, hourFloor)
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

// staleSite carries an unfetchable site's previous row forward, flagged: the
// page shows it aged (last known values) rather than dropping the site
// silently.
func staleSite(t Target, prev SiteBoard) SiteBoard {
	if prev.SiteID == t.Id {
		kept := prev
		kept.Name, kept.Up, kept.Stale = t.Name, false, true
		return kept
	}
	return SiteBoard{SiteID: t.Id, Name: t.Name, Stale: true}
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

// Settled answers whether a reader already holds the board the server would
// send now: version must name the package's content stamp.
func Settled(version string, pkg *Package) bool {
	if pkg == nil {
		return false
	}
	v, err := strconv.ParseInt(version, 10, 64)
	return err == nil && v == pkg.GeneratedAt
}

// roundUsd trims float noise beyond 6 decimals — the same DECIMAL(18,6)
// storage grid the settlement tables used (量化出账同一张网格). Two was a
// display decision that destroyed real money: a 150-quota call on a 500000
// unit is $0.0003, and rounding it away made the cards read $0.00 and the
// chart go flat while the bill page still showed the spend at the same 6
// decimals. 6 keeps single-quota granularity ($0.000002) visible.
func roundUsd(v float64) float64 { return math.Round(v*1e6) / 1e6 }
