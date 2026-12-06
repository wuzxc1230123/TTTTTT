package worker

import (
	"context"
	"testing"
	"time"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/board"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/syncinfra"
)

// boardAPI 是看板用到的两个站点接口的替身，数被问了几次。
type boardAPI struct {
	newapi.PoolAPI
	calls int
	stat  newapi.LogStat
	err   error
}

func (f *boardAPI) SiteStat(ctx context.Context, q newapi.LogQuery) (newapi.LogStat, error) {
	f.calls++
	if f.err != nil {
		return newapi.LogStat{}, f.err
	}
	return f.stat, nil
}

func (f *boardAPI) QuotaData(ctx context.Context, start, end int64) ([]newapi.QuotaDataRow, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	return []newapi.QuotaDataRow{{CreatedAt: time.Now().Add(-time.Hour).Unix(), ModelName: "m", Count: 5, TokenUsed: 90, Quota: 40}}, nil
}

// 看板的一轮走站点的共享读预算：每次上游调用扣一次；站点限速时把 429
// 回灌，下一轮不再问它，看板保留上一轮的数字并标 stale。此前每池每轮只
// 扣一次却最多打两次，限速也只落日志——其它读路都在退避，看板照打。
func TestBoardRoundSharesThePoolsReadBudget(t *testing.T) {
	db := refreshDB(t)
	if err := db.AutoMigrate(&models.BoardCache{}); err != nil {
		t.Fatalf("migrate board cache: %v", err)
	}
	ctx := context.Background()
	api := &boardAPI{stat: newapi.LogStat{Quota: 1_000, Rpm: 12, Tpm: 340}}
	pool := &connection.Pool{ID: 93, Name: "p93", QuotaPerUnit: 500000, API: api}
	budget := syncinfra.NewStrictBudget(10, time.Hour)
	egress := syncinfra.NewEgressPool(nil)
	r := newBoardRunner(db)
	r.pools = func() *connection.Pools { return connection.Fixed(pool) }
	r.budget = func() *syncinfra.Budget { return budget }
	remaining := func() int { return egress.TotalRemaining(ctx, budget, 93) }
	siteOf := func() board.SiteBoard {
		t.Helper()
		pkg, _, _ := board.Load(ctx, db)
		if pkg == nil {
			t.Fatal("no board package stored")
		}
		for _, s := range pkg.Sites {
			if s.PoolID == 93 {
				return s
			}
		}
		t.Fatal("pool 93 is not on the board")
		return board.SiteBoard{}
	}

	// 第一轮：stat 与用量序列各一次调用，各扣一次。
	r.round(ctx)
	if api.calls != 2 || remaining() != 8 {
		t.Fatalf("first round: %d calls, %d tokens left, want 2 calls and 8 left — one token per upstream call", api.calls, remaining())
	}
	good := siteOf()
	if !good.Up || good.Stale || good.Rpm != 12 || good.Requests != 5 {
		t.Fatalf("first round site = %+v, want up with the numbers read", good)
	}

	// 安静的一轮：序列沿用，只有 stat 一次调用。
	r.round(ctx)
	if api.calls != 3 || remaining() != 7 {
		t.Fatalf("quiet round: %d calls, %d tokens left, want 3 and 7", api.calls, remaining())
	}

	// 站点限速：429 回灌，冷却这个站点的读预算槽。
	api.err = &newapi.RateLimitedError{Method: "GET", Path: "/api/log/stat"}
	r.round(ctx)
	if api.calls != 4 {
		t.Fatalf("rate-limited round: %d calls, want 4 — the second call waits for the cooled slot", api.calls)
	}
	if !budget.IsCooling(93, 0) {
		t.Fatal("the 429 was not fed back: the pool's read budget is not cooling")
	}
	if s := siteOf(); s.Up || !s.Stale || s.Rpm != good.Rpm {
		t.Fatalf("site after the 429 = %+v, want kept stale with the previous numbers", s)
	}

	// 槽还在冷却：下一轮根本不问它。
	api.err = nil
	r.round(ctx)
	if api.calls != 4 {
		t.Fatalf("called a cooling pool %d times (want none): the board must back off with the rest of the reads", api.calls-4)
	}
	if s := siteOf(); s.Up || !s.Stale || s.Rpm != good.Rpm || s.Requests != good.Requests {
		t.Fatalf("site while cooling = %+v, want kept stale with the previous numbers", s)
	}
}
