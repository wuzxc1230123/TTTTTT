package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/requestlog"
	"go-admin/app/nasub/service/syncinfra"
)

// 三条同步链对接护栏契约套件（syncinfra.AuditContract）。套件此前只有自证
// ——没有一个真实域接上去，护栏是不是真护着这三条链没有证据。接的是各域
// 自己的入口：读额度入口（有没有问站点）、写入口（有没有落库）、节奏
// （driver）。把失租报出来的写入口直接接；失租只记日志的（站点轮、请求
// 日志窗口），接线层以「失租后一个字不落」为符合。固定节奏的域显式声明
// FixedRhythm——不声明、也不接 Interval 的域，套件按「未测」报出来。

// conforms runs the kit and fails the test on every violation it reports.
func conforms(t *testing.T, c syncinfra.SyncContract) {
	t.Helper()
	for _, v := range syncinfra.AuditContract(context.Background(), c) {
		t.Errorf("contract %s", v)
	}
}

// 渠道域：站点上的每一次读都从 takeRead 过；缓存写是 applyRows——库里的
// state_hash 是幂等的所在，重启后的新写者不重写一个站点；节奏是
// refreshOne 喂的 driver.Advance，基准 channelevery，上限 idleMax。
func TestChannelDomainKeepsTheSyncContracts(t *testing.T) {
	ctx := context.Background()
	const poolID int64 = 61
	db := refreshDB(t)
	if err := db.AutoMigrate(&models.WorkerLease{}); err != nil {
		t.Fatalf("migrate the lease table: %v", err)
	}
	holder := syncinfra.NewLeaseGuard(db)
	if ok, err := holder.Claim(ctx); err != nil || !ok {
		t.Fatalf("claim: ok=%v err=%v", ok, err)
	}
	pool := &connection.Pool{ID: poolID, Name: "t", QuotaPerUnit: 500000, API: &refreshAPI{}}
	set := connection.Fixed(pool)
	// 一次「重启」是一个新的 Pusher：内存里的哈希快路径是空的，只剩库里的
	// diff 挡住重写。
	restart := func(tokens int, fence *syncinfra.LeaseGuard) *Pusher {
		p := &Pusher{DB: db, Pools: func() *connection.Pools { return set }, Every: stateEvery,
			Budget: syncinfra.NewStrictBudget(tokens, time.Hour), Egress: syncinfra.NewEgressPool(nil), Fence: fence}
		p.ensureMaps()
		return p
	}
	seedPlacement(t, db, 600, poolID, "created", idPtr(31))
	seedPlacement(t, db, 601, poolID, "created", idPtr(32))
	rows := map[int]*newapi.Channel{
		31: {ID: 31, Status: 1, UsedQuota: 500},
		32: {ID: 32, Status: 2, UsedQuota: 9},
	}
	// cached answers the two placements' cached content: "远端 id:已用额度".
	cached := func() string {
		t.Helper()
		var pls []models.ChannelPlacement
		if err := db.Where("pool_id = ?", poolID).Order("newapi_channel_id").Find(&pls).Error; err != nil {
			t.Fatalf("read the placements: %v", err)
		}
		out := make([]string, 0, len(pls))
		for _, pl := range pls {
			var c newapi.Channel
			_ = json.Unmarshal(pl.StateJson, &c)
			out = append(out, fmt.Sprintf("%d:%d", *pl.NewapiChannelId, c.UsedQuota))
		}
		return strings.Join(out, ",")
	}
	var first, second int
	apply := func(ctx context.Context, round int) (int, error) {
		p := restart(1, holder)
		if err := p.applyRows(ctx, pool, nil, rows); err != nil {
			return 0, err
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		if round == 0 {
			first = p.changedNow[poolID]
		} else {
			second = p.changedNow[poolID]
		}
		return p.changedNow[poolID], nil
	}
	applyFenced := func(ctx context.Context) error {
		// 被顶替的写者：它的守卫从未认领到租约。内容与库里的不同——不挡的话
		// 这一笔会落库。
		p := restart(1, syncinfra.NewLeaseGuard(db))
		before := cached()
		err := p.applyRows(ctx, pool, nil, map[int]*newapi.Channel{31: {ID: 31, Status: 1, UsedQuota: 900}})
		switch {
		case !errors.Is(err, errFenceLost):
			return fmt.Errorf("the cache write of a demoted worker was not refused: %v", err)
		case cached() != before:
			return fmt.Errorf("the cache write of a demoted worker changed the stored state: %s → %s", before, cached())
		}
		return err // the gate's own answer: errFenceLost, which carries ErrLeaseLost
	}

	reader, scheduler := restart(3, holder), restart(1, holder)
	conforms(t, syncinfra.SyncContract{
		Name:        "channel-refresh",
		BudgetLimit: 3,
		Take: func(ctx context.Context) bool {
			_, _, ok := reader.takeRead(ctx, poolID)
			return ok
		},
		Apply:       apply,
		ApplyFenced: applyFenced,
		Interval: func(cur time.Duration, changed int) time.Duration {
			return scheduler.driver.Advance(poolID, stateEvery, idleMax, changed)
		},
		BaseInterval: stateEvery,
		MaxInterval:  idleMax,
	})
	if first != 2 || second != 0 {
		t.Fatalf("a restarted worker wrote %d rows on its first round and %d on the replay of the same content; want 2 then 0", first, second)
	}
	if got := cached(); got != "31:500,32:9" {
		t.Fatalf("cached = %s, want the rounds' content, not the refused write's", got)
	}
}

// askedAPI 只答额度单位，并数自己被问了几次。
type askedAPI struct {
	newapi.PoolAPI
	unit float64
	asks atomic.Int64
}

func (f *askedAPI) Status(ctx context.Context) (float64, error) {
	f.asks.Add(1)
	return f.unit, nil
}

// 站点域：probeSitePool 的一次读先取一枚读额度，写额度单位的那一笔在租约
// 的事务里；节奏是配置出来的固定值（Tunables.SiteEvery），没有可拉伸的
// 东西——显式声明。
func TestSiteDomainKeepsTheSyncContracts(t *testing.T) {
	ctx := context.Background()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), siteDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Pool{}, &models.WorkerLease{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	row := models.Pool{Name: "p", BaseUrl: "https://na.example", QuotaPerUnit: 1}
	if err := db.Create(&row).Error; err != nil {
		t.Fatalf("seed pool: %v", err)
	}
	holder := syncinfra.NewLeaseGuard(db)
	if ok, err := holder.Claim(ctx); err != nil || !ok {
		t.Fatalf("claim: ok=%v err=%v", ok, err)
	}
	// 单位写入的条数：站点轮唯一会落库的一笔。数语句而不是看值变没变——
	// 同值的重写值不变，却仍是写。
	var unitWrites atomic.Int64
	if err := db.Callback().Update().After("gorm:update").Register("test:unit_writes", func(s *gorm.DB) {
		if s.Statement.Schema != nil && s.Statement.Schema.Table == "nasub_pool" {
			unitWrites.Add(1)
		}
	}); err != nil {
		t.Fatalf("register the spy: %v", err)
	}
	api := &askedAPI{unit: 500000}
	pool := &connection.Pool{ID: int64(row.Id), QuotaPerUnit: 1, API: api}
	set := connection.Fixed(pool)
	stored := func() models.Pool {
		t.Helper()
		var got models.Pool
		if err := db.First(&got, "id = ?", row.Id).Error; err != nil {
			t.Fatalf("reload the pool: %v", err)
		}
		return got
	}
	budget, egress := syncinfra.NewStrictBudget(50, time.Hour), syncinfra.NewEgressPool(nil)
	apply := func(ctx context.Context, round int) (int, error) {
		before, asks := unitWrites.Load(), api.asks.Load()
		probeSitePool(ctx, db, holder, budget, egress, set, pool, stored())
		if round == 1 && api.asks.Load() == asks {
			return 0, errors.New("the site was not asked in the replay round: a round that read nothing proves nothing")
		}
		return int(unitWrites.Load() - before), nil
	}
	applyFenced := func(ctx context.Context) error {
		// 被顶替的写者（守卫从未认领到租约），而站点报的单位与库里的不同：
		// 不挡的话这一笔会落库。
		api.unit = 777
		defer func() { api.unit = 500000 }()
		before, writes := stored().QuotaPerUnit, unitWrites.Load()
		probeSitePool(ctx, db, syncinfra.NewLeaseGuard(db), budget, egress, set, pool, stored())
		if got, n := stored().QuotaPerUnit, unitWrites.Load()-writes; got != before || n != 0 {
			return fmt.Errorf("a demoted worker's site pass touched the unit: %v → %v in %d writes", before, got, n)
		}
		// The pass only logs the abort (siteLoop has no caller to tell): the
		// wiring answers the error it aborted with.
		return syncinfra.ErrLeaseLost
	}

	// 契约一：只有 3 枚读额度的写者连跑九轮，站点只被问三次。
	probeBudget, same := syncinfra.NewStrictBudget(3, time.Hour), row
	same.QuotaPerUnit = 500000 // 与站点一致：这一段只量读，不落库
	conforms(t, syncinfra.SyncContract{
		Name:        "site-pass",
		BudgetLimit: 3,
		Take: func(ctx context.Context) bool {
			before := api.asks.Load()
			probeSitePool(ctx, db, holder, probeBudget, egress, set, pool, same)
			return api.asks.Load() > before
		},
		Apply:       apply,
		ApplyFenced: applyFenced,
		FixedRhythm: true,
	})
	if got := stored().QuotaPerUnit; got != 500000 {
		t.Fatalf("unit = %v after the rounds, want the site's 500000", got)
	}
}

// 请求日志域：每个窗口的一枚读额度由 logWindow 取；行靠明细键去重，与游标
// 同一个事务提交——每个窗口往回重叠的那两分钟重放一遍，零行入库；节奏是
// requestlogevery，固定——显式声明。
func TestRequestLogDomainKeepsTheSyncContracts(t *testing.T) {
	ctx := context.Background()
	now := time.Now().Unix()

	// 契约一：只有 3 枚读额度的写者连跑九个窗口，站点只被问三次。
	tight := site(now, consume(int64(4001), now-45, 55, 500))
	reader := logPusher(t, 94, tight)
	reader.Budget = syncinfra.NewStrictBudget(3, time.Hour)
	seedOwned(t, reader, 9401, 94, 55, 3, 9)

	api := site(now, consume(int64(3001), now-45, 55, 500), consume(int64(3002), now-40, 55, 500))
	p := logPusher(t, 93, api)
	seedOwned(t, p, 9301, 93, 55, 3, 9)
	if err := p.DB.AutoMigrate(&models.WorkerLease{}); err != nil {
		t.Fatalf("migrate the lease table: %v", err)
	}
	holder := syncinfra.NewLeaseGuard(p.DB)
	if ok, err := holder.Claim(ctx); err != nil || !ok {
		t.Fatalf("claim: ok=%v err=%v", ok, err)
	}
	sync := &requestlog.Syncer{DB: p.DB, Keep: requestlog.DefaultKeepDays * 24 * time.Hour, Fence: holder}
	p.LogSync = sync
	pool, tightPool := poolOf(p.Pools(), 93), poolOf(reader.Pools(), 94)

	// cursor answers whether pool 93 has a cursor row, where it points and
	// the reason written on it.
	cursor := func() (bool, int64, string) {
		t.Helper()
		var rows []models.RequestLogCursor
		if err := p.DB.Where("pool_id = ?", int64(93)).Limit(1).Find(&rows).Error; err != nil {
			t.Fatalf("read the cursor: %v", err)
		}
		if len(rows) == 0 {
			return false, 0, ""
		}
		return true, rows[0].CursorAt, rows[0].LastError
	}
	apply := func(ctx context.Context, round int) (int, error) {
		before, asks := len(storedLogs(t, p)), len(api.asks)
		p.logWindow(ctx, pool, api, sync)
		if round == 1 && len(api.asks) == asks {
			return 0, errors.New("the site was not asked for the replay window: a window that read nothing proves nothing")
		}
		// logWindow only logs a window that did not get through: its reason
		// is on the cursor row. A replay whose commit failed stored nothing
		// for the wrong reason — that is not idempotency.
		if _, _, reason := cursor(); reason != "" {
			return 0, fmt.Errorf("the window did not get through: %s", reason)
		}
		return len(storedLogs(t, p)) - before, nil
	}
	applyFenced := func(ctx context.Context) error {
		// 被顶替的写者（守卫从未认领到租约）读到了库里还没有的行：不挡的话
		// 行与游标都会落库，窗口的「失败原因」也会写到游标行上。
		lost := &requestlog.Syncer{DB: p.DB, Keep: sync.Keep, Fence: syncinfra.NewLeaseGuard(p.DB)}
		api.rows = append(api.rows, consume(int64(3003), now-35, 55, 500))
		before := len(storedLogs(t, p))
		found, at, reason := cursor()
		p.logWindow(ctx, pool, api, lost)
		if got := len(storedLogs(t, p)); got != before {
			return fmt.Errorf("a demoted worker's window stored %d request-log rows", got-before)
		}
		if f, a, r := cursor(); f != found || a != at || r != reason {
			return fmt.Errorf("a demoted worker's window touched the cursor row: (%v,%d,%q) → (%v,%d,%q)", found, at, reason, f, a, r)
		}
		// logWindow only logs the commit's failure: the wiring answers the
		// error the commit was refused with.
		return syncinfra.ErrLeaseLost
	}

	conforms(t, syncinfra.SyncContract{
		Name:        "request-log",
		BudgetLimit: 3,
		Take: func(ctx context.Context) bool {
			asks := len(tight.asks)
			reader.logWindow(ctx, tightPool, tight, reader.LogSync)
			return len(tight.asks) > asks
		},
		Apply:       apply,
		ApplyFenced: applyFenced,
		FixedRhythm: true,
	})
	if n := len(storedLogs(t, p)); n != 3 {
		t.Fatalf("%d rows stored after the rounds, want the three the site holds (the refused window's row included, by the rightful writer)", n)
	}
	if found, at, _ := cursor(); !found || at < now-30 {
		t.Fatalf("cursor row found = %v at %d after the rounds, want it at the window's end (about %d)", found, at, now-30)
	}
}

// 租约是在预检之后才没的——写者在预检与写之间卡过了租约期。预检挡的是
// 「开写前就已被顶替」，这里挡的是「写的中途被顶替」：门禁跑在写自己的
// 事务里，缓存批次或快照批次以 errFenceLost 结束这一轮，后面的写都不再
// 发生。
func TestCacheApplyStopsWhenTheLeaseGoesAfterThePrecheck(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name   string
		cached bool // the cache is already in step from an earlier apply: the round gets as far as the snapshot batch
	}{
		{"the cache batch is refused", false},
		{"the snapshot batch is refused", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			const poolID int64 = 62
			db := refreshDB(t)
			if err := db.AutoMigrate(&models.WorkerLease{}); err != nil {
				t.Fatalf("migrate the lease table: %v", err)
			}
			seedPlacement(t, db, 610, poolID, "created", idPtr(41))
			rows := map[int]*newapi.Channel{41: {ID: 41, Status: 1, UsedQuota: 500}}
			want := map[int]int{41: 610}

			clock := &atomic.Int64{}
			clock.Store(time.Now().Unix())
			holder := syncinfra.NewLeaseGuard(db)
			holder.Now = func() time.Time { return time.Unix(clock.Load(), 0) }
			if ok, err := holder.Claim(ctx); err != nil || !ok {
				t.Fatalf("claim: ok=%v err=%v", ok, err)
			}
			pool := &connection.Pool{ID: poolID, Name: "t", QuotaPerUnit: 500000, API: &refreshAPI{}}
			p := &Pusher{DB: db, Pools: func() *connection.Pools { return connection.Fixed(pool) }, Every: stateEvery,
				Budget: syncinfra.NewStrictBudget(1, time.Hour), Egress: syncinfra.NewEgressPool(nil), Fence: holder}
			p.ensureMaps()
			if c.cached {
				// An earlier round cached the content and named no channel, so
				// no snapshot was written or remembered.
				if err := p.applyRows(ctx, pool, nil, rows); err != nil {
					t.Fatalf("the earlier round's apply: %v", err)
				}
			}
			// 预检的续约跑在事务外。它一落下，写者就「卡」过了租约期。
			var stalls atomic.Int64
			if err := db.Callback().Raw().After("gorm:raw").Register("test:stall", func(tx *gorm.DB) {
				if _, inTx := tx.Statement.ConnPool.(gorm.TxCommitter); inTx || !strings.Contains(tx.Statement.SQL.String(), "nasub_worker_lease") {
					return
				}
				if stalls.Add(1) == 1 {
					clock.Add(int64((2 * syncinfra.LeaseTTL).Seconds()))
				}
			}); err != nil {
				t.Fatalf("register the spy: %v", err)
			}

			err := p.applyRows(ctx, pool, want, rows)
			if !errors.Is(err, errFenceLost) || !errors.Is(err, syncinfra.ErrLeaseLost) {
				t.Fatalf("apply after the lease ran out: err = %v, want errFenceLost carrying ErrLeaseLost", err)
			}
			var pl models.ChannelPlacement
			if err := db.Where("pool_id = ?", poolID).First(&pl).Error; err != nil {
				t.Fatalf("reload the placement: %v", err)
			}
			if got := pl.StateJson != nil; got != c.cached {
				t.Fatalf("placement cached = %v, want %v — only the rightful round's cache write may stand", got, c.cached)
			}
			var ch models.Channel
			if err := db.First(&ch, "id = ?", 610).Error; err != nil {
				t.Fatalf("reload the channel: %v", err)
			}
			if ch.CachedStatus != nil || ch.CachedUsedQuota != nil {
				t.Fatalf("a snapshot landed after the lease ran out: status %v, quota %v", ch.CachedStatus, ch.CachedUsedQuota)
			}
			p.mu.Lock()
			remembered := len(p.lastSnap)
			p.mu.Unlock()
			if remembered != 0 {
				t.Fatalf("%d snapshots remembered as written by a round that never wrote them", remembered)
			}
		})
	}
}
