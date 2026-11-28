// Package board builds the platform board's data package (首页数据看板).
//
// The division of labor is the module's high-concurrency story: the worker's
// single writer fetches every live pool's site-level stats once per round and
// stores the whole aggregated package as one cached row; the read API serves
// that row and never talks to a pool. Readers can stampede as much as they
// like — the pools see at most two calls per pool per round (SiteStat and
// QuotaData), whatever the page count.
package board

import (
	"context"
	"encoding/json"
	"log"
	"math"
	"sort"
	"sync"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/connection"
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

// Round fetches every live pool and returns the new package. Down pools keep
// their previous row (stale, up=false) from prev, so a dead site ages on the
// page rather than vanishing; pools that were deleted disappear. The caller
// hands over the pool list it already loaded (Pools.List); nil means none.
func Round(ctx context.Context, orm *gorm.DB, live []*connection.Pool, prev *Package) *Package {
	// Sites 非空切片起步：空轮次也要下发 [] 而不是 null（前端契约）。
	pkg := &Package{GeneratedAt: time.Now().Unix(), WindowHours: ChartHours, Sites: []SiteBoard{}}
	online := onlineAccounts(ctx, orm)

	// 卡片看近 24 小时，小时序列铺到近 48 小时（页面的 24/36/48 小时档）；
	// 一次调用抓满 29 天（new-api 看板的周粒度跨度），小时/天序列从同一份
	// 数据里本地聚出——站点侧每轮仍只有一个 /api/data/ 请求。
	now := time.Now()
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
			results[i] = fetchSite(ctx, p, prevByID[p.ID], online[p.ID], cardHourStart, chartHourStart, dayStart, end)
		}(i, p)
	}
	wg.Wait()

	for _, s := range results {
		pkg.Sites = append(pkg.Sites, s)
		if s.Up && !s.Stale {
			pkg.Totals.Requests += s.Requests
			pkg.Totals.Tokens += s.Tokens
			pkg.Totals.QuotaUsd += s.QuotaUsd
			pkg.Totals.Rpm += s.Rpm
			pkg.Totals.Tpm += s.Tpm
			pkg.Totals.OnlineAccounts += s.OnlineAccounts
		}
	}
	sort.Slice(pkg.Sites, func(i, j int) bool { return pkg.Sites[i].PoolID < pkg.Sites[j].PoolID })
	pkg.Totals.QuotaUsd = roundUsd(pkg.Totals.QuotaUsd)
	return pkg
}

// fetchSite reads one live pool: its live rates (SiteStat) and its usage
// series (QuotaData over the whole 29-day window), merged into a SiteBoard.
// cardStart/chartStart slice that window into the hourly series the page
// charts (chartStart, the 48h reach) and the 24h sums the cards read
// (cardStart); dayStart bounds the calendar-day series. A failed call
// degrades its own slice — the rates alone still fill the cards, the series
// alone still fills the chart — and only a pool refusing both ends up stale.
func fetchSite(ctx context.Context, p *connection.Pool, prev SiteBoard, online int, cardStart, chartStart, dayStart time.Time, end int64) SiteBoard {
	unit := p.QuotaPerUnit
	s := SiteBoard{
		PoolID: p.ID, Name: p.Name, Up: true,
		OnlineAccounts: online,
	}
	fctx, cancel := context.WithTimeout(ctx, perSiteTimeout)
	defer cancel()

	statOK := false
	if stat, err := p.API.SiteStat(fctx, newapi.LogQuery{Start: cardStart.Unix(), End: end}); err == nil {
		statOK = true
		s.Rpm, s.Tpm = int64(stat.Rpm), int64(stat.Tpm)
		if unit > 0 {
			s.QuotaUsd = roundUsd(float64(stat.Quota) / unit)
		}
	} else if ctx.Err() == nil {
		log.Printf("board round: site stat of pool %d: %v", p.ID, err)
	}

	rows, err := p.API.QuotaData(fctx, dayStart.Unix(), end)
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
	sort.Slice(totals, func(i, j int) bool { return totals[i].usd > totals[j].usd })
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
		Where("p.state = ? AND c.cached_status = ?", models.PlacementCreated, 1).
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

// Load reads the cached package; ok is false before the first round ever
// stored one (fresh install, or the board disabled).
func Load(ctx context.Context, orm *gorm.DB) (*Package, bool) {
	if orm == nil {
		return nil, false
	}
	var row models.BoardCache
	if err := orm.WithContext(ctx).Where("id = ?", 1).First(&row).Error; err != nil {
		return nil, false
	}
	var pkg Package
	if err := json.Unmarshal(row.Payload, &pkg); err != nil {
		log.Printf("board cache: unreadable package: %v", err)
		return nil, false
	}
	return &pkg, true
}

// roundUsd trims float noise beyond 6 decimals. Two was a display decision
// that destroyed real money: a 150-quota call on a 500000 unit is $0.0003,
// and rounding it away made the cards read $0.00 and the chart go flat while
// the bill page still showed the spend at the same 6 decimals. 6 keeps
// single-quota granularity ($0.000002) visible.
func roundUsd(v float64) float64 { return math.Round(v*1e6) / 1e6 }
