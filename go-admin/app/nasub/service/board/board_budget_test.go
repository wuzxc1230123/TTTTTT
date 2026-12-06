package board

import (
	"context"
	"errors"
	"testing"
	"time"

	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
)

// hookAPI 是看板用到的两个站点接口的替身：数被问了几次，按 err 失败。
type hookAPI struct {
	newapi.PoolAPI
	calls int
	stat  newapi.LogStat
	rows  []newapi.QuotaDataRow
	err   error
}

func (f *hookAPI) SiteStat(ctx context.Context, q newapi.LogQuery) (newapi.LogStat, error) {
	f.calls++
	return f.stat, f.err
}

func (f *hookAPI) QuotaData(ctx context.Context, start, end int64) ([]newapi.QuotaDataRow, error) {
	f.calls++
	return f.rows, f.err
}

// 看板是站点读预算的又一个来源：每次上游调用之前先过预算钩子，取不到
// 额度就不打；打了的结果逐个回灌（限速由调用方去冷却槽位）。此前钩子
// 不存在，一轮最多打两次却只扣一次，限速也只落日志。
func TestRoundAsksTheBudgetBeforeEachCall(t *testing.T) {
	ctx := context.Background()
	api := &hookAPI{
		stat: newapi.LogStat{Quota: 1_000, Rpm: 12, Tpm: 340},
		rows: []newapi.QuotaDataRow{{CreatedAt: time.Now().Add(-time.Hour).Unix(), ModelName: "m", Count: 5, TokenUsed: 90, Quota: 40}},
	}
	site := pool(5, "p", api)

	fs := &FetchState{}
	var asked []int64
	allowed := true
	var noted []error
	fs.Take = func(ctx context.Context, poolID int64) (context.Context, bool) {
		asked = append(asked, poolID)
		return ctx, allowed
	}
	fs.Note = func(poolID int64, err error) { noted = append(noted, err) }

	first := RoundWith(ctx, nil, []*connection.Pool{site}, nil, fs)
	if len(asked) != 2 || api.calls != 2 {
		t.Fatalf("asked the budget %d times, called the site %d times, want 2 and 2 — one token per upstream call", len(asked), api.calls)
	}
	for _, id := range asked {
		if id != 5 {
			t.Fatalf("budget asked for pool %d, want 5", id)
		}
	}
	if len(noted) != 2 || noted[0] != nil || noted[1] != nil {
		t.Fatalf("outcomes fed back = %v, want both calls reported as answered", noted)
	}

	// 安静的一轮：序列沿用，只问一次 stat。
	RoundWith(ctx, nil, []*connection.Pool{site}, first, fs)
	if len(asked) != 3 || api.calls != 3 {
		t.Fatalf("quiet round: asked %d, called %d, want 3 and 3 — only the stat call", len(asked), api.calls)
	}

	// 限速的结果原样回灌给调用方（替身对两个接口都回 429）。
	api.err = &newapi.RateLimitedError{Method: "GET", Path: "/api/log/stat"}
	RoundWith(ctx, nil, []*connection.Pool{site}, first, fs)
	if len(noted) != 5 {
		t.Fatalf("outcomes fed back = %d, want 5 — every call that went is reported", len(noted))
	}
	for i, err := range noted[3:] {
		var rl *newapi.RateLimitedError
		if !errors.As(err, &rl) {
			t.Fatalf("outcome %d fed back = %v, want the rate limit passed through", i, err)
		}
	}
}

// 预算不给额度：一次都不打，站点保留上一轮的数字并标 stale。
func TestRoundStaysOffTheSiteWithoutBudget(t *testing.T) {
	ctx := context.Background()
	api := &hookAPI{
		stat: newapi.LogStat{Quota: 1_000, Rpm: 12, Tpm: 340},
		rows: []newapi.QuotaDataRow{{CreatedAt: time.Now().Add(-time.Hour).Unix(), ModelName: "m", Count: 5, TokenUsed: 90, Quota: 40}},
	}
	site := pool(5, "p", api)

	allowed := true
	fs := &FetchState{Take: func(ctx context.Context, poolID int64) (context.Context, bool) { return ctx, allowed }}
	first := RoundWith(ctx, nil, []*connection.Pool{site}, nil, fs)
	good := findSite(t, first, 5)

	allowed = false
	s := findSite(t, RoundWith(ctx, nil, []*connection.Pool{site}, first, fs), 5)
	if api.calls != 2 {
		t.Fatalf("called the site %d times, want 2 — nothing may go out without a token", api.calls)
	}
	if s.Up || !s.Stale {
		t.Fatalf("site = up %v stale %v, want kept stale while the budget is dry", s.Up, s.Stale)
	}
	if s.Rpm != good.Rpm || s.Requests != good.Requests {
		t.Fatalf("stale site = rpm %d requests %d, want the previous numbers kept (%d, %d)", s.Rpm, s.Requests, good.Rpm, good.Requests)
	}
}
