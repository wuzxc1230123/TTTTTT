package channels

import (
	"context"
	"encoding/json"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/glebarez/sqlite"
	jwtsdk "github.com/go-admin-team/go-admin-core/v2/sdk"
	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
	"gorm.io/gorm"
)

// 同步异常台账：检测（消耗变少 / 站点模型超出配置）、指纹去重（复现只涨
// 次数与最近时间）与台账列表（可见集收窄 + 归属人解析）。

var anomalyDBRun atomic.Int64

func anomalyDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), anomalyDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.ChannelAnomaly{}); err != nil {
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
