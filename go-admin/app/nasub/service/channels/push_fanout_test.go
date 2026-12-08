package channels

import (
	"context"
	"fmt"
	"testing"

	"go-admin/app/nasub/models"
)

// 一次提交扇出到很多站点时，同时在途的推送有整体上限：每站点各自的
// pushPerPoolParallel 挡不住 N 个站点同时点燃。替身在建渠道的入口量在途
// 峰值——凑不齐 quorum（被上限挡住）就等一小会儿再放行。
func TestPushesStayWithinTheOverallCap(t *testing.T) {
	const sites = pushMaxParallel * 2
	env := seedSubmission(t, false)
	gate := &pushGate{quorum: pushMaxParallel + 1}
	for i := 0; i < sites; i++ {
		id := 1000 + i
		env.addSite(t, id).gate = gate
		tpl := models.Template{Name: fmt.Sprintf("T%d", i), ChannelType: 1, BaseUrl: "https://a.example", Models: "a,b",
			GroupIds: fmt.Sprint(env.group.Id), PoolId: int64(id), GroupName: "default", Enabled: true}
		if err := env.db.Create(&tpl).Error; err != nil {
			t.Fatalf("seed template %d: %v", i, err)
		}
	}

	res, err := Create(context.Background(), env.db, 7, false, CreateRequest{Label: "batch", Type: 1,
		GroupID: env.group.Id, Models: "a,b", Mode: "single", Key: "sk-fan"})
	if err != nil || len(res.Channels) != sites {
		t.Fatalf("create = %d channels, %v; want one per site (%d)", len(res.Channels), err, sites)
	}
	if peak := gate.peak.Load(); peak < 2 || peak > pushMaxParallel {
		t.Fatalf("%d pushes in flight at once; want parallel, but at most %d", peak, pushMaxParallel)
	}
}

// 一条命中的推送 panic 只烧掉它自己：兄弟命中照常落库，这次提交照常返回
// 回执。渠道服务与 worker 同进程——panic 穿透协程会带走整个服务，一次提交
// 里的其余站点和请求方一起没了。
func TestAPanickingPushFailsItsHitAlone(t *testing.T) {
	env := seedSubmission(t, false,
		models.Template{Name: "A", ChannelType: 1, BaseUrl: "https://a.example", Models: "a,b"},
		models.Template{Name: "B", ChannelType: 1, BaseUrl: "https://b.example", Models: "a,b", PoolId: 902})
	env.home.panicCreate = true // home（901）炸，far（902）照常

	res, err := Create(context.Background(), env.db, 7, false, CreateRequest{Label: "batch", Type: 1,
		GroupID: env.group.Id, Models: "a,b", Mode: "single", Key: "sk-one-bad-site"})
	if err != nil {
		t.Fatalf("create: %v; want the good site's channel recorded", err)
	}
	if len(res.Channels) != 1 {
		t.Fatalf("create recorded %d channels, want the one of the site that did not panic", len(res.Channels))
	}
	var ok, failed int
	for _, m := range res.Matches {
		if m.PoolID == 901 {
			if m.OK || m.Msg != "推送异常，请稍后重试" {
				t.Fatalf("the panicking site's hit = ok %v msg %q; want it failed alone", m.OK, m.Msg)
			}
			failed++
			continue
		}
		if !m.OK {
			t.Fatalf("the good site's hit failed too: %q", m.Msg)
		}
		ok++
	}
	if ok != 1 || failed != 1 {
		t.Fatalf("hits ok=%d failed=%d, want 1 and 1", ok, failed)
	}
	if n := env.home.panicAsks.Load(); n != 1 {
		t.Fatalf("the panicking site was asked %d times, want once (a panic is not retried blindly)", n)
	}
}

// 站点列表有约一分钟的内存缓存，刚推送的渠道多半不在最新一页：回填缓存
// 改按 id 点读兜底——没有这份缓存，紧跟着的第一次启停会把新渠道当成「站点
// 不可读」而不推送。
func TestFreshCacheBackfillReadsByIDWhenTheListLags(t *testing.T) {
	env := seedSubmission(t, false, models.Template{Name: "A", ChannelType: 1, BaseUrl: "https://a.example", Models: "a,b"})
	env.home.hideList = true
	ctx := context.Background()
	res, err := Create(ctx, env.db, 7, false, CreateRequest{Label: "batch", Type: 1, GroupID: env.group.Id,
		Models: "a,b", Mode: "single", Key: "sk-first"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	var pl models.ChannelPlacement
	if err := env.db.Where("channel_id = ?", res.Channels[0].ID).First(&pl).Error; err != nil {
		t.Fatalf("read the placement: %v", err)
	}
	if len(pl.StateJson) == 0 || pl.StateAt == 0 {
		t.Fatalf("the fresh channel has no cached row (json %d bytes, at %d)", len(pl.StateJson), pl.StateAt)
	}
	if env.home.pointReads != 1 {
		t.Fatalf("point reads = %d; want exactly the one channel the list did not show", env.home.pointReads)
	}
}

// 点读也读不到：渠道照常落库（站点上已经建出来了），缓存留给 worker 的下
// 一轮快照——回填是尽力而为，不让上号失败。
func TestFreshCacheBackfillGivesUpQuietly(t *testing.T) {
	env := seedSubmission(t, false, models.Template{Name: "A", ChannelType: 1, BaseUrl: "https://a.example", Models: "a,b"})
	env.home.hideList, env.home.failRead = true, true
	res, err := Create(context.Background(), env.db, 7, false, CreateRequest{Label: "batch", Type: 1,
		GroupID: env.group.Id, Models: "a,b", Mode: "single", Key: "sk-first"})
	if err != nil || len(res.Channels) != 1 {
		t.Fatalf("create = %+v, %v; want the channel recorded", res, err)
	}
	var pl models.ChannelPlacement
	if err := env.db.Where("channel_id = ?", res.Channels[0].ID).First(&pl).Error; err != nil {
		t.Fatalf("read the placement: %v", err)
	}
	if len(pl.StateJson) != 0 {
		t.Fatalf("the placement holds %d bytes of cache although no read answered", len(pl.StateJson))
	}
}

// 池代理按「最少分配优先」轮转：计数最小的接活，平手按 id；不可用的不参与。
func TestAssignPoolProxyPicksTheLeastAssigned(t *testing.T) {
	env := seedSubmission(t, false)
	ctx := context.Background()
	seed := func(host string, status int, count int64) int {
		t.Helper()
		item := models.ProxyPoolItem{Scheme: "http", Host: host, Status: status, AssignedCount: count}
		if err := env.db.Create(&item).Error; err != nil {
			t.Fatalf("seed %s: %v", host, err)
		}
		return item.Id
	}
	p1 := seed("p1.example:8080", 1, 0)
	p2 := seed("p2.example:8080", 1, 0)
	seed("busy.example:8080", 1, 5)
	seed("down.example:8080", 2, 0)

	for i, want := range []int{p1, p2, p1, p2} {
		id, raw := assignPoolProxy(ctx, env.db)
		if id != want || raw == "" {
			t.Fatalf("pick %d = proxy %d (%q); want proxy %d", i, id, raw, want)
		}
	}
	var busy models.ProxyPoolItem
	if err := env.db.Where("host = ?", "busy.example:8080").First(&busy).Error; err != nil || busy.AssignedCount != 5 {
		t.Fatalf("the busy proxy's count = %d, %v; want it left at 5", busy.AssignedCount, err)
	}

	// 池子空：不分，渠道直连
	empty := seedSubmission(t, false)
	if id, raw := assignPoolProxy(ctx, empty.db); id != 0 || raw != "" {
		t.Fatalf("an empty pool handed out proxy %d (%q); want none", id, raw)
	}
}

func (e *submissionEnv) poolProxyCount(t *testing.T) int64 {
	t.Helper()
	var row models.ProxyPoolItem
	if err := e.db.First(&row).Error; err != nil {
		t.Fatalf("read the pool proxy: %v", err)
	}
	return row.AssignedCount
}

// 池代理的分配计数跟着渠道走——只增不减会让「最少分配优先」越来越偏向没
// 接过活的机器：
//   - 命中推送失败：分给它的计数还回，成了的兄弟命中留着；
//   - 落库失败（站点上的渠道被补偿删除）：全还；
//   - 编辑把出口换离池代理：交回；原值提交回来（没改）不动。
func TestPoolProxyCountFollowsTheChannel(t *testing.T) {
	env := seedSubmission(t, true,
		models.Template{Name: "A", ChannelType: 1, BaseUrl: "https://a.example", Models: "a,b"},
		models.Template{Name: "B", ChannelType: 1, BaseUrl: "https://b.example", Models: "a,b", PoolId: 902},
	)
	ctx := context.Background()
	form := CreateRequest{Label: "batch", Type: 1, GroupID: env.group.Id, Models: "a,b", Mode: "single", Key: "sk-first"}
	admin := Caller{UserID: 7, AllData: true}

	if res, err := Create(ctx, env.db, 7, false, form); err != nil || len(res.Channels) != 2 {
		t.Fatalf("create = %d channels, %v; want both hits", len(res.Channels), err)
	}
	if got := env.poolProxyCount(t); got != 2 {
		t.Fatalf("assigned_count = %d after two channels took the proxy; want 2", got)
	}

	// far 推不出去：它的分配还回，home 的留着
	env.far.failCreate = true
	form.Key = "sk-second"
	res, err := Create(ctx, env.db, 7, false, form)
	if err != nil || len(res.Channels) != 1 {
		t.Fatalf("create with far failing = %d channels, %v; want the home hit alone", len(res.Channels), err)
	}
	if got := env.poolProxyCount(t); got != 3 {
		t.Fatalf("assigned_count = %d after a failed hit; want 3 (the failed hit's assignment returned)", got)
	}

	// 编辑：home 上那条的出口换成别的地址 → 交回一份
	own := "socks5://me:pw@mine.example:1080"
	if _, err := (Service{}).SetKey(ctx, admin, res.Channels[0].ID, "", nil, nil, RelayPolicy{Proxy: &own}, 7, "admin"); err != nil {
		t.Fatalf("edit the proxy away from the pool proxy: %v", err)
	}
	if got := env.poolProxyCount(t); got != 2 {
		t.Fatalf("assigned_count = %d after the channel left the pool proxy; want 2", got)
	}
	// 换回池代理（管理员知道完整地址）→ 接手的那台记上
	back := poolProxyWithAuth
	if _, err := (Service{}).SetKey(ctx, admin, res.Channels[0].ID, "", nil, nil, RelayPolicy{Proxy: &back}, 7, "admin"); err != nil {
		t.Fatalf("edit the proxy back to the pool proxy: %v", err)
	}
	if got := env.poolProxyCount(t); got != 3 {
		t.Fatalf("assigned_count = %d after the channel moved back onto the pool proxy; want 3", got)
	}
}

// 落库失败时站点上的渠道被补偿删除：一条都没记下，分出去的池代理计数全还。
func TestPoolProxyCountIsReturnedWhenTheRecordFails(t *testing.T) {
	env := seedSubmission(t, true,
		models.Template{Name: "A", ChannelType: 1, BaseUrl: "https://a.example", Models: "a,b"},
		models.Template{Name: "B", ChannelType: 1, BaseUrl: "https://b.example", Models: "a,b", PoolId: 902},
	)
	if err := env.db.Exec(`CREATE TRIGGER refuse_placement BEFORE INSERT ON nasub_channel_placement
		BEGIN SELECT RAISE(ABORT, 'record failed'); END`).Error; err != nil {
		t.Fatalf("plant the failing record: %v", err)
	}
	_, err := Create(context.Background(), env.db, 7, false, CreateRequest{Label: "batch", Type: 1,
		GroupID: env.group.Id, Models: "a,b", Mode: "single", Key: "sk-first"})
	if err == nil {
		t.Fatalf("create succeeded although the record is refused")
	}
	if len(env.home.deleted) != 1 || len(env.far.deleted) != 1 {
		t.Fatalf("compensating deletes = home %v, far %v; want the one channel each site was pushed",
			env.home.deleted, env.far.deleted)
	}
	if got := env.poolProxyCount(t); got != 0 {
		t.Fatalf("assigned_count = %d after nothing was recorded; want 0", got)
	}
}
