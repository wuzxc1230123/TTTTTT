package requestlog

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/connection"
)

// The read side, on an in-memory database: who sees which batches, how the
// main table filters and pages, and how the detail walks its keyset pages
// without repeating or skipping a row. Every stored row is a consume log —
// the only type the sync keeps.

func seedSupply(t *testing.T, db *gorm.DB, id, owner, admin int, label string, typ, status int, modelsList string) {
	t.Helper()
	s := models.Supply{OwnerUserId: owner, AdminId: admin, Label: label, Type: typ, Status: status, Models: modelsList}
	s.Id = id
	if err := db.Create(&s).Error; err != nil {
		t.Fatalf("seed supply %d: %v", id, err)
	}
}

func seedChannel(t *testing.T, db *gorm.DB, id, supply, admin, owner int, name string, deleted bool) {
	t.Helper()
	c := models.Channel{Id: id, OwnerUserId: owner, AdminId: admin, SupplyId: &supply, Name: name, WantStatus: 1}
	if err := db.Create(&c).Error; err != nil {
		t.Fatalf("seed channel %d: %v", id, err)
	}
	if deleted {
		if err := db.Exec("UPDATE nasub_channel SET deleted_at = ? WHERE id = ?", int64(1700000000000), id).Error; err != nil {
			t.Fatalf("soft-delete channel %d: %v", id, err)
		}
	}
}

func seedHour(t *testing.T, db *gorm.DB, supply, hour, channel, owner, requests, quota int64) {
	t.Helper()
	h := models.RequestLogHour{SupplyId: supply, Hour: hour, ChannelId: channel, OwnerUserId: owner,
		Requests: requests, Quota: quota, UseTimeSum: requests * 3,
		FirstAt: hour, LastAt: hour + 600}
	if err := db.Create(&h).Error; err != nil {
		t.Fatalf("seed hour %d/%d: %v", supply, hour, err)
	}
}

func seedLog(t *testing.T, db *gorm.DB, pool, at, logID, supply, channel, owner int64, model string, quota int64) {
	t.Helper()
	r := models.RequestLog{PoolId: pool, CreatedAt: at, LogId: logID, SupplyId: supply, ChannelId: channel,
		OwnerUserId: owner, Type: models.RequestLogConsume, ModelName: model, Quota: quota,
		PromptTokens: 10, CompletionTokens: 5, UseTime: 2}
	if err := db.Create(&r).Error; err != nil {
		t.Fatalf("seed log %d: %v", logID, err)
	}
}

// hourBase is an hour-aligned instant (1_800_000_000 = 3600 × 500000) the read
// tests hang their ranges on.
const hourBase = 1_800_000_000

func statusOf(t *testing.T, err error) int {
	t.Helper()
	var ce *connection.Error
	if errors.As(err, &ce) {
		return ce.Status
	}
	t.Fatalf("error = %v, want a *connection.Error", err)
	return 0
}

func TestSuppliesListsBatchesWithActivityInTheRange(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	H := int64(hourBase)
	seedSupply(t, db, 1, 9, 5, "alpha", 1, 1, "gpt-x,gpt-y")
	seedSupply(t, db, 2, 10, 5, "beta", 1, 2, "gpt-x")
	seedSupply(t, db, 3, 11, 6, "gamma", 2, 1, "gpt-z") // 时间范围内没有请求
	seedSupply(t, db, 4, 12, 5, "delta", 1, 1, "gpt-x") // 请求都在范围之外
	seedChannel(t, db, 10001, 1, 5, 9, "alpha-1", false)
	seedChannel(t, db, 10002, 1, 5, 9, "alpha-gone", true) // 渠道已删：它产生的请求仍在批次的历史里
	seedChannel(t, db, 10003, 2, 5, 10, "beta-1", false)
	if err := db.Exec(`INSERT INTO sys_user (user_id, username) VALUES (9, 'alice'), (10, 'bob')`).Error; err != nil {
		t.Fatalf("seed users: %v", err)
	}
	seedHour(t, db, 1, H, 10001, 9, 10, 5_000_000)
	seedHour(t, db, 1, H+3600, 10002, 9, 5, 1_000_000)
	seedHour(t, db, 2, H, 10003, 10, 20, 9_000_000)
	seedHour(t, db, 4, H-7200, 10004, 12, 99, 99_000_000) // 范围外

	page, err := Supplies(ctx, db, SuppliesQuery{Start: H, End: H + 7200, QuotaPerUnit: 5_000_000})
	if err != nil {
		t.Fatalf("supplies: %v", err)
	}
	if page.Count != 2 || len(page.List) != 2 {
		t.Fatalf("count = %d / %d rows, want the 2 batches with activity", page.Count, len(page.List))
	}
	first, second := page.List[0], page.List[1]
	if first.SupplyID != 2 || second.SupplyID != 1 {
		t.Fatalf("order = %d then %d, want the most consumed batch first", first.SupplyID, second.SupplyID)
	}
	if second.Label != "alpha" || second.Requests != 15 || second.Channels != 2 ||
		second.Quota != 6_000_000 || second.Used != 1.2 || second.AvgUseTime != 3 || second.OwnerName != "alice" ||
		second.FirstAt != H || second.LastAt != H+4200 {
		t.Fatalf("alpha row = %+v", second)
	}
	if len(second.Names) != 1 || second.Names[0] != "alpha-1" {
		t.Fatalf("alpha names = %v, want the live channel's pushed name only", second.Names)
	}
	if page.Total.Supplies != 2 || page.Total.Requests != 35 || page.Total.Channels != 3 || page.Total.Used != 3.0 {
		t.Fatalf("totals = %+v", page.Total)
	}

	// 站点单位未知时美元列答 0，而不是拿一个猜的单位去除。
	page, err = Supplies(ctx, db, SuppliesQuery{Start: H, End: H + 7200})
	if err != nil || page.List[0].Used != 0 || page.List[0].Quota != 9_000_000 {
		t.Fatalf("without a unit: %+v err=%v", page.List, err)
	}
}

func TestSuppliesScopeAndFilters(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	H := int64(hourBase)
	seedSupply(t, db, 1, 9, 5, "alpha", 1, 1, "gpt-x,gpt-y")
	seedSupply(t, db, 2, 10, 5, "beta", 1, 2, "gpt-x")
	seedSupply(t, db, 3, 11, 6, "gamma", 2, 1, "gpt-z")
	seedChannel(t, db, 10001, 1, 5, 9, "alpha-1", false)
	seedChannel(t, db, 10003, 2, 5, 10, "beta-1", false)
	seedChannel(t, db, 10004, 3, 6, 11, "gamma-1", false)
	seedHour(t, db, 1, H, 10001, 9, 10, 100)
	seedHour(t, db, 2, H, 10003, 10, 20, 200)

	run := func(q SuppliesQuery) []int {
		t.Helper()
		q.Start, q.End = H, H+7200
		page, err := Supplies(ctx, db, q)
		if err != nil {
			t.Fatalf("supplies %+v: %v", q, err)
		}
		if q.PageSize <= 0 && page.Count != len(page.List) {
			t.Fatalf("count %d but %d rows listed", page.Count, len(page.List))
		}
		out := make([]int, 0, len(page.List))
		for _, r := range page.List {
			out = append(out, r.SupplyID)
		}
		return out
	}
	eq := func(name string, got []int, want ...int) {
		t.Helper()
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("%s = %v, want %v", name, got, want)
		}
	}

	base := SuppliesQuery{QuotaPerUnit: 1}
	eq("all", run(base), 2, 1)
	q := base
	q.Scope = Scope{UserID: 9} // 一个供应商
	eq("one owner", run(q), 1)
	q.Scope = Scope{AdminID: 5} // 自建链：链上渠道的归属人
	eq("own chain", run(q), 2, 1)
	q.Scope = Scope{AdminID: 6} // 链上唯一的批次没有请求
	eq("own chain, no activity", run(q))
	q.Scope = Scope{AdminID: 99} // 链上没有任何人
	eq("own chain, nobody", run(q))
	q.Scope = Scope{UserIDs: []int64{10, 11}} // 总代的家族
	eq("family", run(q), 2)

	q = base
	q.OwnerIDs = []int64{9} // 按人：与可见集取交集
	eq("person filter", run(q), 1)
	q = base
	q.Scope, q.OwnerIDs = Scope{UserID: 10}, []int64{9}
	eq("person outside the scope", run(q))

	q = base
	q.Label = "bet"
	eq("label", run(q), 2)
	q = base
	q.Type = 2
	eq("type", run(q))
	q = base
	q.Status = 2
	eq("status", run(q), 2)
	q = base
	q.Type, q.Status = 1, 1
	eq("type and status", run(q), 1)

	// 分页切的是排好序的行；count 是筛选后的全部，不是本页。
	q = base
	q.PageSize = 1
	eq("page 1", run(q), 2)
	q.PageIndex = 2
	eq("page 2", run(q), 1)
	q.PageIndex = 9
	eq("past the end", run(q))
	// 不分页：排好序的全部行（run 只在它自己的拷贝上填时间范围）。
	q = base
	q.Start, q.End = H, H+7200
	page, err := Supplies(ctx, db, q)
	if err != nil || page.Count != 2 || len(page.List) != 2 || page.List[0].SupplyID != 2 {
		t.Fatalf("without paging: count %d, %d rows, err %v", page.Count, len(page.List), err)
	}

	for _, tc := range []struct {
		name       string
		start, end int64
		model      string
		want       int
	}{
		{"inverted", H + 10, H, "", 400},
		{"missing start", 0, H, "", 400},
		{"wider than the retention", H, H + 16*day, "", 400},
		{"by model, wider than the retention", H, H + 16*day, "gpt-x", 400},
	} {
		q = base
		q.Start, q.End, q.Model = tc.start, tc.end, tc.model
		_, err := Supplies(ctx, db, q)
		if got := statusOf(t, err); got != tc.want {
			t.Fatalf("%s: status %d, want %d", tc.name, got, tc.want)
		}
	}
	// 上限只有一个数：整段保留期一次查得完，按模型时不再更短。
	for _, model := range []string{"", "gpt-x"} {
		q = base
		q.Start, q.End, q.Model = H, H+int64(MaxKeepDays)*day, model
		if _, err := Supplies(ctx, db, q); err != nil {
			t.Fatalf("the whole retention in one query (model %q): %v", model, err)
		}
	}
}

func TestSuppliesByModelReadsTheDetail(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	H := int64(hourBase)
	seedSupply(t, db, 1, 9, 5, "alpha", 1, 1, "gpt-x,gpt-y")
	seedSupply(t, db, 2, 10, 5, "beta", 1, 1, "gpt-x")
	for i := int64(0); i < 3; i++ {
		seedLog(t, db, 7, H+100+i, 10+i, 1, 10001, 9, "gpt-x", 100)
	}
	seedLog(t, db, 7, H+200, 20, 1, 10001, 9, "gpt-x", 0) // 缓存命中的请求：不要钱也是一次请求
	for i := int64(0); i < 2; i++ {
		seedLog(t, db, 7, H+300+i, 30+i, 1, 10001, 9, "gpt-y", 7)
	}
	// 小时汇总里另有数字：按模型时必须无视它，只认明细。
	seedHour(t, db, 1, H, 10001, 9, 1000, 999_999)
	seedHour(t, db, 2, H, 10003, 10, 1000, 999_999) // beta 没有该模型的明细行

	page, err := Supplies(ctx, db, SuppliesQuery{Start: H, End: H + 7200, Model: " gpt-x ", QuotaPerUnit: 100})
	if err != nil {
		t.Fatalf("supplies: %v", err)
	}
	if !page.ByModel || page.Count != 1 || len(page.List) != 1 {
		t.Fatalf("by model: %+v count=%d", page, page.Count)
	}
	r := page.List[0]
	if r.SupplyID != 1 || r.Requests != 4 || r.Quota != 300 || r.Used != 3 || r.Channels != 1 ||
		r.FirstAt != H+100 || r.LastAt != H+200 {
		t.Fatalf("by-model row = %+v, want the 4 gpt-x detail rows of alpha", r)
	}
	// 批次的模型清单里没有这个模型：直接没有它。
	page, err = Supplies(ctx, db, SuppliesQuery{Start: H, End: H + 7200, Model: "gpt-z"})
	if err != nil || page.Count != 0 || page.List == nil {
		t.Fatalf("unknown model: %+v err=%v", page, err)
	}
}

func TestLogsWalkKeysetPagesWithoutGapsOrRepeats(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	base := int64(hourBase)
	seedSupply(t, db, 1, 9, 5, "alpha", 1, 1, "gpt-x")
	seedChannel(t, db, 10001, 1, 5, 9, "alpha-1", false)
	seedChannel(t, db, 10003, 1, 5, 9, "alpha-gone", true)
	// 同一秒两行、分属两个站点（每个站点的日志 id 都从 1 起）——排序键
	// 必须把站点也算上，续页才不会在并列处重复或漏行。
	for i := 0; i < 30; i++ {
		seedLog(t, db, int64(7+i%2), base+int64(i/2), int64(100+i), 1, 10001, 9, "gpt-x", 10)
	}
	seedLog(t, db, 7, base+1000, 900, 1, 10001, 9, "gpt-y", 0)
	seedLog(t, db, 7, base+1001, 901, 1, 10003, 9, "gpt-y", 7)   // 已删渠道的行
	seedLog(t, db, 7, base+1002, 902, 2, 10009, 10, "gpt-x", 10) // 别的批次

	q := LogsQuery{SupplyID: 1, Start: base, End: base + 7200, Limit: 10, QuotaPerUnit: 10}
	seen := map[[3]int64]bool{}
	pages := 0
	for {
		page, err := Logs(ctx, db, q)
		if err != nil {
			t.Fatalf("page %d: %v", pages, err)
		}
		pages++
		if len(page.List) == 0 {
			t.Fatalf("page %d is empty with a cursor to follow", pages)
		}
		for i, r := range page.List {
			key := [3]int64{r.CreatedAt, r.LogID, r.PoolID}
			if seen[key] {
				t.Fatalf("row %v repeated on page %d", key, pages)
			}
			seen[key] = true
			if i > 0 { // 时间倒序；同一秒内按 (log_id, pool_id) 倒序
				p := page.List[i-1]
				if p.CreatedAt < r.CreatedAt ||
					(p.CreatedAt == r.CreatedAt && (p.LogID < r.LogID || (p.LogID == r.LogID && p.PoolID <= r.PoolID))) {
					t.Fatalf("page %d out of order: %+v before %+v", pages, p, r)
				}
			}
			if r.Quota == 10 && (r.Type != models.RequestLogConsume || r.Used != 1 || r.PromptTokens != 10 ||
				r.CompletionTokens != 5 || r.UseTime != 2 || r.ModelName != "gpt-x") {
				t.Fatalf("row = %+v", r)
			}
		}
		if page.Next == nil {
			break
		}
		q.Cursor = *page.Next
		if pages > 10 {
			t.Fatalf("paging does not end")
		}
	}
	if len(seen) != 32 || pages != 4 {
		t.Fatalf("walked %d rows in %d pages, want 32 rows in 4 pages", len(seen), pages)
	}

	// 已删渠道的行也带着它当时的推送名。
	one, err := Logs(ctx, db, LogsQuery{SupplyID: 1, Start: base, End: base + 7200, Model: "gpt-y", QuotaPerUnit: 10})
	if err != nil || len(one.List) != 2 || one.List[0].LogID != 901 || one.List[0].ChannelName != "alpha-gone" || one.List[0].Used != 0.7 {
		t.Fatalf("the deleted channel's rows = %+v err=%v", one, err)
	}

	// 人 → 主表 → 明细：批次不在可见范围内时查不到，且不确认它是否存在。
	// 自建链上还没有任何渠道的管理员（可见集解析为空）同样什么都没有：
	// 空集不能落成「不加过滤」。
	baseQ := LogsQuery{SupplyID: 1, Start: base, End: base + 7200}
	for _, scope := range []Scope{{UserID: 10}, {AdminID: 6}, {AdminID: 99}, {UserIDs: []int64{10}}} {
		lq := baseQ
		lq.Scope = scope
		if _, err := Logs(ctx, db, lq); statusOf(t, err) != 404 {
			t.Fatalf("scope %+v: status %v, want 404", scope, err)
		}
	}
	for _, scope := range []Scope{{UserID: 9}, {AdminID: 5}, {}} {
		lq := baseQ
		lq.Scope = scope
		page, err := Logs(ctx, db, lq)
		if err != nil || len(page.List) != 20 || page.Next == nil {
			t.Fatalf("scope %+v: %d rows err=%v", scope, len(page.List), err)
		}
	}

	// 筛选：模型 / 渠道，以及它们叠加。
	filters := []LogsQuery{
		{Model: "gpt-y"},
		{ChannelID: 10003},
		{Model: "gpt-y", ChannelID: 10003},
		{ChannelID: 10009}, // 别的批次的渠道：这里没有它的行
	}
	want := []int{2, 1, 1, 0}
	for i, f := range filters {
		lq := baseQ
		lq.Model, lq.ChannelID = f.Model, f.ChannelID
		page, err := Logs(ctx, db, lq)
		if err != nil || len(page.List) != want[i] {
			t.Fatalf("filter %+v: %d rows err=%v, want %d", f, len(page.List), err, want[i])
		}
	}

	// limit 封顶 200：要得再多也只给这么多。
	big := LogsQuery{SupplyID: 1, Start: base, End: base + 7200, Limit: 5000}
	page, err := Logs(ctx, db, big)
	if err != nil || len(page.List) != 32 {
		t.Fatalf("limit 5000: %d rows err=%v", len(page.List), err)
	}

	for _, tc := range []struct {
		name string
		q    LogsQuery
		want int
	}{
		{"no batch", LogsQuery{Start: base, End: base + 10}, 400},
		{"inverted range", LogsQuery{SupplyID: 1, Start: base + 10, End: base}, 400},
		{"too wide", LogsQuery{SupplyID: 1, Start: base, End: base + 16*day}, 400},
		{"no such batch", LogsQuery{SupplyID: 999, Start: base, End: base + 10}, 404},
	} {
		if _, err := Logs(ctx, db, tc.q); statusOf(t, err) != tc.want {
			t.Fatalf("%s: status %v, want %d", tc.name, err, tc.want)
		}
	}
}
