package requestlog

import (
	"context"
	"errors"
	"testing"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/connection"
)

// The read side, on an in-memory database: who sees which rows, how the flat
// detail filters, and how the keyset pages are walked without repeating or
// skipping a row. Every stored row is a consume log — the only type the sync
// keeps.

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

	// 指名批次的钻取：批次不在可见范围内时查不到，且不确认它是否存在。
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
		{"inverted range", LogsQuery{SupplyID: 1, Start: base + 10, End: base}, 400},
		{"too wide", LogsQuery{SupplyID: 1, Start: base, End: base + 16*day}, 400},
		{"inverted range, flat", LogsQuery{Start: base + 10, End: base}, 400},
		{"no such batch", LogsQuery{SupplyID: 999, Start: base, End: base + 10}, 404},
	} {
		if _, err := Logs(ctx, db, tc.q); statusOf(t, err) != tc.want {
			t.Fatalf("%s: status %v, want %d", tc.name, err, tc.want)
		}
	}
}

// TestLogsFlatAcrossBatches is the page's main read: no batch named, every
// visible batch's rows in the range walked newest first, each row carrying
// its batch (label, channel group) and its owner. Filters narrow it; a scope
// that covers nobody answers an empty page — the flat read has no batch to
// 404 about.
func TestLogsFlatAcrossBatches(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	base := int64(hourBase)
	seedSupply(t, db, 1, 9, 5, "alpha", 1, 1, "gpt-x")
	seedSupply(t, db, 2, 10, 5, "beta", 1, 1, "gpt-x")
	seedSupply(t, db, 3, 11, 6, "gamma", 1, 1, "gpt-z")
	// alpha 挂在分组 30 下：分组名读侧补，批次没挂组就留空。
	if err := db.Exec("UPDATE nasub_supply SET group_id = ? WHERE id = ?", 30, 1).Error; err != nil {
		t.Fatalf("attach alpha to a group: %v", err)
	}
	g := models.ChannelGroup{Name: "fast", ChannelType: 1}
	g.Id = 30
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("seed group 30: %v", err)
	}
	seedChannel(t, db, 10001, 1, 5, 9, "alpha-1", false)
	seedChannel(t, db, 10003, 2, 5, 10, "beta-1", false)
	seedChannel(t, db, 10009, 3, 6, 11, "gamma-1", false)
	if err := db.Exec(`INSERT INTO sys_user (user_id, username) VALUES (9, 'alice'), (10, 'bob')`).Error; err != nil {
		t.Fatalf("seed users: %v", err)
	}
	// 两个批次交替落行，同一秒也来一对（排序键跨批次仍然不重不漏）。
	for i := 0; i < 6; i++ {
		supply := int64(1 + i%2)
		channel, owner := int64(10001), int64(9)
		if supply == 2 {
			channel, owner = 10003, 10
		}
		seedLog(t, db, 7, base+int64(i/2), int64(100+i), supply, channel, owner, "gpt-x", 10)
	}
	// gamma 的一行：在范围内、归属人 11（不在 sys_user 里，显示名留空）。
	seedLog(t, db, 9, base+100, 200, 3, 10009, 11, "gpt-z", 10)

	// 平铺一页：可见批次（此处=全部）的行都到，时间倒序；行带着批次、
	// 分组与归属人。
	page, err := Logs(ctx, db, LogsQuery{Start: base, End: base + 7200, Limit: 4, QuotaPerUnit: 10})
	if err != nil || len(page.List) != 4 || page.Next == nil {
		t.Fatalf("flat page: %d rows err=%v", len(page.List), err)
	}
	if got := page.List[0]; got.SupplyID != 3 || got.SupplyLabel != "gamma" || got.GroupName != "" ||
		got.OwnerUserID != 11 || got.OwnerName != "" || got.Used != 1 || got.LogID != 200 {
		t.Fatalf("first row = %+v", got)
	}
	if got := page.List[1]; got.SupplyID != 2 || got.SupplyLabel != "beta" || got.GroupName != "" ||
		got.OwnerName != "bob" || got.ChannelName != "beta-1" {
		t.Fatalf("second row = %+v", got)
	}
	if got := page.List[2]; got.SupplyID != 1 || got.SupplyLabel != "alpha" || got.GroupName != "fast" ||
		got.OwnerName != "alice" || got.ChannelName != "alpha-1" {
		t.Fatalf("third row = %+v", got)
	}

	// 游标跨批次续页：走完整个范围不重不漏。
	q := LogsQuery{Start: base, End: base + 7200, Limit: 4}
	seen := map[[3]int64]bool{}
	rows := 0
	for {
		page, err := Logs(ctx, db, q)
		if err != nil {
			t.Fatalf("flat page: %v", err)
		}
		for _, r := range page.List {
			key := [3]int64{r.CreatedAt, r.LogID, r.PoolID}
			if seen[key] {
				t.Fatalf("row %v repeated", key)
			}
			seen[key] = true
		}
		rows += len(page.List)
		if page.Next == nil {
			break
		}
		q.Cursor = *page.Next
		if rows > 100 {
			t.Fatalf("paging does not end")
		}
	}
	if len(seen) != rows || rows != 7 { // 两个批次的 6 行 + gamma 的一行
		t.Fatalf("walked %d rows (%d unique), want 7", rows, len(seen))
	}

	// 可见集：一个人只见自己的批次，自建链按渠道归属解析；链上没有任何人
	// 是空页，不是 404——平铺读没有批次可指名。
	for _, tc := range []struct {
		scope Scope
		want  int
	}{
		{Scope{UserID: 9}, 3},
		{Scope{UserID: 10}, 3},
		{Scope{UserIDs: []int64{9, 10}}, 6}, // 总代的家族
		{Scope{AdminID: 5}, 6},              // 自建链：链上渠道的归属人
		{Scope{AdminID: 6}, 1},              // gamma 的链
		{Scope{AdminID: 99}, 0},             // 链上没有任何人：空页
	} {
		page, err := Logs(ctx, db, LogsQuery{Start: base, End: base + 7200, Scope: tc.scope})
		if err != nil || len(page.List) != tc.want {
			t.Fatalf("scope %+v: %d rows err=%v, want %d", tc.scope, len(page.List), err, tc.want)
		}
	}

	// 筛选：按批次标识、按模型、按渠道；家族可见集（自己 + 子供应商）。
	for _, tc := range []struct {
		name    string
		scope   Scope
		label   string
		model   string
		channel int64
		want    int
	}{
		{"label", Scope{}, "alp", "", 0, 3},
		{"label outside the scope", Scope{UserID: 10}, "gamma", "", 0, 0}, // gamma 行归属 11，不在 10 的可见集
		{"label hit nothing", Scope{}, "no-such", "", 0, 0},
		{"model", Scope{}, "", "gpt-z", 0, 1},
		{"family scope", Scope{UserIDs: []int64{9, 10}}, "", "", 0, 6},
		{"channel", Scope{}, "", "", 10001, 3},
	} {
		q := LogsQuery{Start: base, End: base + 7200, Scope: tc.scope,
			Label: tc.label, Model: tc.model, ChannelID: tc.channel}
		page, err := Logs(ctx, db, q)
		if err != nil || len(page.List) != tc.want {
			t.Fatalf("%s: %d rows err=%v, want %d", tc.name, len(page.List), err, tc.want)
		}
	}

	// 钻取旧路径还在：指名批次时行同样带着批次与归属人。
	one, err := Logs(ctx, db, LogsQuery{SupplyID: 1, Start: base, End: base + 7200, Limit: 2})
	if err != nil || len(one.List) != 2 || one.List[0].SupplyLabel != "alpha" ||
		one.List[0].GroupName != "fast" || one.List[0].OwnerName != "alice" {
		t.Fatalf("pinned batch rows = %+v err=%v", one.List, err)
	}
}
