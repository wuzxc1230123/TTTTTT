package channels

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/connection"
)

// 换钥没送到的那一站要留痕，而且这份痕迹不随补推消失（决策点 D3 的常态
// 提醒）：新密钥只随修改的请求飞行、不落库，worker 的补推 patch 又不带密钥
// 字段——站点恢复后 config_dirty 清得掉，「这个站点的密钥是旧的」却没有
// 任何字段说得出。投放的 key_stale_at 只由带密钥的修改写与清，同步错误列、
// 失联页与渠道行都读它。

// homePool 把 home 站点（901）按给定状态挂回运行时（reason 空 = 可用）。
func homePool(env *submissionEnv, reason string) *connection.Pool {
	return &connection.Pool{ID: 901, Name: "home", QuotaPerUnit: 500000, AcceptNew: true, API: env.home, Reason: reason}
}

func TestAKeyThatMissedItsSiteStaysMarkedUntilItIsSubmittedAgain(t *testing.T) {
	env := seedSubmission(t, false, models.Template{Name: "A", ChannelType: 1, BaseUrl: "https://a.example", Models: "a,b"})
	ctx := context.Background()
	admin := Caller{UserID: 7, AllData: true}
	res, err := Create(ctx, env.db, 7, false, CreateRequest{Label: "stale", Type: 1, GroupID: env.group.Id,
		Models: "a,b", Mode: "single", Key: "sk-OLD"})
	if err != nil || len(res.Channels) != 1 || res.SupplyID == 0 {
		t.Fatalf("create = %d channels (supply %d), %v; want one channel on a batch", len(res.Channels), res.SupplyID, err)
	}
	id := res.Channels[0].ID
	placement := func() models.ChannelPlacement {
		t.Helper()
		var pl models.ChannelPlacement
		if err := env.db.Where("channel_id = ?", id).First(&pl).Error; err != nil {
			t.Fatalf("read the placement: %v", err)
		}
		return pl
	}
	syncIssue := func() SupplySyncError {
		t.Helper()
		issues, _, err := supplySyncErrors(ctx, env.db, []int{res.SupplyID}, false)
		if err != nil {
			t.Fatalf("supplySyncErrors: %v", err)
		}
		if len(issues[res.SupplyID]) != 1 || issues[res.SupplyID][0].ChannelID != id {
			t.Fatalf("the batch's sync issues = %+v; want exactly the channel's", issues[res.SupplyID])
		}
		return issues[res.SupplyID][0]
	}
	lost := func() []LostChannel {
		t.Helper()
		rows, _, err := (Service{}).LostChannels(ctx, admin, 50)
		if err != nil {
			t.Fatalf("lost channels: %v", err)
		}
		return rows
	}

	// 站点失联时换钥：新密钥没送到那一站，也没处存。
	runtime.SwapPools(connection.Fixed(homePool(env, "ping refused")))
	before := time.Now().Unix()
	pending, err := (Service{}).SetKey(ctx, admin, id, "sk-NEW", nil, nil, RelayPolicy{}, 7, "admin")
	if err != nil || len(pending) != 1 || pending[0] != 901 {
		t.Fatalf("set key with the site away = pending %v, %v; want the site among the pending", pending, err)
	}
	pl := placement()
	if pl.KeyStaleAt < before || pl.KeyStaleAt > time.Now().Unix() || !pl.ConfigDirty {
		t.Fatalf("the missed site: key_stale_at %d (want around %d), config_dirty %v", pl.KeyStaleAt, before, pl.ConfigDirty)
	}
	marked := pl.KeyStaleAt
	if it, err := (Service{}).Get(ctx, admin, id); err != nil || it.StaleKeys != 1 || it.StaleKeysSince != marked {
		t.Fatalf("the channel row = stale %d since %d, %v; want 1 since %d", it.StaleKeys, it.StaleKeysSince, err, marked)
	}
	if is := syncIssue(); is.StaleKeys != 1 || is.StaleKeysSince != marked || is.HintCode != hintStaleKey {
		t.Fatalf("the sync issue = %+v; want the stale key named", is)
	}
	if rows := lost(); len(rows) != 1 || rows[0].StaleKeys != 1 || rows[0].LostSource != "push_pending" {
		t.Fatalf("the lost page = %+v; want the channel, its change still to catch up", rows)
	}

	// 站点恢复、worker 把待补推的改动送到了：config_dirty 清掉，痕迹还在——
	// 补推的 patch 不带密钥，那一站跑的仍是旧钥。
	if err := env.db.Model(&models.ChannelPlacement{}).Where("channel_id = ?", id).Update("config_dirty", false).Error; err != nil {
		t.Fatalf("catch up the change: %v", err)
	}
	runtime.SwapPools(connection.Fixed(homePool(env, "")))
	if pl := placement(); pl.KeyStaleAt != marked {
		t.Fatalf("after the catch-up key_stale_at = %d, want it kept at %d", pl.KeyStaleAt, marked)
	}
	if is := syncIssue(); is.PushState != "" || is.StaleKeys != 1 || is.Hint != StaleKeyHint || is.HintCode != hintStaleKey {
		t.Fatalf("after the catch-up the sync issue = %+v; want only the stale key", is)
	}
	// 其余全收敛之后，这一行进失联页靠的就是它，来源不再落到「不明」。
	if rows := lost(); len(rows) != 1 || rows[0].LostSource != "key_stale" || rows[0].StaleKeys != 1 || rows[0].StaleKeysSince != marked {
		t.Fatalf("the lost page = %+v; want the channel kept by its stale key alone", rows)
	}

	// 站点可用时重新提交密钥：送到了，痕迹清除，失联页与同步错误列同时收口。
	runtime.SwapPools(connection.Fixed(homePool(env, "")))
	if pending, err := (Service{}).SetKey(ctx, admin, id, "sk-NEWER", nil, nil, RelayPolicy{}, 7, "admin"); err != nil || len(pending) != 0 {
		t.Fatalf("submit the key with the site back = pending %v, %v; want delivered", pending, err)
	}
	if pl := placement(); pl.KeyStaleAt != 0 || pl.ConfigDirty {
		t.Fatalf("after the key arrived: key_stale_at %d config_dirty %v, want both off", pl.KeyStaleAt, pl.ConfigDirty)
	}
	if it, err := (Service{}).Get(ctx, admin, id); err != nil || it.StaleKeys != 0 {
		t.Fatalf("the channel row still says %d stale (err %v)", it.StaleKeys, err)
	}
	if issues, _, err := supplySyncErrors(ctx, env.db, []int{res.SupplyID}, false); err != nil || len(issues[res.SupplyID]) != 0 {
		t.Fatalf("the sync issues after the key arrived = %+v, %v; want none", issues[res.SupplyID], err)
	}
	if rows := lost(); len(rows) != 0 {
		t.Fatalf("the lost page still lists %+v; want it clear", rows)
	}

	// 不带密钥的修改在站点失联时同样 pending，但那不是换钥，不落痕——同步
	// 错误列照常报「改动待补推」，只是没有旧钥那一条。
	runtime.SwapPools(connection.Fixed(homePool(env, "ping refused")))
	if pending, err := (Service{}).SetKey(ctx, admin, id, "", nil, nil, RelayPolicy{RpmLimit: intp(10)}, 7, "admin"); err != nil || len(pending) != 1 {
		t.Fatalf("an edit without a key = pending %v, %v", pending, err)
	}
	if is := syncIssue(); is.StaleKeys != 0 || is.HintCode != "" {
		t.Fatalf("an edit without a key reads as %+v; want a change to catch up and no stale key", is)
	}

	// 站点拒绝了这次换钥、也没有哪一站收到：那是被拒的换钥，不是旧钥。
	runtime.SwapPools(connection.Fixed(homePool(env, "")))
	env.home.failKey = true
	if _, err := (Service{}).SetKey(ctx, admin, id, "sk-REFUSED", nil, nil, RelayPolicy{}, 7, "admin"); err == nil {
		t.Fatal("a key the site refuses = no error")
	}
	if pl := placement(); pl.KeyStaleAt != 0 {
		t.Fatalf("a refused key left key_stale_at = %d, want 0", pl.KeyStaleAt)
	}
}

var staleDBRun atomic.Int64

func staleDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), staleDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Channel{}, &models.ChannelPlacement{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Create(&models.Channel{Id: 70, OwnerUserId: 1}).Error; err != nil {
		t.Fatalf("seed channel: %v", err)
	}
	for _, pool := range []int64{1, 2, 3} {
		if err := db.Create(&models.ChannelPlacement{ChannelId: 70, PoolId: pool, State: "created"}).Error; err != nil {
			t.Fatalf("seed placement %d: %v", pool, err)
		}
	}
	return db
}

// marks reads each placement's key_stale_at, by pool.
func marks(t *testing.T, db *gorm.DB) map[int64]int64 {
	t.Helper()
	var rows []struct {
		PoolId     int64
		KeyStaleAt int64
	}
	if err := db.Session(&gorm.Session{NewDB: true}).Model(&models.ChannelPlacement{}).
		Select("pool_id, key_stale_at").Where("channel_id = ?", 70).Order("pool_id").Scan(&rows).Error; err != nil {
		t.Fatalf("read the marks: %v", err)
	}
	out := map[int64]int64{}
	for _, r := range rows {
		out[r.PoolId] = r.KeyStaleAt
	}
	return out
}

// 落痕的口径：没收到新密钥的站点标上，收到的新密钥的站点清掉；没有任何一站
// 收到的**被拒**修改不标（密钥哪都没换）；第一次被留下的时刻不随之后的换钥
// 改写——那一站的密钥只有更旧，不会更新。
func TestRecordKeyRotationMarksTheMissesAndClearsTheHits(t *testing.T) {
	ctx := context.Background()
	db := staleDB(t)
	site := func(id int64) *connection.Pool { return &connection.Pool{ID: id, Name: fmt.Sprint(id)} }
	// 渠道 70：站点 1、2 在投，站点 3 失联（读不到行）。
	tg := target{m: Mapping{ChannelID: 70}, lives: []live{{pool: site(1)}, {pool: site(2)}}, down: []int64{3}}
	uniform := func(want int64) {
		t.Helper()
		for pool, at := range marks(t, db) {
			if at != want {
				t.Fatalf("pool %d is marked at %d, want %d everywhere", pool, at, want)
			}
		}
	}

	recordKeyRotation(ctx, db, tg, "", []int64{2}, true) // 没换密钥的修改
	uniform(0)

	before := time.Now().Unix()
	recordKeyRotation(ctx, db, tg, "k", []int64{2, 3}, true) // 站点 2 没收到，站点 3 失联
	got := marks(t, db)
	if got[1] != 0 || got[2] < before || got[3] < before || got[2] != got[3] {
		t.Fatalf("marks = %v; want pool 1 off, pools 2 and 3 marked at one moment", got)
	}
	first := got[2]

	recordKeyRotation(ctx, db, tg, "k", []int64{2, 3}, true) // 再换一次，站点 2、3 还是没收到
	if got := marks(t, db); got[2] != first || got[3] != first {
		t.Fatalf("a second missed rotation moved the marks to %v; want the first moment %d kept", got, first)
	}

	// 站点 3 回来了（失联的投放回到在投集合），三站全部收到。
	tg.lives, tg.down = append(tg.lives, live{pool: site(3)}), nil
	recordKeyRotation(ctx, db, tg, "k", nil, true)
	uniform(0)

	recordKeyRotation(ctx, db, tg, "k", []int64{1, 2, 3}, false) // 被拒：没有任何一站收到
	uniform(0)

	recordKeyRotation(ctx, db, tg, "k", []int64{2, 3}, false) // 被拒，但站点 1 已经换上：站点之间确实分叉了
	if got := marks(t, db); got[1] != 0 || got[2] == 0 || got[3] == 0 {
		t.Fatalf("marks after a half-applied refused edit = %v; want pool 1 off, the others on", got)
	}

	// 站点 3 又失联、再换一次钥而它又没收到：标下的时刻不改写。
	tg.lives, tg.down = tg.lives[:2], []int64{3}
	kept := marks(t, db)[3]
	recordKeyRotation(ctx, db, tg, "k", []int64{3}, true)
	if got := marks(t, db); got[1] != 0 || got[2] != 0 || got[3] != kept {
		t.Fatalf("marks after a third rotation = %v; want only the away site on, still at %d", got, kept)
	}
}

// MarkKeyRotation 的存储口径：只动点名的站点，别的投放行不碰。
func TestMarkKeyRotationTouchesOnlyThePoolsItIsAskedAbout(t *testing.T) {
	ctx := context.Background()
	db := staleDB(t)
	if err := db.Create(&models.ChannelPlacement{ChannelId: 71, PoolId: 1, State: "created"}).Error; err != nil {
		t.Fatalf("seed another channel's placement: %v", err)
	}
	if err := MarkKeyRotation(ctx, db, 70, []int64{9}, []int64{2}, 500); err != nil { // 9 = 早已不存在的站点
		t.Fatalf("mark: %v", err)
	}
	if got := marks(t, db); got[1] != 0 || got[2] != 500 || got[3] != 0 {
		t.Fatalf("marks = %v; want only pool 2", got)
	}
	var other models.ChannelPlacement
	if err := db.Session(&gorm.Session{NewDB: true}).Where("channel_id = 71").First(&other).Error; err != nil || other.KeyStaleAt != 0 {
		t.Fatalf("another channel's placement: key_stale_at %d, %v", other.KeyStaleAt, err)
	}
	if err := MarkKeyRotation(ctx, db, 70, []int64{2}, nil, 900); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if got := marks(t, db); got[2] != 0 {
		t.Fatalf("the cleared mark = %d, want 0", got[2])
	}
	if err := MarkKeyRotation(ctx, db, 70, nil, nil, 0); err != nil {
		t.Fatalf("nothing to do: %v", err)
	}
}

// 渠道行数的是「站点上还有这条渠道」的那些投放：在投的、失联读不到的都算；
// 站点已删的（读过之后缓存行落空）与创建失败的投放不再承载任何密钥。
func TestStaleKeysCountOnlyTheSitesThatStillHaveTheChannel(t *testing.T) {
	m := Mapping{ChannelID: 1, Placements: []Placement{
		{PoolID: 1, State: "created", NewAPIID: 11, KeyStaleAt: 500},
		{PoolID: 2, State: "created", NewAPIID: 12, KeyStaleAt: 300},
		{PoolID: 3, State: "created", NewAPIID: 13, KeyStaleAt: 900},
		{PoolID: 4, State: "failed", KeyStaleAt: 700},
	}}
	m.Placements[0].Cached, m.Placements[0].CachedAt = json.RawMessage(`{"id":11}`), 100
	m.Placements[2].CachedAt = 100 // 读过，站点已无此行
	pools := connection.Fixed(
		&connection.Pool{ID: 1, Name: "live"},
		&connection.Pool{ID: 2, Name: "away", Reason: "ping refused"},
		&connection.Pool{ID: 3, Name: "live"},
		&connection.Pool{ID: 4, Name: "live"},
	)
	found, down := rows([]Mapping{m}, pools)
	n, since, stopped := resolve(m, found, down, pools).staleKeys()
	if stopped != 0 {
		t.Fatalf("stopped = %d, want 0 (no recovery round has run here)", stopped)
	}
	if n != 2 || since != 300 {
		t.Fatalf("stale keys = %d since %d; want 2 (the live one and the away one) since 300", n, since)
	}
}

// 落痕写不进去只是少一份可见性，不能反过来让修改失败：库答不上来时记一条
// 日志就过。
func TestRecordKeyRotationOnlyLogsADatabaseThatCannotAnswer(t *testing.T) {
	ctx := context.Background()
	db := staleDB(t)
	if err := db.Migrator().DropTable(&models.ChannelPlacement{}); err != nil {
		t.Fatalf("drop the table: %v", err)
	}
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	tg := target{m: Mapping{ChannelID: 70}, lives: []live{{pool: &connection.Pool{ID: 1}}}}
	recordKeyRotation(ctx, db, tg, "k", []int64{2}, true)
	if out := logged.String(); !strings.Contains(out, "channel 70: record the key rotation") || !strings.Contains(out, "[2]") {
		t.Fatalf("a mark that could not be written logged %q; want the channel and the missed pool named", out)
	}
}
