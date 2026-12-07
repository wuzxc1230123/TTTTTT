package worker

import (
	"context"
	"testing"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/syncinfra"
)

// 深入审核（2026-12-06）的回归。上一轮修复有三处缺陷、两处只靠"现有测试没
// 红"背书，都在这里钉住：写路径的预算记在直连路由上、每日 sweep 翻页/按池
// 跳过/到点收手、实时与审计游标的有界回退、复刻收尾不误杀更新的任务、
// 账单核对的队列入口与常规轮互斥、上号补偿的按名回读不止三页。

// 写是直连发出的，所以预算记在 slot 0。多出口部署下不得跟着出口轮转取
// 令牌：请求不从那条路由走，它的额度会被白花，它的冷却也打不到真正发
// 请求、真正收到 429 的直连。
func TestTakeWriteIsAccountedOnTheDirectRoute(t *testing.T) {
	const poolID int64 = 907
	b := syncinfra.NewStrictBudget(10, time.Hour)
	p := &Pusher{Budget: b, Egress: syncinfra.NewEgressPool([]string{"socks5://127.0.0.1:1080"})}
	if p.Egress.Size() != 2 {
		t.Fatalf("fixture wants two egress slots, got %d", p.Egress.Size())
	}
	ctx := context.Background()
	direct, proxy := b.Remaining(ctx, poolID, 0), b.Remaining(ctx, poolID, 1)
	for range 3 { // 轮转起点每次不同：连取三次才暴露"跟着轮转走"的记法
		if err := p.takeWrite(ctx, poolID); err != nil {
			t.Fatalf("takeWrite: %v", err)
		}
	}
	if got := b.Remaining(ctx, poolID, 0); got != direct-3 {
		t.Fatalf("direct slot: %d tokens left, want %d — every write is accounted here", got, direct-3)
	}
	if got := b.Remaining(ctx, poolID, 1); got != proxy {
		t.Fatalf("proxy slot: %d tokens left, want %d untouched — no write leaves through it", got, proxy)
	}
	// 出口槽的冷却与写无关；直连槽冷却才挡写。
	b.Cooldown(poolID, 1, time.Minute)
	if err := p.takeWrite(ctx, poolID); err != nil {
		t.Fatalf("a cooling proxy slot must not stop a direct write: %v", err)
	}
	b.Cooldown(poolID, 0, time.Minute)
	if err := p.takeWrite(ctx, poolID); err == nil {
		t.Fatal("a cooling direct slot must defer writes")
	}
}

// sweepPusher 装配一个带真实预算的 Pusher：sweep 走统一读预算，裸装配
// （stateRate）的兜底路径不能代表线上。
func sweepPusher(t *testing.T, tokens int, window time.Duration, ps ...*connection.Pool) *Pusher {
	t.Helper()
	return &Pusher{DB: refreshDB(t), Pools: func() *connection.Pools { return connection.Fixed(ps...) },
		Budget: syncinfra.NewStrictBudget(tokens, window), Egress: syncinfra.NewEgressPool(nil)}
}

// seedClosedWatch 造一条已关闭的核对：渠道 + 投放 + done 的核对行，关闭于
// ageSec 秒之前。
func seedClosedWatch(t *testing.T, p *Pusher, channelID int, poolID int64, newapiID, ageSec int) {
	t.Helper()
	seedPlacement(t, p.DB, channelID, poolID, "created", idPtr(newapiID))
	now := time.Now()
	row := models.BillCheck{ChannelId: channelID, PoolId: poolID, NewApiId: newapiID, Done: true,
		FirstSeen: now.Unix() - 3600, Until: now.Unix() - 3500}
	if err := p.DB.Create(&row).Error; err != nil {
		t.Fatalf("seed bill check %d: %v", channelID, err)
	}
	if err := p.DB.Model(&models.BillCheck{}).Where("channel_id = ?", channelID).
		Update("updated_at", now.Add(-time.Duration(ageSec)*time.Second)).Error; err != nil {
		t.Fatalf("stamp bill check %d: %v", channelID, err)
	}
}

// 窗口里的行多于一页时翻页读空：205 条每条恰好读一次。少于 205 = 游标跳
// 行或旧实现的 100 条硬上限又回来了；多于 205 = 游标重读。
func TestSweepPagesPastOneHundred(t *testing.T) {
	api := &statAPI{stat: newapi.LogStat{Quota: 100}}
	const want = billSweepPage*2 + 5
	p := sweepPusher(t, want+10, time.Hour,
		&connection.Pool{ID: 84, Name: "p84", QuotaPerUnit: 500000, API: api})
	for i := range want {
		seedClosedWatch(t, p, 20000+i, 84, 500+i, 60+i)
	}
	p.sweepRecentBillChecks(context.Background())
	if api.calls != want {
		t.Fatalf("log-stat read %d times, want %d — every closed watch exactly once", api.calls, want)
	}
}

// 一个池的读预算没回来，只跳过它自己的行。各行按 updated_at 跨池混排：遇
// 干池就整趟中止的话，排在它后面的池一条都扫不到——活跃大站的预算本来就
// 常被打满，那等于每天都不扫。
func TestSweepDryPoolDoesNotStopTheOthers(t *testing.T) {
	dry, live := &statAPI{stat: newapi.LogStat{Quota: 100}}, &statAPI{stat: newapi.LogStat{Quota: 100}}
	poolA := &connection.Pool{ID: 81, Name: "dry", QuotaPerUnit: 500000, API: dry}
	poolB := &connection.Pool{ID: 82, Name: "live", QuotaPerUnit: 500000, API: live}
	p := sweepPusher(t, 50, time.Hour, poolA, poolB)
	// 干池的两条排在前面（都没有复核戳，按 id），活着的那条排在它们后面。
	seedClosedWatch(t, p, 30001, 81, 1, 60)
	seedClosedWatch(t, p, 30002, 81, 2, 61)
	seedClosedWatch(t, p, 30003, 82, 3, 62)
	p.Budget.Cooldown(81, 0, time.Minute)
	p.sweepRecentBillChecks(context.Background())
	if dry.calls != 0 {
		t.Fatalf("the cooling pool was read %d times, want 0", dry.calls)
	}
	if live.calls != 1 {
		t.Fatalf("the live pool's watch was read %d times, want 1 — a dry pool must not end the sweep", live.calls)
	}
}

// sweep 与当日冻结同属一轮且排在冻结前面：到点必须收手，不能把轮次预算花在
// 读上让冻结到点失败（而且每轮都失败——sweep 不改任何行，重来的还是同一批）。
func TestSweepStopsAtItsDeadline(t *testing.T) {
	api := &statAPI{stat: newapi.LogStat{Quota: 100}}
	// 两枚令牌、2 秒补一枚：第三条要等——等的那一刻就是到点收手的现场。
	p := sweepPusher(t, 2, 4*time.Second,
		&connection.Pool{ID: 85, Name: "p85", QuotaPerUnit: 500000, API: api})
	for i := range 5 {
		seedClosedWatch(t, p, 31000+i, 85, 10+i, 60+i)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	started := time.Now()
	p.sweepRecentBillChecks(ctx)
	if took := time.Since(started); took > 2*time.Second {
		t.Fatalf("the sweep ran %s against a 400ms deadline: it must stop at its time box", took)
	}
	if api.calls != 2 {
		t.Fatalf("log-stat read %d times, want the 2 the budget allowed before the deadline", api.calls)
	}
	if freezeReserve >= roundBudgetMax {
		t.Fatalf("freezeReserve %v must stay inside the round's %v: the freeze runs after the sweep",
			freezeReserve, roundBudgetMax)
	}
}

// closedDB 是一个开过又关掉的库：每条查询都报错，不崩。
func closedDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := refreshDB(t)
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("raw db: %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}
	return db
}

// 读到了却没落库（这里：读不到本地归属）：窗口还短就把游标放回窗口下沿，
// 下一拍重读；窗口已经超过 realtimeRetrySpan 的就此放下。回退不封顶的话，
// 落库持续失败时游标被钉死，窗口每拍涨 10 秒，重导出会把该池的读预算吃光。
func TestRealtimeRollbackIsBounded(t *testing.T) {
	cases := []struct {
		name string
		age  int64 // 窗口下沿距今的秒数
		back bool
	}{
		{"a short window is re-read", 30, true},
		{"a window past the span is let go", int64(realtimeRetrySpan.Seconds()) + 60, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			api := &fastPoolAPI{multiPageAPI: &multiPageAPI{},
				exportDeltas: []newapi.LogDelta{{ChannelID: 55, QuotaSum: 1, Count: 1}}}
			pool := &connection.Pool{ID: 98, Name: "p98", QuotaPerUnit: 500000, API: api}
			p := &Pusher{DB: closedDB(t), Pools: func() *connection.Pools { return connection.Fixed(pool) },
				Budget: syncinfra.NewStrictBudget(50, time.Hour), Egress: syncinfra.NewEgressPool(nil)}
			p.ensureMaps() // 线上入口 RealtimeTick 先建表；这里直接驱动单池
			low := time.Now().Unix() - c.age
			p.cur(pool.ID).realtimeAt = low
			p.realtimePool(context.Background(), pool, api)
			if api.exportCalls != 1 {
				t.Fatalf("export called %d times, want 1", api.exportCalls)
			}
			got := p.cur(pool.ID).realtimeAt
			if c.back && got != low {
				t.Fatalf("cursor = %d, want the window's lower bound %d put back for a re-read", got, low)
			}
			if !c.back && got <= low {
				t.Fatalf("cursor = %d, want it moved past %d: a window wider than the span is let go", got, low)
			}
		})
	}
}

// 审计路径同一条纪律：事件只在窗口里待一次，回退让下一拍重读；同样有界。
func TestAuditRollbackIsBounded(t *testing.T) {
	cases := []struct {
		name string
		age  int64
		back bool
	}{
		{"a short window is re-read", 30, true},
		{"a window past the span is let go", int64(realtimeRetrySpan.Seconds()) + 60, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			api := &fastPoolAPI{multiPageAPI: &multiPageAPI{},
				auditSum: newapi.ChannelAuditSummary{ChannelIDs: []int{55}}}
			pool := &connection.Pool{ID: 99, Name: "p99", QuotaPerUnit: 500000, API: api}
			p := &Pusher{DB: closedDB(t), Pools: func() *connection.Pools { return connection.Fixed(pool) },
				Budget: syncinfra.NewStrictBudget(50, time.Hour), Egress: syncinfra.NewEgressPool(nil)}
			p.ensureMaps() // 同上：直接驱动单池
			low := time.Now().Unix() - c.age
			p.cur(pool.ID).auditAt = low
			p.auditPool(context.Background(), pool, api)
			if api.auditCalls != 1 {
				t.Fatalf("audit events called %d times, want 1", api.auditCalls)
			}
			got := p.cur(pool.ID).auditAt
			if c.back && got != low {
				t.Fatalf("cursor = %d, want the window's lower bound %d put back for a re-read", got, low)
			}
			if !c.back && got <= low {
				t.Fatalf("cursor = %d, want it moved past %d: a window wider than the span is let go", got, low)
			}
		})
	}
}

// firstWindowPusher：没有游标、库已关（本地归属读不到 → 回退）的装配。
func firstWindowPusher(t *testing.T, pool *connection.Pool) *Pusher {
	t.Helper()
	p := &Pusher{DB: closedDB(t), Pools: func() *connection.Pools { return connection.Fixed(pool) },
		Budget: syncinfra.NewStrictBudget(50, time.Hour), Egress: syncinfra.NewEgressPool(nil)}
	p.ensureMaps() // 线上入口 RealtimeTick 先建表；这里直接驱动单池
	return p
}

// assertFirstWindow：游标落在这一窗的下沿上（最近 10 秒 + 5 秒余量）。
func assertFirstWindow(t *testing.T, before, got int64) {
	t.Helper()
	want := before - int64(realtimeEvery.Seconds()) - 5
	if got < want || got > want+2 {
		t.Fatalf("cursor = %d, want the first window's lower bound near %d — 0 or the present drops half the window",
			got, want)
	}
}

// 首拍没有游标：窗口下沿是现算的（最近 15 秒）。回退要落到这个下沿上，而不是
// "上一拍的游标"——那一拍没有游标，退到 0 会让下一拍只读最近 15 秒，这一窗的
// 前半截就没人再读。
func TestRollbackLandsOnTheFirstWindowLowerBound(t *testing.T) {
	before := time.Now().Unix()
	t.Run("realtime", func(t *testing.T) {
		api := &fastPoolAPI{multiPageAPI: &multiPageAPI{},
			exportDeltas: []newapi.LogDelta{{ChannelID: 55, QuotaSum: 1, Count: 1}}}
		pool := &connection.Pool{ID: 96, Name: "p96", QuotaPerUnit: 500000, API: api}
		p := firstWindowPusher(t, pool)
		p.realtimePool(context.Background(), pool, api)
		assertFirstWindow(t, before, p.cur(pool.ID).realtimeAt)
	})
	t.Run("audit", func(t *testing.T) {
		api := &fastPoolAPI{multiPageAPI: &multiPageAPI{},
			auditSum: newapi.ChannelAuditSummary{ChannelIDs: []int{55}}}
		pool := &connection.Pool{ID: 97, Name: "p97", QuotaPerUnit: 500000, API: api}
		p := firstWindowPusher(t, pool)
		p.auditPool(context.Background(), pool, api)
		assertFirstWindow(t, before, p.cur(pool.ID).auditAt)
	})
}

// 复刻收尾只清更早启动的 running 行。老 walker 跑过 30 分钟时管理员重新触发，
// StartResyncJob 超龄判死放行新任务；新任务行是合法的后续（老 walker 收尾后
// 由 resyncLoop 认领），不得被它的收尾标成"被其他复刻任务覆盖"。
func TestFinishResyncJobKeepsANewerRunningJob(t *testing.T) {
	p := resyncPusher(t, &resyncAPI{refreshAPI: &refreshAPI{}}, 93)
	now := time.Now().Unix()
	rows := []models.ResyncJob{
		{State: "running", StartedAt: now - 40*60}, // 早于本任务的残行：死写者留下的垃圾
		{State: "running", StartedAt: now - 31*60}, // 本任务：老 walker 还在收尾
		{State: "running", StartedAt: now},         // 超龄判死后放行的新任务
	}
	for i := range rows {
		if err := p.DB.Create(&rows[i]).Error; err != nil {
			t.Fatalf("seed job %d: %v", i, err)
		}
	}
	channels.FinishResyncJob(context.Background(), p.DB, int(rows[1].Id), "done", "", "", 0)
	if got := jobRow(t, p, int(rows[0].Id)); got.State != "failed" {
		t.Fatalf("the older leftover = %q, want failed", got.State)
	}
	if got := jobRow(t, p, int(rows[1].Id)); got.State != "done" {
		t.Fatalf("the finishing job = %q, want done", got.State)
	}
	if got := jobRow(t, p, int(rows[2].Id)); got.State != "running" || got.Error != "" {
		t.Fatalf("the newer job = %q (%q), want it left running for the resync loop", got.State, got.Error)
	}
}

// 账单核对的队列入口与常规轮互斥。常规轮正占着这个池时让位、推迟一小拍
// （p.DB 留空：碰库即崩，证明它在读核对行之前就让位了）。
func TestCheckOneBillYieldsWhileThePoolIsHeld(t *testing.T) {
	p := &Pusher{Pools: func() *connection.Pools {
		return connection.Fixed(&connection.Pool{ID: 92, QuotaPerUnit: 500000, API: &refreshAPI{}})
	}}
	lk := p.poolLock(92)
	lk.Lock()
	closed, after, err := p.CheckOneBill(context.Background(), 92, 1, 1)
	lk.Unlock()
	if closed || err != nil || after != 30*time.Second {
		t.Fatalf("while the pool is held: closed=%v after=%v err=%v, want a 30s defer", closed, after, err)
	}
}

// 常规轮在池锁内走不加重锁的内层：同一把锁下直调不会把自己锁死。
func TestCheckOneBillInlineRunsUnderTheHeldLock(t *testing.T) {
	p := &Pusher{DB: refreshDB(t), Pools: func() *connection.Pools {
		return connection.Fixed(&connection.Pool{ID: 92, QuotaPerUnit: 500000, API: &refreshAPI{}})
	}}
	if err := p.DB.Create(&models.BillCheck{ChannelId: 1, PoolId: 92, NewApiId: 1, Done: true,
		Until: time.Now().Unix()}).Error; err != nil {
		t.Fatalf("seed bill check: %v", err)
	}
	lk := p.poolLock(92)
	lk.Lock()
	closed, after, err := p.checkOneBill(context.Background(), 92, 1, 1)
	lk.Unlock()
	if !closed || err != nil || after != 0 {
		t.Fatalf("inline under the held lock: closed=%v after=%v err=%v, want the closed row answered", closed, after, err)
	}
}

// remarkAPI 应答上号补偿的按名回读；其它方法留着 nil（调到即崩）。
type remarkAPI struct {
	newapi.PoolAPI
	pages map[int][]newapi.ListedChannel
	total int
	reads []int
}

func (f *remarkAPI) RecentChannels(ctx context.Context, page int) ([]newapi.ListedChannel, int, error) {
	f.reads = append(f.reads, page)
	return f.pages[page], f.total, nil
}

// 上号补偿的按名回读不止三页：站点在窗口内新建了几百条渠道时，匹配行排在
// 第 4、5 页也得读到——读不到就把已经推成功的上号误报成"未能推送"并永久失败。
func TestByRemarkReadsPastThreePages(t *testing.T) {
	api := &remarkAPI{pages: map[int][]newapi.ListedChannel{}, total: 5 * newapi.ChannelPageSize}
	now := time.Now().Unix()
	for page := 1; page <= 5; page++ {
		rows := make([]newapi.ListedChannel, newapi.ChannelPageSize)
		for i := range rows {
			rows[i] = newapi.ListedChannel{Channel: newapi.Channel{ID: page*1000 + i, CreatedTime: now},
				Remark: "someone-else"}
		}
		api.pages[page] = rows
	}
	pool := &connection.Pool{ID: 94, Name: "p94", QuotaPerUnit: 500000, API: api}
	p := &Pusher{Pools: func() *connection.Pools { return connection.Fixed(pool) }, stateRate: *budget(50)}
	found, err := p.byRemark(context.Background(), pool,
		channels.Job{ChannelID: 1, PoolID: 94, Remark: "portal:u1:a1:none", StartedAt: now})
	if err != nil {
		t.Fatalf("byRemark: %v", err)
	}
	if found || len(api.reads) != 5 {
		t.Fatalf("found=%v pages read=%v, want all 5 pages read (not stopped at page 3) and no match", found, api.reads)
	}
}

// sweepStatAPI 记下兜底复核读过哪些站点渠道 id。
type sweepStatAPI struct {
	newapi.PoolAPI
	ids []int
}

func (f *sweepStatAPI) LogStat(ctx context.Context, channelID int, q newapi.LogQuery) (newapi.LogStat, error) {
	f.ids = append(f.ids, channelID)
	return newapi.LogStat{Quota: 100}, nil
}

// 窗口里的行比一趟读得完的多：下一趟从这一趟停下的地方接着读。此前每一趟
// 都从最新关闭的一头重新开始，排在后面的行直到滚出 48h 窗口都没被补读过
// ——迟到入账进了不了账单。被预算留下的行排在下一趟最前面，读到过的最后。
func TestSweepPicksUpWhereTheLastRunStopped(t *testing.T) {
	api := &sweepStatAPI{}
	// 三枚令牌：一趟只读得了三条。
	p := sweepPusher(t, 3, time.Hour,
		&connection.Pool{ID: 86, Name: "p86", QuotaPerUnit: 500000, API: api})
	for i := range 6 {
		seedClosedWatch(t, p, 32000+i, 86, 700+i, 60+i)
	}
	ctx := context.Background()
	p.sweepRecentBillChecks(ctx)
	if got := api.ids; len(got) != 3 || got[0] != 700 || got[2] != 702 {
		t.Fatalf("first run read %v, want the three the budget allowed (700..702)", got)
	}

	// 第二趟：预算回来了，上一趟的戳拨回一天之前（行还在窗口里）。
	p.Budget = syncinfra.NewStrictBudget(3, time.Hour)
	if err := p.DB.Exec("UPDATE nasub_bill_check SET due_at = due_at - ?", int64((24 * time.Hour).Seconds())).Error; err != nil {
		t.Fatal(err)
	}
	api.ids = nil
	p.sweepRecentBillChecks(ctx)
	if got := api.ids; len(got) != 3 || got[0] != 703 || got[2] != 705 {
		t.Fatalf("second run read %v, want the three the first run left behind (703..705)", got)
	}
}
