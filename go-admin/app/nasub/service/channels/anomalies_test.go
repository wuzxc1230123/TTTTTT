package channels

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/glebarez/sqlite"
	jwtsdk "github.com/go-admin-team/go-admin-core/v2/sdk"
	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
	"gorm.io/gorm"
)

// 同步异常台账：检测（消耗变少 / 站点模型超出配置 / 远端已删 / 换钥未送达）、
// 类别映射、指纹去重（复现只涨次数与最近时间）与台账列表（可见集收窄、归属
// 人解析、时间/批次/渠道/类别筛选）。

var anomalyDBRun atomic.Int64

func anomalyDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), anomalyDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.ChannelAnomaly{}, &models.Channel{}, &models.Supply{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// 台账列表按 user_id 解析归属人：最小 sys_user 表即可。
	if err := db.Exec(`CREATE TABLE sys_user (user_id INTEGER PRIMARY KEY, username TEXT)`).Error; err != nil {
		t.Fatalf("create sys_user: %v", err)
	}
	return db
}

func anomalyMapping(id int, cachedQuota float64, specModels string) Mapping {
	cached := cachedQuota
	spec := ""
	if specModels != "" {
		spec = `{"type":1,"models":"` + specModels + `","group":"默认分组"}`
	}
	return Mapping{ChannelID: id, Name: "客户A-20260101-000000-abcd", Label: "客户A",
		CachedUsedQuota: &cached, Spec: json.RawMessage(spec),
		OwnerUserID: 7, OwnerUsername: "gys", AdminID: 7, AdminUsername: "staff",
		Placements: []Placement{{PoolID: 9, NewAPIID: 501, State: "created"}}}
}

// 消耗变少：本轮 merged 消耗低于上次落库读数 → 记 quota_drop，证据带
// old/new；持平或上涨不记；从未同步过（cached 为 nil）没有可比对象，不记。
func TestAnomalyWatcherQuotaDrop(t *testing.T) {
	w := NewAnomalyWatcher(&connection.Pool{ID: 9, Name: "本地测试站"}, 9, nil)
	w.Watch(anomalyMapping(1, 100, "m-a"), 50) // 掉了
	w.Watch(anomalyMapping(2, 100, "m-a"), 120)
	w.Watch(anomalyMapping(3, 100, "m-a"), 100)
	none := anomalyMapping(4, 0, "m-a")
	none.CachedUsedQuota = nil
	w.Watch(none, 999)
	if len(w.anoms) != 1 {
		t.Fatalf("candidates = %d; want the single drop", len(w.anoms))
	}
	a := w.anoms[0]
	if a.Kind != AnomalyQuotaDrop || a.ChannelId != 1 || a.PoolName != "本地测试站" {
		t.Fatalf("anomaly = %s channel %d pool %q", a.Kind, a.ChannelId, a.PoolName)
	}
	if a.GroupName != "默认分组" {
		t.Fatalf("quota_drop group = %q; want the spec's frozen group (both kinds snapshot it)", a.GroupName)
	}
	var detail struct {
		Old float64 `json:"old"`
		New int64   `json:"new"`
	}
	if err := json.Unmarshal([]byte(a.Detail), &detail); err != nil || detail.Old != 100 || detail.New != 50 {
		t.Fatalf("detail = %s (%v); want old 100 new 50", a.Detail, err)
	}
	if a.OwnerName != "gys" || a.ChannelLabel != "客户A" {
		t.Fatalf("snapshot columns = %q/%q; want gys/客户A", a.OwnerName, a.ChannelLabel)
	}
}

// 站点模型超出配置：远端 models 多出配置外模型 → 记 models_mismatch，证据
// 带 configured/actual/extra；配置外一个不多则不记；无 spec 也无冻结交集
// （无从比对）不记。
func TestAnomalyWatcherModelsMismatch(t *testing.T) {
	raw := map[int]*newapi.Channel{501: {ID: 501, Models: "m-a,m-b,m-extra"}}
	w := NewAnomalyWatcher(&connection.Pool{ID: 9, Name: "本地测试站"}, 9, raw)
	w.Watch(anomalyMapping(1, 0, "m-a,m-b"), 0)      // 多出 m-extra
	w.Watch(anomalyMapping(2, 0, "m-a,m-b,m-extra"), 0) // 配置里本来就有
	blank := anomalyMapping(3, 0, "")
	blank.Spec = nil
	blank.ModelsUpload = ""
	w.Watch(blank, 0) // 没有口径可比
	if len(w.anoms) != 1 {
		t.Fatalf("candidates = %d; want the single mismatch", len(w.anoms))
	}
	a := w.anoms[0]
	if a.Kind != AnomalyModelsMismatch || a.ChannelId != 1 || a.GroupName != "默认分组" {
		t.Fatalf("anomaly = %s channel %d group %q", a.Kind, a.ChannelId, a.GroupName)
	}
	var detail struct {
		Configured string   `json:"configured"`
		Actual     string   `json:"actual"`
		Extra      []string `json:"extra"`
	}
	if err := json.Unmarshal([]byte(a.Detail), &detail); err != nil {
		t.Fatalf("detail %s: %v", a.Detail, err)
	}
	if len(detail.Extra) != 1 || detail.Extra[0] != "m-extra" {
		t.Fatalf("extra = %v; want [m-extra]", detail.Extra)
	}
}

// 远端已删：本池投放声称站点有行，而本轮点读确认没了（fresh 里该 id 带
// nil 条目）→ 记 remote_deleted，类别 lifecycle，证据带 newapi id；本轮没
// 读过该 id（fresh 无此键）、读到了行、投放不在本池/未在建——都不判。
func TestAnomalyWatcherRemoteDeleted(t *testing.T) {
	m := anomalyMapping(1, 0, "m-a") // placement {pool 9, newapi 501, created}

	gone := NewAnomalyWatcher(&connection.Pool{ID: 9, Name: "本地测试站"}, 9,
		map[int]*newapi.Channel{501: nil})
	gone.Watch(m, 0)
	if len(gone.anoms) != 1 {
		t.Fatalf("candidates = %d; want the single remote_deleted", len(gone.anoms))
	}
	a := gone.anoms[0]
	if a.Kind != AnomalyRemoteDeleted || a.ChannelId != 1 || a.PoolName != "本地测试站" {
		t.Fatalf("anomaly = %s channel %d pool %q", a.Kind, a.ChannelId, a.PoolName)
	}
	if AnomalyCategoryOf(a.Kind) != AnomalyCatLifecycle {
		t.Fatalf("category = %q; want lifecycle", AnomalyCategoryOf(a.Kind))
	}
	var detail struct {
		NewapiChannelId int `json:"newapi_channel_id"`
	}
	if err := json.Unmarshal([]byte(a.Detail), &detail); err != nil || detail.NewapiChannelId != 501 {
		t.Fatalf("detail = %s (%v); want newapi_channel_id 501", a.Detail, err)
	}

	// 本轮没读过该 id（fresh 无此键）→ 不判：缺席要有证据，不能凭页面上没见到
	unread := NewAnomalyWatcher(nil, 9, map[int]*newapi.Channel{})
	unread.Watch(m, 0)
	if len(unread.anoms) != 0 {
		t.Fatalf("unread id must not be judged, got %d candidates", len(unread.anoms))
	}
	// 读到了行（站点还在）→ 不判
	alive := NewAnomalyWatcher(nil, 9, map[int]*newapi.Channel{501: {ID: 501, Models: "m-a"}})
	alive.Watch(m, 0)
	if len(alive.anoms) != 0 {
		t.Fatalf("live row must not be judged, got %d candidates", len(alive.anoms))
	}
	// 投放在别的池（本池没有它的投放）→ 不判
	other := m
	other.Placements = []Placement{{PoolID: 8, NewAPIID: 501, State: "created"}}
	elsewhere := NewAnomalyWatcher(nil, 9, map[int]*newapi.Channel{501: nil})
	elsewhere.Watch(other, 0)
	if len(elsewhere.anoms) != 0 {
		t.Fatalf("another pool's placement must not be judged here, got %d candidates", len(elsewhere.anoms))
	}
}

// 类别映射：四档各归其类，未知 kind 退空串（页面显示 —，过滤匹配不到）；
// 类别展开回 Kind 集合——新增档位只要在 anomalyKinds 登记过类别就自动进过滤。
func TestAnomalyCategoryOf(t *testing.T) {
	cases := map[string]string{
		AnomalyQuotaDrop:      AnomalyCatBilling,
		AnomalyModelsMismatch: AnomalyCatConfig,
		AnomalyRemoteDeleted:  AnomalyCatLifecycle,
		AnomalyKeyStale:       AnomalyCatLifecycle,
		"unknown_kind":        "",
		"":                    "",
	}
	for kind, want := range cases {
		if got := AnomalyCategoryOf(kind); got != want {
			t.Fatalf("AnomalyCategoryOf(%q) = %q; want %q", kind, got, want)
		}
	}
	if kinds, want := anomalyCategoryKinds(AnomalyCatLifecycle), []string{AnomalyKeyStale, AnomalyRemoteDeleted}; !slices.Equal(kinds, want) {
		t.Fatalf("category kinds = %v; want %v", kinds, want)
	}
	if kinds := anomalyCategoryKinds("nope"); len(kinds) != 0 {
		t.Fatalf("unknown category kinds = %v; want empty", kinds)
	}
}

// 换钥未送达：本池投放带着没收到新密钥的标记 → 记 key_stale，类别
// lifecycle，证据带 newapi id 与被留下的时刻；站点本轮点读确认已删 → 旧钥
// 随之作废，不记（那一格由 remote_deleted 记）；没带标记、不在本池的投放
// 不判。
func TestAnomalyWatcherKeyStale(t *testing.T) {
	m := anomalyMapping(1, 0, "m-a") // placement {pool 9, newapi 501, created}
	m.Placements[0].KeyStaleAt = 1_800_000_000

	w := NewAnomalyWatcher(&connection.Pool{ID: 9, Name: "本地测试站"}, 9, map[int]*newapi.Channel{501: {ID: 501, Models: "m-a"}})
	w.Watch(m, 0)
	if len(w.anoms) != 1 {
		t.Fatalf("candidates = %+v; want the single key_stale", w.anoms)
	}
	a := w.anoms[0]
	if a.Kind != AnomalyKeyStale || a.ChannelId != 1 || a.PoolId != 9 || a.PoolName != "本地测试站" {
		t.Fatalf("anomaly = %s channel %d pool %d/%q", a.Kind, a.ChannelId, a.PoolId, a.PoolName)
	}
	if AnomalyCategoryOf(a.Kind) != AnomalyCatLifecycle {
		t.Fatalf("category = %q; want lifecycle", AnomalyCategoryOf(a.Kind))
	}
	var detail struct {
		NewapiChannelId int   `json:"newapi_channel_id"`
		Since           int64 `json:"since"`
	}
	if err := json.Unmarshal([]byte(a.Detail), &detail); err != nil || detail.NewapiChannelId != 501 || detail.Since != 1_800_000_000 {
		t.Fatalf("detail = %s (%v); want newapi_channel_id 501 since 1800000000", a.Detail, err)
	}

	// 站点已删：旧钥作废，这里不记（remote_deleted 那一格记）
	gone := NewAnomalyWatcher(nil, 9, map[int]*newapi.Channel{501: nil})
	gone.Watch(m, 0)
	if len(gone.anoms) != 1 || gone.anoms[0].Kind != AnomalyRemoteDeleted {
		t.Fatalf("a deleted row's candidates = %+v; want only remote_deleted", gone.anoms)
	}

	// 没带标记的投放不判
	clean := m
	clean.Placements = []Placement{{PoolID: 9, NewAPIID: 501, State: "created"}}
	fresh := NewAnomalyWatcher(nil, 9, map[int]*newapi.Channel{501: {ID: 501, Models: "m-a"}})
	fresh.Watch(clean, 0)
	if len(fresh.anoms) != 0 {
		t.Fatalf("a placement that took the key was judged: %+v", fresh.anoms)
	}
}

// 台账筛选：类别（kind IN 下探）、未知类别短路为空、最近复现时间窗、
// 渠道名称与批次名称（IN 下探到主表 label）模糊匹配。
func TestListAnomaliesCategoryAndTimeFilters(t *testing.T) {
	db := anomalyDB(t)
	ctx := context.Background()

	batch := models.Supply{Label: "客户A-20260101-000000-aa11"}
	if err := db.Create(&batch).Error; err != nil {
		t.Fatal(err)
	}
	ch := models.Channel{SupplyId: &batch.Id, Name: "客户A-20260101-000000-abcd"}
	if err := db.Create(&ch).Error; err != nil {
		t.Fatal(err)
	}
	rows := []models.ChannelAnomaly{
		{ChannelId: ch.Id, PoolId: 9, Kind: AnomalyQuotaDrop, Fingerprint: "c1", ChannelName: ch.Name,
			OwnerUserId: 7, AdminId: 7, OwnerName: "gys", FirstSeenAt: 100, LastSeenAt: 400, Detail: "{}"},
		{ChannelId: ch.Id, PoolId: 9, Kind: AnomalyModelsMismatch, Fingerprint: "c2", ChannelName: ch.Name,
			OwnerUserId: 7, AdminId: 7, OwnerName: "gys", FirstSeenAt: 100, LastSeenAt: 300, Detail: "{}"},
		{ChannelId: ch.Id, PoolId: 9, Kind: AnomalyRemoteDeleted, Fingerprint: "c3", ChannelName: "别的名字-20260102-000000-ef01",
			OwnerUserId: 7, AdminId: 7, OwnerName: "gys", FirstSeenAt: 100, LastSeenAt: 200, Detail: "{}"},
	}
	for i := range rows {
		if err := db.Create(&rows[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	previous := jwtsdk.Runtime.GetDbByTenant("*")
	jwtsdk.Runtime.SetDbByTenant("*", db)
	t.Cleanup(func() { jwtsdk.Runtime.SetDbByTenant("*", previous) })

	// 类别：billing 只出 quota_drop；lifecycle 只出 remote_deleted；行带类别。
	got, count, err := Service{}.ListAnomalies(ctx, Caller{UserID: 1, AllData: true},
		AnomaliesQuery{Category: AnomalyCatBilling})
	if err != nil || count != 1 || got[0].Kind != AnomalyQuotaDrop || got[0].Category != AnomalyCatBilling {
		t.Fatalf("billing = %d/%d %v %+v", len(got), count, err, got)
	}
	got, count, err = Service{}.ListAnomalies(ctx, Caller{UserID: 1, AllData: true},
		AnomaliesQuery{Category: AnomalyCatLifecycle})
	if err != nil || count != 1 || got[0].Kind != AnomalyRemoteDeleted {
		t.Fatalf("lifecycle = %d/%d %v", len(got), count, err)
	}
	if _, count, err = (Service{}).ListAnomalies(ctx, Caller{UserID: 1, AllData: true},
		AnomaliesQuery{Category: "nope"}); err != nil || count != 0 {
		t.Fatalf("unknown category = %d, %v; want empty", count, err)
	}

	// 时间窗（最近复现，含端点）：[250, ∞) → 400/300 两行；[100, 250] → 200 一行。
	got, count, err = Service{}.ListAnomalies(ctx, Caller{UserID: 1, AllData: true},
		AnomaliesQuery{StartTime: 250})
	if err != nil || count != 2 || got[0].LastSeenAt != 400 {
		t.Fatalf("start window = %d/%d %v", len(got), count, err)
	}
	got, count, err = Service{}.ListAnomalies(ctx, Caller{UserID: 1, AllData: true},
		AnomaliesQuery{StartTime: 100, EndTime: 250})
	if err != nil || count != 1 || got[0].LastSeenAt != 200 {
		t.Fatalf("closed window = %d/%d %v", len(got), count, err)
	}

	// 渠道名称与批次名称：快照列 LIKE；批次名称经渠道下探主表 label。
	got, _, err = Service{}.ListAnomalies(ctx, Caller{UserID: 1, AllData: true},
		AnomaliesQuery{ChannelName: "别的名字"})
	if err != nil || len(got) != 1 || got[0].Kind != AnomalyRemoteDeleted {
		t.Fatalf("channel_name filter = %d %v", len(got), err)
	}
	got, count, err = Service{}.ListAnomalies(ctx, Caller{UserID: 1, AllData: true},
		AnomaliesQuery{SupplyLabel: "客户A"})
	if err != nil || count != 3 {
		t.Fatalf("supply_label filter = %d/%d %v", len(got), count, err)
	}
	if _, count, err = (Service{}).ListAnomalies(ctx, Caller{UserID: 1, AllData: true},
		AnomaliesQuery{SupplyLabel: "客户B"}); err != nil || count != 0 {
		t.Fatalf("missed supply_label = %d, %v; want empty", count, err)
	}
}

// 指纹去重：同一问题复现 → 一行，occurrences 涨、last_seen 刷新、first_seen
// 保留；换形态（不同的多出集）另起一行。
func TestAnomalyWatcherRecordDedupsByFingerprint(t *testing.T) {
	db := anomalyDB(t)
	ctx := context.Background()

	w := NewAnomalyWatcher(nil, 9, map[int]*newapi.Channel{501: {ID: 501, Models: "m-a,m-x"}})
	w.Watch(anomalyMapping(1, 0, "m-a"), 0)
	w.Record(ctx, db)
	w2 := NewAnomalyWatcher(nil, 9, map[int]*newapi.Channel{501: {ID: 501, Models: "m-a,m-x"}})
	w2.Watch(anomalyMapping(1, 0, "m-a"), 0)
	w2.Record(ctx, db)
	// 同渠道同站点换了个多出集：新问题实例。
	w3 := NewAnomalyWatcher(nil, 9, map[int]*newapi.Channel{501: {ID: 501, Models: "m-a,m-y"}})
	w3.Watch(anomalyMapping(1, 0, "m-a"), 0)
	w3.Record(ctx, db)

	var rows []models.ChannelAnomaly
	if err := db.Order("id").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %d; want one per distinct shape", len(rows))
	}
	if rows[0].Occurrences != 2 {
		t.Fatalf("occurrences = %d; want the repeat bumped to 2", rows[0].Occurrences)
	}
	if rows[0].FirstSeenAt != rows[0].LastSeenAt {
		t.Fatalf("first/last = %d/%d; want same stamp within one watcher", rows[0].FirstSeenAt, rows[0].LastSeenAt)
	}
	if rows[1].Fingerprint == rows[0].Fingerprint {
		t.Fatal("a different extra set must file its own row")
	}
}

// 台账列表：Scope 收窄（scoped admin 只看自己链上的行）、按最近复现倒序、
// 归属人现解析（sys_user 找得到用现名，找不到退发现时刻快照）。
func TestListAnomaliesScopesAndOrdersByLastSeen(t *testing.T) {
	db := anomalyDB(t)
	ctx := context.Background()
	// 三行：owner 7 两行（不同 last_seen）、owner 8 一行；7 的账号存在，
	// 8 的不存在（名字退快照）。
	if err := db.Exec(`INSERT INTO sys_user (user_id, username) VALUES (7, 'gys-now')`).Error; err != nil {
		t.Fatal(err)
	}
	rows := []models.ChannelAnomaly{
		{ChannelId: 1, PoolId: 9, Kind: AnomalyQuotaDrop, Fingerprint: "f1", OwnerUserId: 7,
			AdminId: 7, OwnerName: "gys-snap", FirstSeenAt: 100, LastSeenAt: 300, Detail: "{}"},
		{ChannelId: 2, PoolId: 9, Kind: AnomalyQuotaDrop, Fingerprint: "f2", OwnerUserId: 7,
			AdminId: 7, OwnerName: "gys-snap", FirstSeenAt: 200, LastSeenAt: 200, Detail: "{}"},
		{ChannelId: 3, PoolId: 9, Kind: AnomalyModelsMismatch, Fingerprint: "f3", OwnerUserId: 8,
			AdminId: 2, OwnerName: "sub-snap", FirstSeenAt: 150, LastSeenAt: 250, Detail: "{}"},
	}
	for i := range rows {
		if err := db.Create(&rows[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	previous := jwtsdk.Runtime.GetDbByTenant("*")
	jwtsdk.Runtime.SetDbByTenant("*", db)
	t.Cleanup(func() { jwtsdk.Runtime.SetDbByTenant("*", previous) })

	// 全量（AllData）：最近复现倒序。
	got, count, err := Service{}.ListAnomalies(ctx, Caller{UserID: 1, AllData: true}, AnomaliesQuery{})
	if err != nil || count != 3 {
		t.Fatalf("list = %d/%d, %v", len(got), count, err)
	}
	if got[0].LastSeenAt != 300 || got[2].LastSeenAt != 200 {
		t.Fatalf("order by last_seen: %v", got)
	}
	if got[0].OwnerName != "gys-now" {
		t.Fatalf("owner = %q; want the fresh sys_user name", got[0].OwnerName)
	}
	if got[1].OwnerName != "sub-snap" {
		t.Fatalf("gone account's owner = %q; want the snapshot name", got[1].OwnerName)
	}

	// scoped admin（自己的链，Scope = Filter{AdminID: caller.UserID}）：只看
	// 自己链上的行——这里即 models_mismatch 那一行；再按 kind 收窄到
	// quota_drop 则为空。
	got, count, err = Service{}.ListAnomalies(ctx, Caller{UserID: 2}, AnomaliesQuery{})
	if err != nil || count != 1 || len(got) != 1 || got[0].Kind != AnomalyModelsMismatch {
		t.Fatalf("scoped admin list = %d/%d, %v; want the one row on their chain", len(got), count, err)
	}
	_, count, err = Service{}.ListAnomalies(ctx, Caller{UserID: 2}, AnomaliesQuery{Kind: AnomalyQuotaDrop})
	if err != nil || count != 0 {
		t.Fatalf("kind filter = %d, %v; want none on this chain", count, err)
	}
}

// 台账列表的批次名称解析：channel_id → 子表 supply_id → 主表 label。
// 批次名生成即定（修改已下线），现读即快照；软删的渠道/批次也认（台账是
// 历史），挂不上批次的行退空串（页面显示 —）。
func TestListAnomaliesResolvesSupplyLabel(t *testing.T) {
	db := anomalyDB(t)
	ctx := context.Background()

	batch := models.Supply{Label: "客户A-20260101-000000-aa11"}
	if err := db.Create(&batch).Error; err != nil {
		t.Fatal(err)
	}
	gone := models.Supply{Label: "客户B-20260102-000000-bb22"}
	if err := db.Create(&gone).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Delete(&gone).Error; err != nil { // 软删：行没了名字还在
		t.Fatal(err)
	}
	chs := []models.Channel{
		{SupplyId: &batch.Id, Name: "客户A-20260101-000000-abcd"},
		{SupplyId: &gone.Id, Name: "客户B-20260102-000000-cdef"}, // 批次已软删
		{Name: "客户C-20260103-000000-ef01"},                     // 无主表行（批次被硬删后的存量）
	}
	for i := range chs {
		if err := db.Create(&chs[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	rows := []models.ChannelAnomaly{
		{ChannelId: chs[0].Id, PoolId: 9, Kind: AnomalyQuotaDrop, Fingerprint: "s1", OwnerUserId: 7,
			AdminId: 7, OwnerName: "gys", FirstSeenAt: 100, LastSeenAt: 300, Detail: "{}"},
		{ChannelId: chs[1].Id, PoolId: 9, Kind: AnomalyQuotaDrop, Fingerprint: "s2", OwnerUserId: 7,
			AdminId: 7, OwnerName: "gys", FirstSeenAt: 100, LastSeenAt: 200, Detail: "{}"},
		{ChannelId: chs[2].Id, PoolId: 9, Kind: AnomalyQuotaDrop, Fingerprint: "s3", OwnerUserId: 7,
			AdminId: 7, OwnerName: "gys", FirstSeenAt: 100, LastSeenAt: 100, Detail: "{}"},
	}
	for i := range rows {
		if err := db.Create(&rows[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	previous := jwtsdk.Runtime.GetDbByTenant("*")
	jwtsdk.Runtime.SetDbByTenant("*", db)
	t.Cleanup(func() { jwtsdk.Runtime.SetDbByTenant("*", previous) })

	got, count, err := Service{}.ListAnomalies(ctx, Caller{UserID: 1, AllData: true}, AnomaliesQuery{})
	if err != nil || count != 3 || len(got) != 3 {
		t.Fatalf("list = %d/%d, %v", len(got), count, err)
	}
	// 最近复现倒序：got[0]=渠道1（批次在）、got[1]=渠道2（批次软删）、
	// got[2]=渠道3（无批次）。
	if got[0].SupplyLabel != "客户A-20260101-000000-aa11" {
		t.Fatalf("live batch label = %q; want the main-table label", got[0].SupplyLabel)
	}
	if got[1].SupplyLabel != "客户B-20260102-000000-bb22" {
		t.Fatalf("soft-deleted batch label = %q; want the label to survive the delete", got[1].SupplyLabel)
	}
	if got[2].SupplyLabel != "" {
		t.Fatalf("orphan channel label = %q; want empty (page shows —)", got[2].SupplyLabel)
	}
}
