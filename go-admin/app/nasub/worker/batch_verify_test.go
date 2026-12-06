package worker

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/syncinfra"
)

// 批量状态的结果核对。站点逐条尽力更新，只回答「改了几条」：内存缓存还没
// 学到的新渠道回成功却什么都不做，与「本来就是目标状态」在应答里没有区别。
// 这里钉住：站点报的变更数够，整批照常收口；不够，需要变更的那些走单条路
// 径核实，不把目标状态盲写进缓存、不撤旗。

// verifyAPI 是批量状态的替身：批量接口只回答改了几条；单条接口按 id 回答
// changed——skip 里的 id 是站点缓存还没学到、因此什么都没做的渠道。
type verifyAPI struct {
	*multiPageAPI
	batchChanged int
	skip         map[int]bool
	singleCalls  []int
}

func (f *verifyAPI) BatchSetStatus(ctx context.Context, ids []int, status int) (int, error) {
	return f.batchChanged, nil
}

func (f *verifyAPI) SetStatus(ctx context.Context, id, status int) (bool, error) {
	f.singleCalls = append(f.singleCalls, id)
	return !f.skip[id], nil
}

func batchPusher(t *testing.T, api *verifyAPI) (*Pusher, *connection.Pool) {
	t.Helper()
	pool := &connection.Pool{ID: 86, Name: "p86", QuotaPerUnit: 500000, API: api}
	set := connection.Fixed(pool)
	p := &Pusher{DB: refreshDB(t), Pools: func() *connection.Pools { return set },
		Budget: syncinfra.NewStrictBudget(200, time.Hour), Egress: syncinfra.NewEgressPool(nil)}
	p.ensureMaps()
	return p, pool
}

// seedStatusJob 造一条立即可入批的纯状态作业：want_status=2（停用），投放
// 已建、status_dirty，缓存行带着 cachedStatus。
func seedStatusJob(t *testing.T, p *Pusher, channelID, newapiID, cachedStatus int) {
	t.Helper()
	seedPlacement(t, p.DB, channelID, 86, "created", idPtr(newapiID))
	if err := p.DB.Model(&models.Channel{}).Where("id = ?", channelID).Updates(map[string]any{"want_status": 2, "cached_status": cachedStatus}).Error; err != nil {
		t.Fatalf("seed want_status %d: %v", channelID, err)
	}
	cached, _ := json.Marshal(map[string]any{"id": newapiID, "name": "ch", "status": cachedStatus})
	if err := p.DB.Model(&models.ChannelPlacement{}).Where("channel_id = ?", channelID).
		Updates(map[string]any{"status_dirty": true, "next_attempt_at": time.Now().Unix(),
			"state_json": cached, "state_at": time.Now().Unix()}).Error; err != nil {
		t.Fatalf("seed placement %d: %v", channelID, err)
	}
}

type placed struct {
	dirty bool
	due   int64
	snap  int // nasub_channel.cached_status
}

func statusOf(t *testing.T, p *Pusher, channelID int) placed {
	t.Helper()
	var pl models.ChannelPlacement
	if err := p.DB.First(&pl, "channel_id = ?", channelID).Error; err != nil {
		t.Fatalf("load placement %d: %v", channelID, err)
	}
	var ch models.Channel
	if err := p.DB.First(&ch, "id = ?", channelID).Error; err != nil {
		t.Fatalf("load channel %d: %v", channelID, err)
	}
	out := placed{dirty: pl.StatusDirty, due: pl.NextAttemptAt}
	if ch.CachedStatus != nil {
		out.snap = *ch.CachedStatus
	}
	return out
}

// 站点只改了一条，而需要改的有两条（501、502 的缓存都还是启用）：两条都走
// 单条路径核实——501 核实到已变更，收口；502 站点确实没动，保持脏、退避重试，
// 缓存与快照都不得被写成「已停用」。本来就在目标状态的 503 照常收口。
func TestBatchStatusVerifiesJobsTheSiteDidNotChange(t *testing.T) {
	api := &verifyAPI{multiPageAPI: &multiPageAPI{}, batchChanged: 1, skip: map[int]bool{502: true}}
	p, _ := batchPusher(t, api)
	seedStatusJob(t, p, 40501, 501, 1) // needs the change; the site applies it on the single call
	seedStatusJob(t, p, 40502, 502, 1) // needs the change; the site's cache has not learned it
	seedStatusJob(t, p, 40503, 503, 2) // already at the target (re-asserted)

	if !p.drainStatusBatch(context.Background()) {
		t.Fatal("the batch was not taken")
	}
	if got := statusOf(t, p, 40501); got.dirty || got.snap != 2 {
		t.Fatalf("501 = %+v, want verified and closed with the snapshot at 2", got)
	}
	got := statusOf(t, p, 40502)
	if !got.dirty || got.due <= time.Now().Unix() {
		t.Fatalf("502 = %+v, want still dirty and put off for a retry", got)
	}
	if got.snap != 1 {
		t.Fatalf("502 snapshot = %d, want the site's real status 1 kept — the target must not be written in blind", got.snap)
	}
	if got := statusOf(t, p, 40503); got.dirty {
		t.Fatalf("503 = %+v, want closed: it already carried the target", got)
	}
	if len(api.singleCalls) != 2 || api.singleCalls[0] != 501 || api.singleCalls[1] != 502 {
		t.Fatalf("single calls = %v, want exactly the two jobs that needed the change", api.singleCalls)
	}
}

// 站点报的变更数够：整批收口，不花任何单条调用。
func TestBatchStatusFullChangeNeedsNoSingleCalls(t *testing.T) {
	api := &verifyAPI{multiPageAPI: &multiPageAPI{}, batchChanged: 2}
	p, _ := batchPusher(t, api)
	seedStatusJob(t, p, 40511, 511, 1)
	seedStatusJob(t, p, 40512, 512, 1)
	seedStatusJob(t, p, 40513, 513, 2)

	if !p.drainStatusBatch(context.Background()) {
		t.Fatal("the batch was not taken")
	}
	for _, id := range []int{40511, 40512, 40513} {
		if got := statusOf(t, p, id); got.dirty || got.snap != 2 {
			t.Fatalf("channel %d = %+v, want closed with the snapshot at 2", id, got)
		}
	}
	if len(api.singleCalls) != 0 {
		t.Fatalf("single calls = %v, want none", api.singleCalls)
	}
}

// 站点的构建不报变更数（-1）：无从核对，按送达收口（与从前一致）。
func TestBatchStatusSilentSiteIsTakenAsDelivered(t *testing.T) {
	api := &verifyAPI{multiPageAPI: &multiPageAPI{}, batchChanged: -1}
	p, _ := batchPusher(t, api)
	seedStatusJob(t, p, 40521, 521, 1)
	seedStatusJob(t, p, 40522, 522, 1)

	if !p.drainStatusBatch(context.Background()) {
		t.Fatal("the batch was not taken")
	}
	for _, id := range []int{40521, 40522} {
		if got := statusOf(t, p, id); got.dirty {
			t.Fatalf("channel %d = %+v, want closed", id, got)
		}
	}
}
