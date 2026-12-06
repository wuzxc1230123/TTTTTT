package board

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
)

// 聚合口径是页面对用户的承诺：请求/token 是 quota_data 的 24h 和、金额按
// 站点单位换算、超 Top-N 的模型并入 其他、两个调用都失败的站点保留旧值标
// stale。fakeAPI 是 newapi.PoolAPI 的最小实现，只回答看板用到的两个方法
// （嵌套接口补齐其余）。
type fakeAPI struct {
	newapi.PoolAPI
	stat     newapi.LogStat
	statErr  error
	rows     []newapi.QuotaDataRow
	quotaErr error
}

func (f *fakeAPI) SiteStat(ctx context.Context, q newapi.LogQuery) (newapi.LogStat, error) {
	return f.stat, f.statErr
}

func (f *fakeAPI) QuotaData(ctx context.Context, start, end int64) ([]newapi.QuotaDataRow, error) {
	if f.quotaErr != nil {
		return nil, f.quotaErr
	}
	return f.rows, nil
}

func pool(id int64, name string, api newapi.PoolAPI) *connection.Pool {
	return &connection.Pool{ID: id, Name: name, QuotaPerUnit: 500000, API: api}
}

func TestRoundAggregates(t *testing.T) {
	hour := int64(1_800_000_000) // 任意整点
	up := pool(2, "主站", &fakeAPI{
		stat: newapi.LogStat{Quota: 1_000_000, Rpm: 120, Tpm: 340_000},
		rows: []newapi.QuotaDataRow{
			{CreatedAt: hour, ModelName: "claude-sonnet-4-5", Count: 100, TokenUsed: 90_000, Quota: 400_000},
			{CreatedAt: hour, ModelName: "gpt-5.1", Count: 50, TokenUsed: 40_000, Quota: 300_000},
			{CreatedAt: hour + 3600, ModelName: "claude-sonnet-4-5", Count: 10, TokenUsed: 9_000, Quota: 100_000},
		},
	})
	down := pool(3, "停摆站", &fakeAPI{statErr: fmt.Errorf("down"), quotaErr: fmt.Errorf("down")})

	pkg := RoundWith(context.Background(), nil, []*connection.Pool{up, down}, nil, nil)
	if len(pkg.Sites) != 2 {
		t.Fatalf("sites = %d, want 2", len(pkg.Sites))
	}
	main := findSite(t, pkg, 2)
	if !main.Up || main.Stale {
		t.Fatalf("main site up/stale = %v/%v, want true/false", main.Up, main.Stale)
	}
	if main.Requests != 160 || main.Tokens != 139_000 {
		t.Fatalf("requests/tokens = %d/%d, want 160/139000", main.Requests, main.Tokens)
	}
	// quota = (400000+300000+100000)/500000 = 1.6
	if main.QuotaUsd != 1.6 {
		t.Fatalf("quota_usd = %v, want 1.6", main.QuotaUsd)
	}
	if main.Rpm != 120 || main.Tpm != 340_000 {
		t.Fatalf("rpm/tpm = %d/%d, want 120/340000", main.Rpm, main.Tpm)
	}
	if len(main.Series) != 3 {
		t.Fatalf("series rows = %d, want 3", len(main.Series))
	}
	dead := findSite(t, pkg, 3)
	if dead.Up || !dead.Stale {
		t.Fatalf("dead site up/stale = %v/%v, want false/true", dead.Up, dead.Stale)
	}
	if pkg.Totals.Requests != 160 || pkg.Totals.OnlineAccounts != 0 {
		t.Fatalf("totals = %+v, want requests 160, online 0", pkg.Totals)
	}

	// 停摆站下一轮仍无答案：整行保留并标 stale，数值不归零——先给它一份旧值。
	prev := &Package{Sites: []SiteBoard{{PoolID: 3, Name: "停摆站", Requests: 77, Tokens: 88, QuotaUsd: 9.9}}}
	pkg = RoundWith(context.Background(), nil, []*connection.Pool{down}, prev, nil)
	if len(pkg.Sites) != 1 {
		t.Fatalf("sites = %d, want 1", len(pkg.Sites))
	}
	kept := pkg.Sites[0]
	if kept.PoolID != 3 || kept.Up || !kept.Stale || kept.Requests != 77 || kept.QuotaUsd != 9.9 {
		t.Fatalf("kept site = %+v, want stale down row carrying the old numbers", kept)
	}
}

func TestRoundFoldsModelsBeyondTop(t *testing.T) {
	hour := int64(1_800_000_000)
	rows := make([]newapi.QuotaDataRow, 0, topModels+3)
	for i := 0; i < topModels; i++ {
		rows = append(rows, newapi.QuotaDataRow{CreatedAt: hour, ModelName: fmt.Sprintf("model-%02d", i),
			Count: 1, TokenUsed: 1, Quota: int64(topModels - i)}) // model-00 最贵
	}
	rows = append(rows,
		newapi.QuotaDataRow{CreatedAt: hour, ModelName: "tiny-a", Count: 1, TokenUsed: 1, Quota: 1},
		newapi.QuotaDataRow{CreatedAt: hour, ModelName: "tiny-b", Count: 1, TokenUsed: 1, Quota: 1})
	site := pool(1, "站", &fakeAPI{rows: rows})

	pkg := RoundWith(context.Background(), nil, []*connection.Pool{site}, nil, nil)
	main := findSite(t, pkg, 1)
	names := map[string]bool{}
	for _, m := range main.Series {
		names[m.Model] = true
	}
	if len(names) != topModels+1 {
		t.Fatalf("series models = %v, want %d named + 其他", names, topModels)
	}
	if !names[otherModel] || names["tiny-a"] {
		t.Fatalf("tiny models should fold into %q", otherModel)
	}
}

func TestRoundStatFallbackKeepsCards(t *testing.T) {
	// 站点不认 /api/data/（老版本）：log/stat 独自撑卡片，序列为空，站点不标 stale。
	site := pool(5, "老站", &fakeAPI{
		stat:     newapi.LogStat{Quota: 2_500_000, Rpm: 10, Tpm: 5_000},
		quotaErr: fmt.Errorf("404"),
	})
	pkg := RoundWith(context.Background(), nil, []*connection.Pool{site}, nil, nil)
	main := findSite(t, pkg, 5)
	if !main.Up || main.Stale {
		t.Fatalf("up/stale = %v/%v, want true/false", main.Up, main.Stale)
	}
	if main.QuotaUsd != 5 || main.Requests != 0 || len(main.Series) != 0 {
		t.Fatalf("fallback cards = %+v, want quota 5, no requests, no series", main)
	}
}

func TestPackageJSONRoundTrip(t *testing.T) {
	pkg := Package{GeneratedAt: 1_800_000_000, WindowHours: WindowHours,
		Sites: []SiteBoard{{PoolID: 1, Name: "站", Up: true, Requests: 3, Tokens: 4, QuotaUsd: 1.5,
			Rpm: 7, Tpm: 8, OnlineAccounts: 9,
			Series: []ModelHour{{Hour: 1, Model: "gpt-5.1", Count: 1, Tokens: 2, QuotaUsd: 0.5}}}},
		Totals: Totals{Requests: 3}}
	raw, err := json.Marshal(pkg)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back Package
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if back.Sites[0].QuotaUsd != 1.5 || back.Sites[0].Series[0].Model != "gpt-5.1" ||
		back.GeneratedAt != pkg.GeneratedAt || back.Totals.Requests != 3 {
		t.Fatalf("round trip lost data: %+v", back)
	}
	// 前端契约字段名固定（check:api 以 json tag 为准），钉住关键几个。
	for _, key := range []string{`"generated_at"`, `"window_hours"`, `"pool_id"`, `"online_accounts"`, `"quota_usd"`, `"daily"`} {
		if !strings.Contains(string(raw), key) {
			t.Fatalf("package json missing %s", key)
		}
	}
}

func TestRoundSlicesHourlyAndDaily(t *testing.T) {
	// 天/周粒度的时间轴（对齐 new-api 看板）从同一份 29 天抓取里切出来：
	// 卡片与小时序列只算近 24 小时的桶，天序列按本地日历日聚全部数据。
	now := time.Now()

	thisHour := now.Truncate(time.Hour)
	oldDay := midnight(now.AddDate(0, 0, -3))
	site := pool(7, "站", &fakeAPI{rows: []newapi.QuotaDataRow{
		{CreatedAt: thisHour.Unix(), ModelName: "claude-sonnet-4-5", Count: 10, TokenUsed: 100, Quota: 500_000},
		{CreatedAt: thisHour.Unix(), ModelName: "gpt-5.1", Count: 5, TokenUsed: 50, Quota: 250_000},
		{CreatedAt: thisHour.Add(-2 * time.Hour).Unix(), ModelName: "claude-sonnet-4-5", Count: 1, TokenUsed: 1, Quota: 100},
		{CreatedAt: oldDay.Add(5 * time.Hour).Unix(), ModelName: "claude-sonnet-4-5", Count: 40, TokenUsed: 400, Quota: 400_000},
		{CreatedAt: oldDay.Add(6 * time.Hour).Unix(), ModelName: "gpt-5.1", Count: 20, TokenUsed: 200, Quota: 200_000},
	}})

	pkg := RoundWith(context.Background(), nil, []*connection.Pool{site}, nil, nil)
	main := findSite(t, pkg, 7)

	// 卡片：只有近 24 小时桶计入（10+5+1 次，500000+250000+100 quota）
	if main.Requests != 16 {
		t.Fatalf("requests = %d, want 16 (24h only)", main.Requests)
	}
	if main.QuotaUsd != 1.5002 {
		t.Fatalf("quota_usd = %v, want 1.5002", main.QuotaUsd)
	}
	// 小时序列：只有 24h 窗口的两根
	if len(main.Series) != 3 {
		t.Fatalf("series rows = %d, want 3", len(main.Series))
	}
		// 天序列：全部对齐本地零点（凌晨 00:00–01:59 时 -2h 落在昨天，多出一个昨日桶）
		prev2h := thisHour.Add(-2 * time.Hour)
		wantToday := midnight(now).Unix()
		wantPrev2hDay := midnight(prev2h).Unix()
		wantOld := oldDay.Unix()
		wantDaily := 4
		if wantPrev2hDay != wantToday {
			wantDaily = 5
		}
		if len(main.Daily) != wantDaily {
			t.Fatalf("daily rows = %d, want %d", len(main.Daily), wantDaily)
		}
		for _, d := range main.Daily {
			if d.Hour != wantToday && d.Hour != wantPrev2hDay && d.Hour != wantOld {
				t.Fatalf("daily bucket %d not aligned to local midnight (%d/%d/%d)", d.Hour, wantToday, wantPrev2hDay, wantOld)
			}
		}
	var todayClaude, oldTotal float64
	for _, d := range main.Daily {
		if d.Hour == wantToday && d.Model == "claude-sonnet-4-5" {
			todayClaude = d.QuotaUsd
		}
		if d.Hour == wantOld {
			oldTotal += d.QuotaUsd
		}
	}
	if todayClaude < 0.999 || todayClaude > 1.001 || oldTotal < 1.199 || oldTotal > 1.201 {
		t.Fatalf("daily usd today-claude=%v old-total=%v, want 1.0/1.2", todayClaude, oldTotal)
	}
	// 停摆站整行续传时天序列也一并保留
	prev := &Package{Sites: []SiteBoard{{PoolID: 3, Name: "停摆站", Daily: []ModelHour{{Hour: wantOld, Model: "gpt-5.1", QuotaUsd: 2}}}}}
	down := pool(3, "停摆站", &fakeAPI{statErr: fmt.Errorf("down"), quotaErr: fmt.Errorf("down")})
	pkg = RoundWith(context.Background(), nil, []*connection.Pool{down}, prev, nil)
	if len(pkg.Sites[0].Daily) != 1 || pkg.Sites[0].Daily[0].QuotaUsd != 2 {
		t.Fatalf("stale carry lost daily: %+v", pkg.Sites[0].Daily)
	}
}

func TestRoundHourlySeriesReaches48h(t *testing.T) {
	// 小时序列铺到近 48 小时（页面的 24/36/48 小时档），卡片仍只算近 24
	// 小时的桶：30 小时前的消耗进序列、不进卡片。
	now := time.Now()
	thisHour := now.Truncate(time.Hour)
	oldHour := thisHour.Add(-30 * time.Hour)
	site := pool(8, "站", &fakeAPI{rows: []newapi.QuotaDataRow{
		{CreatedAt: thisHour.Unix(), ModelName: "gpt-5.1", Count: 2, TokenUsed: 20, Quota: 100_000},
		{CreatedAt: oldHour.Unix(), ModelName: "gpt-5.1", Count: 9, TokenUsed: 90, Quota: 450_000},
	}})

	pkg := RoundWith(context.Background(), nil, []*connection.Pool{site}, nil, nil)
	main := findSite(t, pkg, 8)

	// 卡片：近 24 小时切片，只有当前桶
	if main.Requests != 2 || main.Tokens != 20 {
		t.Fatalf("requests/tokens = %d/%d, want 2/20 (24h slice only)", main.Requests, main.Tokens)
	}
	if main.QuotaUsd != 0.2 {
		t.Fatalf("quota_usd = %v, want 0.2", main.QuotaUsd)
	}
	// 小时序列：24h 外的 30h 前的桶也在
	if len(main.Series) != 2 {
		t.Fatalf("series rows = %d, want 2 (chart window is 48h)", len(main.Series))
	}
	sawOld := false
	for _, m := range main.Series {
		if m.Hour == oldHour.Unix() && m.Count == 9 {
			sawOld = true
		}
	}
	if !sawOld {
		t.Fatalf("30h-old bucket missing from series: %+v", main.Series)
	}
	if pkg.WindowHours != ChartHours {
		t.Fatalf("window_hours = %d, want %d", pkg.WindowHours, ChartHours)
	}
}

func TestRoundKeepsSubCentAmounts(t *testing.T) {
	// 150 quota 在 500000 单位下只有 $0.0003——两位小数曾把它抹成 $0.00，
	// 卡片读零、图表零高。金额精度钉在 6 位。
	hour := time.Now().Truncate(time.Hour).Unix()
	site := pool(9, "站", &fakeAPI{rows: []newapi.QuotaDataRow{
		{CreatedAt: hour, ModelName: "gpt-test", Count: 3, TokenUsed: 9, Quota: 150},
	}})

	pkg := RoundWith(context.Background(), nil, []*connection.Pool{site}, nil, nil)
	main := findSite(t, pkg, 9)
	if main.QuotaUsd != 0.0003 {
		t.Fatalf("quota_usd = %v, want 0.0003", main.QuotaUsd)
	}
	if len(main.Series) != 1 || main.Series[0].QuotaUsd != 0.0003 {
		t.Fatalf("series = %+v, want one $0.0003 bucket", main.Series)
	}
	if pkg.Totals.QuotaUsd != 0.0003 {
		t.Fatalf("totals quota_usd = %v, want 0.0003", pkg.Totals.QuotaUsd)
	}
}

func findSite(t *testing.T, pkg *Package, id int64) SiteBoard {
	t.Helper()
	for _, s := range pkg.Sites {
		if s.PoolID == id {
			return s
		}
	}
	t.Fatalf("site %d not in package", id)
	return SiteBoard{}
}
