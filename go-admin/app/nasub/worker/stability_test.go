package worker

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	dto "github.com/prometheus/client_model/go"

	"github.com/prometheus/client_golang/prometheus"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/syncinfra"
)

// 同步链路稳定性加固的回归（既有审计线索的复核结论）：
//   - 尾部读撞上 429/熔断不再起全量对账（那一声只是站点要时间）；
//   - 站点不在活跃集里时，「客户端没有批量接口」不下结论；
//   - 先于循环拿到的那把池锁，就是之后所有人用的同一把；
//   - 等池锁的轮次被自己的 ctx 截断，不在锁上耗过任务时限；
//   - 放弃一次创建，nasub_push_failures_total 走一格。

// 尾部读撞上限流：这一轮到此为止，窗口留着下一轮接着读——不因一声 429 起
// 一趟全量对账（站点缓过来后要白读上百页）。其它读不出（如 5xx）照旧回退
// 全量：尾部读不出时全量对账是兜底。
func TestARateLimitedTailReadStartsNoFullPass(t *testing.T) {
	api := &refreshAPI{enabled: 9, disabled: 1, rows: map[int]*newapi.Channel{},
		tailErr: &newapi.RateLimitedError{Method: "GET", Path: "/api/log/export"}}
	p, pool := refreshPusher(t, api, 87)
	seedPlacement(t, p.DB, 500, 87, "created", idPtr(11))
	p.ensureMaps()
	c := p.cur(87)
	low, top := time.Now().Add(-time.Hour).Unix(), time.Now().Unix()
	c.tail, c.tailTop = low, top

	for name, terr := range map[string]error{
		"限流":    &newapi.RateLimitedError{Method: "GET", Path: "/api/log/export"},
		"熔断器打开": &newapi.BreakerOpenError{Resource: "nasub:upstream:http://site"},
	} {
		api.tailErr = terr
		_, err := p.targeted(context.Background(), pool, time.Minute)
		if !errors.Is(err, terr) {
			t.Fatalf("%s: the round's error = %v, want the site's", name, err)
		}
		if c.pass != nil {
			t.Fatalf("%s: a rate-limited tail read started a full pass", name)
		}
		if c.tail != low || c.tailTop != top {
			t.Fatalf("%s: the window moved (low=%d top=%d), want it kept for the next round", name, c.tail, c.tailTop)
		}
	}

	api.tailErr = &newapi.StatusError{Method: "GET", Path: "/api/log/export", Status: 500}
	if _, err := p.targeted(context.Background(), pool, time.Minute); err == nil {
		t.Fatal("an unreadable tail must still be the round's error")
	}
	if c.pass == nil {
		t.Fatal("an ordinary tail failure must start the fallback full pass")
	}
}

// 站点不在活跃集里（启动时还没装进来、已删除）：批量接口无从问起，这时不
// 下「没有批量接口」的结论——那会把一次暂时的缺席记成 6 小时的逐条补推。
func TestABatchForAPoolOutsideTheLiveSetConcludesNothing(t *testing.T) {
	nothingLive := connection.Fixed() // the live set before the stored pools are in
	p := &Pusher{DB: refreshDB(t), Pools: func() *connection.Pools { return nothingLive },
		Budget: syncinfra.NewStrictBudget(200, time.Hour), Egress: syncinfra.NewEgressPool(nil)}
	p.ensureMaps()
	seedStatusJob(t, p, 40501, 501, 1)
	seedStatusJob(t, p, 40502, 502, 1)

	if !p.drainStatusBatch(context.Background()) {
		t.Fatal("the batch was not taken")
	}
	if p.driver.Flag(86, "batchstatus") {
		t.Fatal("a pool outside the live set was recorded as lacking the batch endpoint")
	}

	// 站点在活跃集里、它的客户端确实没有批量接口：结论下得下来。
	bare := &singleOnlyAPI{multiPageAPI: &multiPageAPI{}}
	inTheSet := connection.Fixed(&connection.Pool{ID: 86, Name: "p86", QuotaPerUnit: 500000, API: bare})
	q := &Pusher{DB: refreshDB(t), Pools: func() *connection.Pools { return inTheSet },
		Budget: syncinfra.NewStrictBudget(200, time.Hour), Egress: syncinfra.NewEgressPool(nil)}
	q.ensureMaps()
	seedStatusJob(t, q, 40503, 503, 1)
	seedStatusJob(t, q, 40504, 504, 1)
	if !q.drainStatusBatch(context.Background()) {
		t.Fatal("the batch of the live pool was not taken")
	}
	if !q.driver.Flag(86, "batchstatus") {
		t.Fatal("a live pool whose client has no batch endpoint was not flagged")
	}
}

// singleOnlyAPI 是没有批量接口的客户端：只有单条启停。
type singleOnlyAPI struct{ *multiPageAPI }

func (f *singleOnlyAPI) SetStatus(context.Context, int, int) (bool, error) { return true, nil }

// 一把池锁只有一把：Asynq 的账单核对抢在循环之前拿到的那把，循环起来之后
// 不得被换成另一把——否则同一站点的游标会被两个各持「池锁」的读者同时读写。
func TestThePoolLockTakenBeforeTheLoopsIsTheLocksOwn(t *testing.T) {
	p := &Pusher{}
	first := p.poolLock(5)
	p.ensureMaps()
	if p.poolLock(5) != first {
		t.Fatal("ensureMaps replaced the pool lock a bill check was already holding")
	}
	if p.poolLock(6) == first {
		t.Fatal("two pools share a lock")
	}
}

// 等池锁的轮次被自己的 ctx 截断：站点被一轮长对账/复刻握着时，Asynq 的同步
// 任务不会在锁上耗过任务时限（每次重试再耗一个），轮次不跑、原样交回 ctx 的
// 错误；锁在其时限内空出来则照常跑。
func TestARoundWaitingForThePoolLockGivesUpWhenItsContextEnds(t *testing.T) {
	var lk sync.Mutex
	lk.Lock() // a resync holds the pool
	driver := NewSyncDriver("test")
	ran := false
	round := func(context.Context) (int, error) { ran = true; return 0, nil }

	short, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	if err := driver.Do(short, 7, &lk, round); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waiting past the deadline = %v, want the context's own error", err)
	}
	if ran {
		t.Fatal("the round ran although its context had ended")
	}
	if lk.TryLock() {
		lk.Unlock()
		t.Fatal("the waiter is still sitting on the lock it gave up on")
	}

	go func() {
		time.Sleep(20 * time.Millisecond)
		lk.Unlock()
	}()
	long, cancelLong := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelLong()
	if err := driver.Do(long, 7, &lk, round); err != nil || !ran {
		t.Fatalf("the round after the lock came free: ran=%v err=%v", ran, err)
	}
}

// 十秒拍让位：实时/审计读没拿到池锁时留一笔，请求日志的多窗追读在两个窗口
// 之间等出一拍（锁空着），下一拍就能轮到——窗口背靠背时锁只空一瞬，一直追
// 不上的站点把自己的实时读与审计读饿了大半轮。标记用完即清，预算耗尽不硬等。
func TestTheLogPassYieldsABeatToTheTicksItShutOut(t *testing.T) {
	old := beatWait
	beatWait = 40 * time.Millisecond
	t.Cleanup(func() { beatWait = old })

	p := &Pusher{}
	p.ensureMaps()
	lk := p.poolLock(88)

	// 没有拍被挡：不等，直接续下一个窗口。
	bare, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancel()
	if !p.yieldToBeats(bare, 88) {
		t.Fatal("with no beat shut out the pass must go straight on")
	}

	// 挡了一拍：让出一拍，锁在这期间是空的——下一拍的 TryLock 拿得到。
	p.beatMissed(88)
	var ticked atomic.Bool
	go func() {
		time.Sleep(10 * time.Millisecond)
		if lk.TryLock() {
			ticked.Store(true)
			lk.Unlock()
		}
	}()
	started := time.Now()
	patient, cancelPatient := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelPatient()
	if !p.yieldToBeats(patient, 88) {
		t.Fatal("a pass with budget must go on after its beat")
	}
	if !ticked.Load() {
		t.Fatal("the tick found the lock still taken during the beat the pass gave up")
	}
	if time.Since(started) < 20*time.Millisecond {
		t.Fatal("the pass did not wait out the beat")
	}

	// 标记用完即清：没有新的一拍被挡，下一回不等。
	again, cancelAgain := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancelAgain()
	if !p.yieldToBeats(again, 88) {
		t.Fatal("the note is spent: the next window must not wait again")
	}

	// 预算耗尽时让位不硬等。
	p.beatMissed(88)
	spent, cancelSpent := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancelSpent()
	if p.yieldToBeats(spent, 88) {
		t.Fatal("a pass out of budget must not go on")
	}
}

// 挡拍的登记来自十秒拍自己：池锁被别人握着时它让位并留一笔。
func TestTheBeatsNoteThePoolTheyWereShutOutOf(t *testing.T) {
	q := &Pusher{}
	q.ensureMaps()
	held := q.poolLock(89)
	held.Lock()
	pool := &connection.Pool{ID: 89}
	q.auditPool(context.Background(), pool, nil)
	q.realtimePool(context.Background(), pool, nil)
	held.Unlock()
	q.mu.Lock()
	missed := q.beatsMissed[89]
	q.mu.Unlock()
	if !missed {
		t.Fatal("a beat that found the pool taken left no note for the pass holding it")
	}
}

// 核对窗口是核对的硬截止：站点不可用（停用、已删除）时读不了，窗口内的行照
// 旧两分钟一拍推后；窗口一过就收行——此前收行只发生在读到数之后，站点一直
// 不回来，这一拍（一次库读、一次库写、一次续期）就永远空转下去。
func TestABillWatchEndsWithItsWindowWhileItsSiteIsAway(t *testing.T) {
	ctx := context.Background()
	nothingLive := connection.Fixed()
	p := &Pusher{DB: refreshDB(t), Pools: func() *connection.Pools { return nothingLive },
		Budget: syncinfra.NewStrictBudget(200, time.Hour), Egress: syncinfra.NewEgressPool(nil)}
	p.ensureMaps()
	channels.RegisterBillCheck(ctx, p.DB, 86, 21, 501, "disabled", "ch")
	now := time.Now().Unix()
	if err := p.DB.Exec("UPDATE nasub_bill_check SET due_at = ? WHERE channel_id = ?", now, 501).Error; err != nil {
		t.Fatal(err)
	}

	// 窗口内：不读也不收，推后一个周期。
	closed, retryAfter, err := p.CheckOneBill(ctx, 86, 501, 21)
	if closed || err != nil || retryAfter <= 0 {
		t.Fatalf("inside the window: closed=%v retryAfter=%v err=%v, want the read put off", closed, retryAfter, err)
	}
	var row models.BillCheck
	if err := p.DB.Where("channel_id = ?", 501).First(&row).Error; err != nil || row.Done {
		t.Fatalf("inside the window the watch was closed (%v)", err)
	}

	// 窗口已过：收行，不再续期。
	if err := p.DB.Exec("UPDATE nasub_bill_check SET due_at = ?, until = ? WHERE channel_id = ?", now, now-1, 501).Error; err != nil {
		t.Fatal(err)
	}
	if closed, retryAfter, err := p.CheckOneBill(ctx, 86, 501, 21); !closed || err != nil || retryAfter != 0 {
		t.Fatalf("past the window: closed=%v retryAfter=%v err=%v, want the watch closed with no follow-up", closed, retryAfter, err)
	}
	if err := p.DB.Where("channel_id = ?", 501).First(&row).Error; err != nil || !row.Done {
		t.Fatalf("past the window the watch is still open (%v)", err)
	}
}

// 看板读与其余读同一条预算入口：令牌取在出口池给的线路上（代理池配了就
// 走代理），结果回灌到它出去的那条线路——此前看板手写 Allow 只走直连，是代
// 理池唯一不生效的读，429 也只凉直连那一条。
func TestTheBoardAsksTheBudgetThroughTheSharedEgress(t *testing.T) {
	budget := syncinfra.NewStrictBudget(10, time.Hour)
	r := newBoardRunner(nil)
	r.budget = func() *syncinfra.Budget { return budget }
	routes := syncinfra.NewEgressPool([]string{"socks5://127.0.0.1:1080"})
	r.egress = func() *syncinfra.EgressPool { return routes }
	ctx := context.Background()
	// 出口池轮转着发线路：第一回直连，第二回代理。
	for i := 0; i < 2; i++ {
		if _, ok := r.fs.Take(ctx, 5); !ok {
			t.Fatalf("take %d: the budget refused a call it had tokens for", i+1)
		}
	}
	r.fs.Note(5, &newapi.RateLimitedError{Method: "GET", Path: "/api/log/stat"})
	if budget.IsCooling(5, 0) {
		t.Fatal("the 429 cooled the direct route: the call did not leave on the egress route")
	}
	if !budget.IsCooling(5, 1) {
		t.Fatal("the 429 did not cool the route the call left on")
	}
	if !r.cooling(budget, 5) || r.cooling(budget, 6) {
		t.Fatal("cooling must follow the 429's pool, whichever route it came in on")
	}
}

// giveUpAPI 是一个渠道列表为空的站点：按备注找回建过的渠道找不到，创建被
// 判为「站点明确拒绝」而放弃。
type giveUpAPI struct{ *multiPageAPI }

func (f *giveUpAPI) RecentChannels(context.Context, int) ([]newapi.ListedChannel, int, error) {
	return nil, 0, nil
}

// 放弃一次创建（投放转 failed）：nasub_push_failures_total 走一格——这个仪
// 表注册了却从没人记过。
func TestGivingUpACreateTicksTheCounter(t *testing.T) {
	api := &giveUpAPI{multiPageAPI: &multiPageAPI{}}
	pool := &connection.Pool{ID: 86, Name: "p86", QuotaPerUnit: 500000, API: api}
	set := connection.Fixed(pool)
	p := &Pusher{DB: refreshDB(t), Pools: func() *connection.Pools { return set },
		Budget: syncinfra.NewStrictBudget(200, time.Hour), Egress: syncinfra.NewEgressPool(nil)}
	p.ensureMaps()
	seedPlacement(t, p.DB, 500, 86, "pushing", nil)

	before := counterOf(t, pushFailures)
	p.run(context.Background(), channels.Job{ChannelID: 500, PoolID: 86, State: "pushing", Remark: "not-on-the-site"})
	if got := counterOf(t, pushFailures); got != before+1 {
		t.Fatalf("nasub_push_failures_total = %v after a create was given up, want %v", got, before+1)
	}
	var pl models.ChannelPlacement
	if err := p.DB.First(&pl, "channel_id = ?", 500).Error; err != nil || pl.State != "failed" {
		t.Fatalf("placement = %+v (%v), want failed", pl, err)
	}
}

// counterOf reads a counter's current value (the testutil package would pull
// modules go.mod does not list for one read).
func counterOf(t *testing.T, c prometheus.Counter) float64 {
	t.Helper()
	var m dto.Metric
	if err := c.Write(&m); err != nil {
		t.Fatalf("read the counter: %v", err)
	}
	return m.GetCounter().GetValue()
}
