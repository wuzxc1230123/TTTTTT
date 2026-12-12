// Package board builds the dashboard's statistics package (控制台本地统计).
//
// 2026-12 改版：看板不再同步远方站点。旧体系（worker 每 180s 逐站点抓取
// status/stat/usage、整包缓存进 nasub_board_cache、读接口带版本轮询）随
// 「控制台只看本地数据」一起退场——现在的读接口现查本地库：密钥数量来自
// nasub_supply_key，用量来自日志同步已落库的 nasub_key_request_log（密钥
// 日志 worker 每 180s 增量抄回，明细保留 30 天）。本地聚合足够便宜，不再
// 需要缓存行、单写者与版本语义；每张打开的页面 180s 一跳，打的是同一台
// MySQL，站点侧负载为零。页面只出三张指标卡，不画分布图——后端只出汇总
// 和，不出时间序列。
package board

import (
	"context"
	"math"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
)

// WindowHours is how far back the 消耗 Token 卡片 reads (近 24 小时). The
// 累计卡片 reads the whole retained window — the log table's 30-day
// retention caps it.
const WindowHours = 24

// KeyCounts is the local key census (nasub_supply_key): the 密钥数量 card's
// numbers. Soft-deleted rows never count (the model's soft-delete filter);
// statuses other than 启用/停用 (a value the schema grew out of) still count
// toward Total but name neither bucket.
type KeyCounts struct {
	Total    int64 `json:"total"`
	Enabled  int64 `json:"enabled"`
	Disabled int64 `json:"disabled"`
}

// Usage is the local consumption statistics: the two cards' sums — 近 24
// 小时 (requests + tokens + USD) and the retained 全部 window (tokens + USD).
type Usage struct {
	Requests      int64   `json:"requests"` // 近 24 小时
	Tokens        int64   `json:"tokens"`   // 近 24 小时
	QuotaUsd      float64 `json:"quota_usd"`
	TokensTotal   int64   `json:"tokens_total"` // 保留期内累计（约 30 天）
	QuotaUsdTotal float64 `json:"quota_usd_total"`
}

// Stats is the whole read model: one query pair per page load, served fresh.
type Stats struct {
	Keys  KeyCounts `json:"keys"`
	Usage Usage     `json:"usage"`
}

// Build computes the dashboard's numbers from the local tables only: the key
// census off nasub_supply_key and the usage off nasub_key_request_log — two
// grouped scans (per source-site unit, so each site's quota converts at its
// own rate), one for the 24h card window and one for the retained total.
// Time axis is created_at (站点请求时间): consumption belongs on the moment
// the requests happened, wherever the sync cursor has reached; the
// settlement windows' ingested_at is a billing concern and stays theirs.
func Build(ctx context.Context, orm *gorm.DB) (*Stats, error) {
	s := &Stats{}
	if err := keyCounts(ctx, orm, &s.Keys); err != nil {
		return nil, err
	}
	if err := usageOf(ctx, orm, &s.Usage); err != nil {
		return nil, err
	}
	return s, nil
}

// keyCounts counts the supply keys by status, one row per present status.
func keyCounts(ctx context.Context, orm *gorm.DB, out *KeyCounts) error {
	var rows []struct {
		Status int
		N      int64
	}
	if err := orm.WithContext(ctx).Model(&models.SupplyKey{}).
		Select("status, COUNT(*) AS n").Group("status").Scan(&rows).Error; err != nil {
		return err
	}
	for _, r := range rows {
		out.Total += r.N
		switch r.Status {
		case models.SupplyKeyStatusOn:
			out.Enabled = r.N
		case models.SupplyKeyStatusOff:
			out.Disabled = r.N
		}
	}
	return nil
}

// unitSums is one per-unit slice of the log table: requests, tokens and raw
// quota rolled up under one source-site conversion rate. Quota stays raw
// here; the USD fold divides by the unit in Go — the same call the
// settlement aggregate makes. A site without a usable unit (a missing row
// yields 0 via the join) keeps its quota unconverted (usd 0) rather than
// inventing one.
type unitSums struct {
	QuotaPerUnit float64
	Requests     int64
	Tokens       int64
	Quota        int64
}

// usageSums runs one grouped scan over the log table; since bounds the
// created_at window (0 = the whole retained table).
func usageSums(ctx context.Context, orm *gorm.DB, since int64) ([]unitSums, error) {
	var rows []unitSums
	q := orm.WithContext(ctx).
		Table("nasub_key_request_log AS l").
		Joins("LEFT JOIN nasub_site AS s ON s.id = l.site_id").
		Select("COALESCE(s.quota_per_unit, 0) AS quota_per_unit, COUNT(*) AS requests, "+
			"COALESCE(SUM(l.prompt_tokens + l.completion_tokens), 0) AS tokens, "+
			"COALESCE(SUM(l.quota), 0) AS quota").
		Group("s.quota_per_unit")
	if since > 0 {
		q = q.Where("l.created_at >= ?", since)
	}
	if err := q.Scan(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// usageOf folds the two scans (24h card window and retained total) into the
// cards' sums. USD converts per unit slice — quota stays raw in SQL, the
// division happens here, rounded onto the same DECIMAL(18,6) grid the
// settlement tables use.
func usageOf(ctx context.Context, orm *gorm.DB, out *Usage) error {
	cardStart := time.Now().Add(-WindowHours * time.Hour).Truncate(time.Hour).Unix()

	window, err := usageSums(ctx, orm, cardStart)
	if err != nil {
		return err
	}
	for _, r := range window {
		out.Requests += r.Requests
		out.Tokens += r.Tokens
		if r.QuotaPerUnit > 0 {
			out.QuotaUsd += float64(r.Quota) / r.QuotaPerUnit
		}
	}

	all, err := usageSums(ctx, orm, 0)
	if err != nil {
		return err
	}
	for _, r := range all {
		out.TokensTotal += r.Tokens
		if r.QuotaPerUnit > 0 {
			out.QuotaUsdTotal += float64(r.Quota) / r.QuotaPerUnit
		}
	}
	out.QuotaUsd = roundUsd(out.QuotaUsd)
	out.QuotaUsdTotal = roundUsd(out.QuotaUsdTotal)
	return nil
}

// roundUsd trims float noise beyond 6 decimals — the same DECIMAL(18,6)
// storage grid the settlement tables use (量化出账同一张网格). Two was a
// display decision that destroyed real money: a 150-quota call on a 500000
// unit is $0.0003, and rounding it away made the cards read $0.00. 6 keeps
// single-quota granularity ($0.000002) visible.
func roundUsd(v float64) float64 { return math.Round(v*1e6) / 1e6 }
