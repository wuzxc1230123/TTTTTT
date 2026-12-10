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
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/syncinfra"
)

// The event-driven board round: a site whose stat fingerprint did not move,
// in the same hour, keeps its usage series (the expensive 29-day read is
// skipped), anything that moves it — or the hour rolling — reads again, and
// the content guard decides whether anything is stored at all. 与旧体系同款
// 用例，适配新 Target（nil Client = 本轮打不开的站点）。

var boardRun atomic.Int64

// countingClient answers stat and usage, counting the calls.
type countingClient struct {
	stat      newapi.LogStat
	rows      []newapi.QuotaDataRow
	statCalls int
	dataCalls int
}

func (f *countingClient) SiteStat(ctx context.Context, q newapi.LogQuery) (newapi.LogStat, error) {
	f.statCalls++
	return f.stat, nil
}

func (f *countingClient) QuotaData(ctx context.Context, start, end int64) ([]newapi.QuotaDataRow, error) {
	f.dataCalls++
	return f.rows, nil
}

func target(id int64, name string, c SiteReader) Target {
	return Target{Id: id, Name: name, Unit: 500_000, Client: c}
}

func TestQuietRoundSkipsTheUsageRead(t *testing.T) {
	hour := time.Now().Add(-2 * time.Hour).Truncate(time.Hour).Unix()
	api := &countingClient{
		stat: newapi.LogStat{Quota: 500_000, Rpm: 4, Tpm: 900},
		rows: []newapi.QuotaDataRow{{CreatedAt: hour, ModelName: "gpt-5", Count: 30, TokenUsed: 40_000, Quota: 500_000}},
	}
	tgt := target(2, "站", api)
	fs := &FetchState{}

	p1 := RoundWith(context.Background(), []Target{tgt}, nil, fs)
	if api.dataCalls != 1 {
		t.Fatalf("round 1 read the usage series %d times, want 1", api.dataCalls)
	}

	// Round two, nothing moved: the stat answer is the fingerprint, and it
	// did not budge — the previous series is exactly what a fresh read would
	// compute, so the 29-day aggregation is not asked for again.
	p2 := RoundWith(context.Background(), []Target{tgt}, p1, fs)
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
	p3 := RoundWith(context.Background(), []Target{tgt}, p2, fs)
	if api.dataCalls != 2 {
		t.Fatalf("the round after the fingerprint moved read the usage series %d times, want 2", api.dataCalls)
	}
	if SameContent(p2, p3) {
		t.Fatalf("moved stat and moved rows should have changed the package")
	}
}

func TestQuietNoHistorySiteSkipsTheUsageRead(t *testing.T) {
	// A site with zero history (fresh row, no traffic): the previous row
	// carries no numbers, which the first cut of the reuse guard read as
	// "nothing worth carrying" and re-fetched every round — found on the
	// real rig. An empty series is exactly what a fresh read returns.
	api := &countingClient{stat: newapi.LogStat{Quota: 0, Rpm: 0, Tpm: 0}}
	tgt := target(7, "空站", api)
	fs := &FetchState{}

	p1 := RoundWith(context.Background(), []Target{tgt}, nil, fs)
	if api.dataCalls != 1 {
		t.Fatalf("round 1 read the usage series %d times, want 1", api.dataCalls)
	}
	p2 := RoundWith(context.Background(), []Target{tgt}, p1, fs)
	if api.dataCalls != 1 {
		t.Fatalf("the quiet no-history round read the usage series %d times, want the single read of round 1", api.dataCalls)
	}
	if !SameContent(p1, p2) {
		t.Fatalf("the quiet round changed the package")
	}
}

func TestHourRollRereadsTheSeries(t *testing.T) {
	hour := time.Now().Add(-2 * time.Hour).Truncate(time.Hour).Unix()
	api := &countingClient{
		stat: newapi.LogStat{Quota: 500_000, Rpm: 4, Tpm: 900},
		rows: []newapi.QuotaDataRow{{CreatedAt: hour, ModelName: "gpt-5", Count: 30, TokenUsed: 40_000, Quota: 500_000}},
	}
	tgt := target(5, "站", api)
	// Seeded as though the series was read under a stat answer equal to this
	// round's — but an hour ago: every slice boundary has moved, so the
	// carried series would slice against stale floors. The hour is part of
	// the reuse condition.
	fs := &FetchState{stat: map[int64]statTriple{5: {500_000, 4, 900}}, hour: map[int64]int64{5: 1}}
	prev := &Package{Sites: []SiteBoard{{SiteID: 5, Requests: 30, Tokens: 40_000, QuotaUsd: 1,
		Series: []ModelHour{{Hour: hour, Model: "gpt-5", Count: 30, Tokens: 40_000, QuotaUsd: 1}}}}}

	RoundWith(context.Background(), []Target{tgt}, prev, fs)
	if api.dataCalls != 1 {
		t.Fatalf("the hour roll read the usage series %d times, want a fresh read", api.dataCalls)
	}
}

// 打不开的站点（凭据/主密钥失败 → nil Client）：携带上一行标 stale，而不是
// 静默消失；新站点则给一行空的 stale 行。
func TestUnopenableSiteCarriesItsRowStale(t *testing.T) {
	dead := target(3, "失联站", nil)
	fs := &FetchState{}

	prev := &Package{WindowHours: ChartHours, Sites: []SiteBoard{{SiteID: 3, Name: "失联站",
		Up: true, Requests: 42, Tokens: 9_000, QuotaUsd: 1.5}}}
	p := RoundWith(context.Background(), []Target{dead}, prev, fs)
	s := p.Sites[0]
	if s.Up || !s.Stale || s.Requests != 42 || s.Tokens != 9_000 || s.QuotaUsd != 1.5 || s.Name != "失联站" {
		t.Fatalf("carried row = %+v, want previous numbers preserved verbatim and flagged stale", s)
	}

	// 从未见过的新站点：空 stale 行，页面能标出「离线」而不是丢行。
	fresh := RoundWith(context.Background(), []Target{target(9, "新站", nil)}, nil, fs)
	if fresh.Sites[0].SiteID != 9 || !fresh.Sites[0].Stale || fresh.Sites[0].Up {
		t.Fatalf("fresh dead row = %+v, want an empty stale row", fresh.Sites[0])
	}
}

func TestSameContentIgnoresTheStamp(t *testing.T) {
	a := &Package{GeneratedAt: 100, WindowHours: ChartHours, Sites: []SiteBoard{{SiteID: 1, Requests: 5}}}
	b := &Package{GeneratedAt: 900, WindowHours: ChartHours, Sites: []SiteBoard{{SiteID: 1, Requests: 5}}}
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

// 缓存行的 Save/Load/Touch 心跳：内容不变只碰心跳（updated_at 前移），
// 版本与载荷原样；读侧据此分辨「安静但活着」与「死透」。
func TestSaveTouchAndHeartbeat(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), boardRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.BoardCache{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	ctx := context.Background()
	pkg := &Package{GeneratedAt: 1765000000, WindowHours: ChartHours, Sites: []SiteBoard{}}
	if err := Save(ctx, db, pkg); err != nil {
		t.Fatalf("save: %v", err)
	}
	loaded, beat1, ok := Load(ctx, db)
	if !ok || loaded.GeneratedAt != pkg.GeneratedAt {
		t.Fatalf("load = %+v ok=%v, want the saved package", loaded, ok)
	}

	time.Sleep(5 * time.Millisecond) // 心跳前移需要 updated_at 真的动
	if err := Touch(ctx, db); err != nil {
		t.Fatalf("touch: %v", err)
	}
	_, beat2, ok := Load(ctx, db)
	if !ok || !beat2.After(beat1) {
		t.Fatalf("heartbeat did not move: %v -> %v", beat1, beat2)
	}

	// Settled：版本对得上才 unchanged。
	if !Settled("1765000000", loaded) || Settled("1765000001", loaded) || Settled("", loaded) {
		t.Fatalf("settled misjudged")
	}
}

func TestLoadStrictDistinguishesBrokenCacheFromEmpty(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), boardRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.BoardCache{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if pkg, _, ok, err := LoadStrict(context.Background(), db); err != nil || ok || pkg != nil {
		t.Fatalf("empty cache = pkg:%v ok:%v err:%v", pkg, ok, err)
	}
	if err := Save(context.Background(), db, &Package{Sites: []SiteBoard{}}); err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&models.BoardCache{}).Where("id = ?", 1).Update("payload", []byte("{")).Error; err != nil {
		t.Fatal(err)
	}
	if _, _, ok, err := LoadStrict(context.Background(), db); err == nil || ok {
		t.Fatalf("corrupt cache was treated as empty: ok=%v err=%v", ok, err)
	}
}

func TestSaveLeasedRejectsStaleBoardWriter(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), boardRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.BoardCache{}, &syncinfra.WorkerLease{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	lease := syncinfra.NewLease(db, "board-a", syncinfra.LeaseSlotBoard)
	if !lease.Acquire(time.Now().Unix()) {
		t.Fatal("board lease was not acquired")
	}
	ctx := context.Background()
	first := &Package{GeneratedAt: 1, Sites: []SiteBoard{}}
	if err := SaveLeased(ctx, db, first, lease); err != nil {
		t.Fatalf("save under lease: %v", err)
	}
	if err := db.Model(&syncinfra.WorkerLease{}).Where("id = ?", syncinfra.LeaseSlotBoard).
		Update("holder", "board-b").Error; err != nil {
		t.Fatal(err)
	}
	if err := SaveLeased(ctx, db, &Package{GeneratedAt: 2, Sites: []SiteBoard{}}, lease); err == nil {
		t.Fatal("stale board holder overwrote the package")
	}
	loaded, _, ok := Load(ctx, db)
	if !ok || loaded.GeneratedAt != first.GeneratedAt {
		t.Fatalf("stale holder changed saved package: %+v ok=%v", loaded, ok)
	}
}
