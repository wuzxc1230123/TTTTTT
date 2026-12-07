package worker

import (
	"context"
	"errors"
	"testing"
	"time"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/syncinfra"
)

// 读失败的活性。此前两条路都会被一个坏点卡死：点读在第一个失败的 id 上
// 停下，全量对账在第一个失败的页上停下——那个 id（或那一页）每次都失败时，
// 积压里排在它后面的渠道永远读不到，而积压非空又让这个站点的刷新永远
// 走积压这条路：探测、定向刷新、全量对账全部停摆，每分钟一次注定失败的
// 调用，直到有人重启。这里钉住：越过失败处继续读，连续失败的 id/页放弃。

// flakyAPI 是列表与点读的替身：pageErr / idErr 里的页与 id 每次都按给定
// 错误失败，并记下每次点读与探测。
type flakyAPI struct {
	*multiPageAPI
	pageErr map[int]error
	idErr   map[int]error
	idTries []int
	probes  int
}

func (f *flakyAPI) RecentEnabled(ctx context.Context, page int) ([]newapi.ListedChannel, int, error) {
	f.enabledCalls = append(f.enabledCalls, page)
	if err := f.pageErr[page]; err != nil {
		return nil, 0, err
	}
	return f.multiPageAPI.RecentEnabled(ctx, page)
}

func (f *flakyAPI) Channel(ctx context.Context, id int) (newapi.Channel, error) {
	f.idTries = append(f.idTries, id)
	if err := f.idErr[id]; err != nil {
		return newapi.Channel{}, err
	}
	return f.multiPageAPI.Channel(ctx, id)
}

func (f *flakyAPI) ChannelProbe(ctx context.Context, status int) (int, map[string]int, error) {
	f.probes++
	return f.multiPageAPI.ChannelProbe(ctx, status)
}

func flakyPusher(t *testing.T, api *flakyAPI) (*Pusher, *connection.Pool) {
	t.Helper()
	pool := &connection.Pool{ID: 87, Name: "p87", QuotaPerUnit: 500000, API: api}
	p := &Pusher{
		DB:     refreshDB(t),
		Pools:  func() *connection.Pools { return connection.Fixed(pool) },
		Every:  time.Minute,
		Budget: syncinfra.NewStrictBudget(400, time.Hour),
		Egress: syncinfra.NewEgressPool(nil),
	}
	p.ensureMaps()
	return p, pool
}

func channelRows(ids ...int) map[int]*newapi.Channel {
	out := map[int]*newapi.Channel{}
	for _, id := range ids {
		out[id] = &newapi.Channel{ID: id, Status: 1, UsedQuota: int64(id)}
	}
	return out
}

// 失败的 id 之后还有要读的：照常读完，失败的留在未读里，错误带回来。
func TestReadStatesReadsPastAFailingID(t *testing.T) {
	api := &flakyAPI{multiPageAPI: &multiPageAPI{rows: channelRows(1, 3, 4)},
		idErr: map[int]error{2: errors.New("new-api GET /api/channel/2: unexpected data")}}
	p, pool := flakyPusher(t, api)

	rows := map[int]*newapi.Channel{}
	unread, err := p.readStates(context.Background(), pool, []int{1, 2, 3, 4}, rows)
	if len(rows) != 3 || rows[1] == nil || rows[3] == nil || rows[4] == nil {
		t.Fatalf("rows = %v, want 1, 3 and 4 read — the ids after the failing one must not wait on it", rows)
	}
	if len(unread) != 1 || unread[0] != 2 {
		t.Fatalf("unread = %v, want [2]", unread)
	}
	if err == nil {
		t.Fatal("the failed read must be reported")
	}
}

// 站点一直服务不了的渠道：连续 pointGiveUp 次之后放弃点读，不再占积压、
// 不再花调用；之后列表页（或点读）读到它，点读的机会重新开始。
func TestPointReadGivesUpOnAChannelTheSiteCannotServe(t *testing.T) {
	api := &flakyAPI{multiPageAPI: &multiPageAPI{}, idErr: map[int]error{9: errors.New("boom")}}
	p, pool := flakyPusher(t, api)
	ctx := context.Background()

	for round := 1; round < pointGiveUp; round++ {
		if unread, _ := p.readStates(ctx, pool, []int{9}, map[int]*newapi.Channel{}); len(unread) != 1 {
			t.Fatalf("round %d: unread = %v, want the channel retried until it has failed %d times", round, unread, pointGiveUp)
		}
	}
	// 第 pointGiveUp 次：放弃。这一轮确实失败了，错误照报。
	unread, err := p.readStates(ctx, pool, []int{9}, map[int]*newapi.Channel{})
	if len(unread) != 0 || err == nil {
		t.Fatalf("the giving-up round = (%v, %v), want no unread id and the failure reported", unread, err)
	}
	if tries := len(api.idTries); tries != pointGiveUp {
		t.Fatalf("point reads made = %d, want %d", tries, pointGiveUp)
	}

	unread, err = p.readStates(ctx, pool, []int{9}, map[int]*newapi.Channel{})
	if len(unread) != 0 || err != nil || len(api.idTries) != pointGiveUp {
		t.Fatalf("a given-up channel = (%v, %v) after %d reads, want skipped without a call", unread, err, len(api.idTries))
	}

	// 列表页又见到了它：点读重新开始。
	p.applyRows(ctx, pool, map[int]int{9: 9009}, channelRows(9))
	if unread, err := p.readStates(ctx, pool, []int{9}, map[int]*newapi.Channel{}); len(unread) != 1 || err == nil || len(api.idTries) != pointGiveUp+1 {
		t.Fatalf("after a list read = (%v, %v) after %d reads, want the channel point-read again", unread, err, len(api.idTries))
	}
}

// 站点让等（限速、熔断）不是对这个渠道的判决：不计入，也不清零。
func TestPointReadFailuresCountOnlyTheSitesVerdict(t *testing.T) {
	asked := &newapi.BreakerOpenError{Resource: "/api/channel/"}
	api := &flakyAPI{multiPageAPI: &multiPageAPI{}, idErr: map[int]error{9: asked}}
	p, pool := flakyPusher(t, api)
	ctx := context.Background()

	for round := 1; round <= pointGiveUp*2; round++ {
		if unread, _ := p.readStates(ctx, pool, []int{9}, map[int]*newapi.Channel{}); len(unread) != 1 {
			t.Fatalf("round %d: unread = %v — an open breaker must not count against the channel", round, unread)
		}
	}
	// 熔断给读槽留下的降温是另一回事（见 breaker_test）：等它过去、读路
	// 恢复，才轮得到「站点对这个渠道的判决」。
	p.Budget = syncinfra.NewStrictBudget(400, time.Hour)
	// 两次真实失败之后夹一次「让等」，再失败到上限：中间那次不能把计数清掉。
	p.pointReadFailed(87, 9, true)
	p.pointReadFailed(87, 9, true)
	if still := p.pointReadFailed(87, 9, false); !still {
		t.Fatal("a rate-limited round must leave the count where it is")
	}
	api.idErr[9] = errors.New("boom")
	for round := 3; round < pointGiveUp; round++ {
		if unread, _ := p.readStates(ctx, pool, []int{9}, map[int]*newapi.Channel{}); len(unread) != 1 {
			t.Fatalf("round %d: unread = %v, want still retried", round, unread)
		}
	}
	if unread, _ := p.readStates(ctx, pool, []int{9}, map[int]*newapi.Channel{}); len(unread) != 0 {
		t.Fatalf("unread = %v after the 5th real failure, want given up", unread)
	}
}

// 读成功把计数清零：一次偶发失败不会攒到放弃。
func TestPointReadSuccessRestartsTheCount(t *testing.T) {
	api := &flakyAPI{multiPageAPI: &multiPageAPI{rows: channelRows(9)}, idErr: map[int]error{9: errors.New("boom")}}
	p, pool := flakyPusher(t, api)
	ctx := context.Background()
	for round := 1; round < pointGiveUp; round++ {
		p.readStates(ctx, pool, []int{9}, map[int]*newapi.Channel{})
	}
	delete(api.idErr, 9)
	rows := map[int]*newapi.Channel{}
	if unread, err := p.readStates(ctx, pool, []int{9}, rows); len(unread) != 0 || err != nil || rows[9] == nil {
		t.Fatalf("read = (%v, %v, %v), want the channel read once the site serves it", unread, err, rows)
	}
	api.idErr[9] = errors.New("boom again")
	for round := 1; round < pointGiveUp; round++ {
		if unread, _ := p.readStates(ctx, pool, []int{9}, map[int]*newapi.Channel{}); len(unread) != 1 {
			t.Fatalf("round %d after a success: unread = %v, want the count started over", round, unread)
		}
	}
}

// 积压里排在坏渠道后面的照常读到；坏渠道放弃后积压清空，站点回到正常的
// 刷新（探测、定向、全量）——此前积压永远非空，这个站点的刷新永远卡在
// 积压这一步。
func TestBacklogNoLongerHoldsThePoolOnOneChannel(t *testing.T) {
	api := &flakyAPI{multiPageAPI: &multiPageAPI{rows: channelRows(7)}, idErr: map[int]error{9: errors.New("boom")}}
	p, pool := flakyPusher(t, api)
	seedPlacement(t, p.DB, 9107, 87, "created", idPtr(7))
	seedPlacement(t, p.DB, 9109, 87, "created", idPtr(9))
	p.cur(87).backlog = []int{9, 7} // 坏渠道排在前面
	ctx := context.Background()

	if _, err := p.refreshPool(ctx, pool, time.Minute); err != nil {
		t.Fatal(err)
	}
	if len(api.idTries) != 2 || api.idTries[1] != 7 {
		t.Fatalf("point reads = %v, want 9 then 7 — the good channel behind the bad one must be read", api.idTries)
	}
	var ch models.Channel
	if err := p.DB.First(&ch, "id = ?", 9107).Error; err != nil {
		t.Fatal(err)
	}
	if ch.CachedStatus == nil || *ch.CachedStatus != 1 {
		t.Fatalf("channel 9107 cached status = %v, want 1 read through the backlog", ch.CachedStatus)
	}

	rounds := 1
	for len(p.cur(87).backlog) > 0 {
		rounds++
		if rounds > pointGiveUp+1 {
			t.Fatalf("backlog = %v after %d rounds: the channel the site cannot serve must be given up", p.cur(87).backlog, rounds)
		}
		if _, err := p.refreshPool(ctx, pool, time.Minute); err != nil {
			t.Fatalf("round %d: %v", rounds, err)
		}
		if api.probes != 0 {
			t.Fatalf("round %d: probed %d times with a backlog pending, want the backlog drained first", rounds, api.probes)
		}
	}
	if rounds != pointGiveUp {
		t.Fatalf("backlog cleared after %d rounds, want %d", rounds, pointGiveUp)
	}

	// 积压清空：下一次刷新回到正轨（探测跑了）。
	if _, err := p.refreshPool(ctx, pool, time.Minute); err != nil {
		t.Fatal(err)
	}
	if api.probes == 0 {
		t.Fatal("the pool is still held on its backlog: the probe never ran")
	}
}

// 全量对账在同一页上连续 passPageGiveUp 轮失败后放过这一页：后面的页照常
// 读，对账完成，这一页上的渠道转入积压逐个补读。此前对账永远停在这一页。
func TestFullPassReadsOnPastAPageThatKeepsFailing(t *testing.T) {
	pageOf := func(first int) []newapi.ListedChannel {
		out := make([]newapi.ListedChannel, 100)
		for i := range out {
			out[i] = newapi.ListedChannel{Channel: newapi.Channel{ID: first + i, Status: 1, UsedQuota: int64(i + 1)}}
		}
		return out
	}
	api := &flakyAPI{
		multiPageAPI: &multiPageAPI{enabledTotal: 300, rows: channelRows(201, 202),
			enabledPages: map[int][]newapi.ListedChannel{1: pageOf(101), 2: pageOf(201), 3: pageOf(301)}},
		pageErr: map[int]error{2: errors.New("new-api GET /api/channel/: unexpected data")},
	}
	p, pool := flakyPusher(t, api)
	seedPlacement(t, p.DB, 9101, 87, "created", idPtr(101))
	seedPlacement(t, p.DB, 9201, 87, "created", idPtr(201))
	seedPlacement(t, p.DB, 9301, 87, "created", idPtr(301))
	ctx := context.Background()
	pass := &fullPass{started: time.Now(), page: 1, seen: map[int]bool{}}
	p.cur(87).pass = pass

	for round := 1; round < passPageGiveUp; round++ {
		if _, err := p.passRound(ctx, pool); err == nil {
			t.Fatalf("round %d: the failing page must be reported", round)
		}
		if pass.page != 2 || p.cur(87).pass != pass {
			t.Fatalf("round %d: pass = page %d / %v, want still held before the failing page", round, pass.page, p.cur(87).pass != pass)
		}
	}

	left, err := p.passRound(ctx, pool)
	if err != nil {
		t.Fatalf("the round that gives the page up: %v", err)
	}
	if p.cur(87).pass != nil {
		t.Fatal("the pass did not complete: it is still held on the failing page")
	}
	if left != 1 || len(p.cur(87).backlog) != 1 || p.cur(87).backlog[0] != 201 {
		t.Fatalf("backlog = %v (left %d), want the skipped page's channel handed to the one-by-one reads", p.cur(87).backlog, left)
	}
	if _, ok := pass.seen[301]; !ok {
		t.Fatal("the pages after the failing one were not read")
	}
	// 积压把跳过的那页补上。
	if _, err := p.refreshPool(ctx, pool, time.Minute); err != nil {
		t.Fatal(err)
	}
	var ch models.Channel
	if err := p.DB.First(&ch, "id = ?", 9201).Error; err != nil {
		t.Fatal(err)
	}
	if ch.CachedStatus == nil || *ch.CachedStatus != 1 {
		t.Fatalf("channel 9201 cached status = %v, want read from the backlog", ch.CachedStatus)
	}
}

// 让等（限速、熔断）与停机不是对这一页的判决：不计入，换一页重新计数。
func TestPageFailedCountsOnlyRealFailures(t *testing.T) {
	p, pool := flakyPusher(t, &flakyAPI{multiPageAPI: &multiPageAPI{}})
	pass := &fullPass{}
	ctx := context.Background()
	real := errors.New("new-api GET /api/channel/: unexpected data")

	for round := 1; round < passPageGiveUp; round++ {
		if p.pageFailed(ctx, pool, pass, 2, real) {
			t.Fatalf("round %d: the page was given up early", round)
		}
	}
	for i := 0; i < passPageGiveUp*2; i++ {
		if p.pageFailed(ctx, pool, pass, 2, &newapi.BreakerOpenError{}) || p.pageFailed(ctx, pool, pass, 2, &newapi.RateLimitedError{}) {
			t.Fatal("an open breaker or a rate limit must not give the page up")
		}
	}
	if !p.pageFailed(ctx, pool, pass, 2, real) {
		t.Fatal("the page was not given up after its third real failure: the asking-for-time rounds must not reset the count")
	}

	if p.pageFailed(ctx, pool, pass, 3, real) || p.pageFailed(ctx, pool, pass, 3, real) {
		t.Fatal("the count leaked from page 2 to page 3")
	}
	if !p.pageFailed(ctx, pool, pass, 3, real) {
		t.Fatal("page 3 was not given up after its own three failures")
	}

	stopping, cancel := context.WithCancel(context.Background())
	cancel()
	if p.pageFailed(stopping, pool, pass, 4, real) {
		t.Fatal("a cancelled round must not give a page up")
	}
}
