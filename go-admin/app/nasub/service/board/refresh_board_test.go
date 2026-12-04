package board

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
)

// The event-driven board round: a pool whose stat fingerprint did not move,
// in the same hour, keeps its usage series (the expensive 29-day read is
// skipped), anything that moves it — or the hour rolling — reads again, the
// package's content decides whether anything is stored at all, and the
// heartbeat row carries the writer's liveness.

var boardRun atomic.Int64

// countingAPI answers stat and usage, counting the calls.
type countingAPI struct {
	newapi.PoolAPI
	stat      newapi.LogStat
	rows      []newapi.QuotaDataRow
	statCalls int
	dataCalls int
}

func (f *countingAPI) SiteStat(ctx context.Context, q newapi.LogQuery) (newapi.LogStat, error) {
	f.statCalls++
	return f.stat, nil
}

func (f *countingAPI) QuotaData(ctx context.Context, start, end int64) ([]newapi.QuotaDataRow, error) {
	f.dataCalls++
	return f.rows, nil
}

func TestQuietRoundSkipsTheUsageRead(t *testing.T) {
	hour := time.Now().Add(-2 * time.Hour).Truncate(time.Hour).Unix()
	api := &countingAPI{
		stat: newapi.LogStat{Quota: 500_000, Rpm: 4, Tpm: 900},
		rows: []newapi.QuotaDataRow{{CreatedAt: hour, ModelName: "gpt-5", Count: 30, TokenUsed: 40_000, Quota: 500_000}},
	}
	site := pool(2, "站", api)
	fs := &FetchState{}

	p1 := RoundWith(context.Background(), nil, []*connection.Pool{site}, nil, fs)
	if api.dataCalls != 1 {
		t.Fatalf("round 1 read the usage series %d times, want 1", api.dataCalls)
	}

	// Round two, nothing moved: the stat answer is the fingerprint, and it
	// did not budge — the previous series is exactly what a fresh read would
	// compute, so the 29-day aggregation is not asked for again.
	p2 := RoundWith(context.Background(), nil, []*connection.Pool{site}, p1, fs)
	if api.dataCalls != 1 {
		t.Fatalf("the quiet round read the usage series %d times, want the single read of round 1", api.dataCalls)
	}
	if api.statCalls != 2 {
		t.Fatalf("stat read %d times, want 2 (it is the always-on probe)", api.statCalls)
	}
	if !SameContent(p1, p2) {
		t.Fatalf("the quiet round changed the package: %+v vs %+v", p1.Sites, p2.Sites)
	}

	// The fingerprint moved (new spend in the window): read again, and the
	// refetched rows carry the new numbers.
	api.stat.Quota = 900_000
	api.rows = []newapi.QuotaDataRow{{CreatedAt: hour, ModelName: "gpt-5", Count: 30, TokenUsed: 40_000, Quota: 500_000},
		{CreatedAt: hour + 3600, ModelName: "gpt-5", Count: 25, TokenUsed: 30_000, Quota: 400_000}}
	p3 := RoundWith(context.Background(), nil, []*connection.Pool{site}, p2, fs)
	if api.dataCalls != 2 {
		t.Fatalf("the round after the fingerprint moved read the usage series %d times, want 2", api.dataCalls)
	}
	if SameContent(p2, p3) {
		t.Fatalf("moved stat and moved rows should have changed the package")
	}
}

func TestQuietNoHistorySiteSkipsTheUsageRead(t *testing.T) {
	// A site with zero history (fresh pool, no traffic): the previous row
	// carries no numbers, which the first cut of the reuse guard read as
	// "nothing worth carrying" and re-fetched every round — found on the
	// real rig. An empty series is exactly what a fresh read returns.
	api := &countingAPI{stat: newapi.LogStat{Quota: 0, Rpm: 0, Tpm: 0}}
	site := pool(7, "空站", api)
	fs := &FetchState{}

	p1 := RoundWith(context.Background(), nil, []*connection.Pool{site}, nil, fs)
	if api.dataCalls != 1 {
		t.Fatalf("round 1 read the usage series %d times, want 1", api.dataCalls)
	}
	p2 := RoundWith(context.Background(), nil, []*connection.Pool{site}, p1, fs)
	if api.dataCalls != 1 {
		t.Fatalf("the quiet no-history round read the usage series %d times, want the single read of round 1", api.dataCalls)
	}
	if !SameContent(p1, p2) {
		t.Fatalf("the quiet round changed the package")
	}
}

func TestHourRollRereadsTheSeries(t *testing.T) {
	hour := time.Now().Add(-2 * time.Hour).Truncate(time.Hour).Unix()
	api := &countingAPI{
		stat: newapi.LogStat{Quota: 500_000, Rpm: 4, Tpm: 900},
		rows: []newapi.QuotaDataRow{{CreatedAt: hour, ModelName: "gpt-5", Count: 30, TokenUsed: 40_000, Quota: 500_000}},
	}
	site := pool(5, "站", api)
	// Seeded as though the series was read under a stat answer equal to this
	// round's — but an hour ago: every slice boundary has moved, so the
	// carried series would slice against stale floors. The hour is part of
	// the reuse condition.
	fs := &FetchState{stat: map[int64]statTriple{5: {500_000, 4, 900}}, hour: map[int64]int64{5: 1}}
	prev := &Package{Sites: []SiteBoard{{PoolID: 5, Requests: 30, Tokens: 40_000, QuotaUsd: 1,
		Series: []ModelHour{{Hour: hour, Model: "gpt-5", Count: 30, Tokens: 40_000, QuotaUsd: 1}}}}}

	RoundWith(context.Background(), nil, []*connection.Pool{site}, prev, fs)
	if api.dataCalls != 1 {
		t.Fatalf("the hour roll read the usage series %d times, want a fresh read", api.dataCalls)
	}
}

func TestSameContentIgnoresTheStamp(t *testing.T) {
	a := &Package{GeneratedAt: 100, WindowHours: ChartHours, Sites: []SiteBoard{{PoolID: 1, Requests: 5}}}
	b := &Package{GeneratedAt: 900, WindowHours: ChartHours, Sites: []SiteBoard{{PoolID: 1, Requests: 5}}}
	if !SameContent(a, b) {
		t.Fatalf("stamps aside, the packages are the same")
	}
	b.Totals.Rpm = 3
	if SameContent(a, b) {
		t.Fatalf("a moved total is a content change")
	}
	if !SameContent(nil, nil) || SameContent(nil, b) || SameContent(a, nil) {
		t.Fatalf("nil compares only to nil")
	}
}

func TestSaveTouchAndHeartbeat(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), boardRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.BoardCache{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	ctx := context.Background()

	if _, _, ok := Load(ctx, db); ok {
		t.Fatalf("nothing stored yet, Load should say so")
	}
	pkg := &Package{GeneratedAt: 1000, WindowHours: ChartHours, Sites: []SiteBoard{{PoolID: 2, Requests: 5}}}
	if err := Save(ctx, db, pkg); err != nil {
		t.Fatal(err)
	}
	loaded, beat, ok := Load(ctx, db)
	if !ok || loaded.GeneratedAt != 1000 || len(loaded.Sites) != 1 || loaded.Sites[0].Requests != 5 {
		t.Fatalf("loaded = %+v ok=%v, want the stored package back", loaded, ok)
	}

	// The quiet round's trace: no payload, no version — only the heartbeat.
	time.Sleep(1100 * time.Millisecond) // the stamp's second resolution
	if err := Touch(ctx, db); err != nil {
		t.Fatal(err)
	}
	after, beat2, _ := Load(ctx, db)
	if !beat2.After(beat) {
		t.Fatalf("heartbeat %v -> %v, want it moved by Touch", beat, beat2)
	}
	if after.GeneratedAt != 1000 || !SameContent(loaded, after) {
		t.Fatalf("Touch moved content: %v vs %v", loaded, after)
	}
}
