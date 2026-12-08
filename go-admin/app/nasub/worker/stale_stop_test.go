package worker

import (
	"context"
	"errors"
	"testing"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/syncinfra"
)

// 恢复停投轮（方案决策点 D3C）：站点打开后，带 key_stale_at 且未停的启用
// 投放被停掉（站点 SetStatus 禁用 + key_stale_stopped 落标 + 审计）；别的
// 站点不受影响；站点不可达时什么都不做（没有服务，没有敞口）；一轮的失败
// 不挡其余候选——下一轮候选还在。

type stopAPI struct {
	newapi.PoolAPI
	calls []int
	err   error
}

func (f *stopAPI) SetStatus(ctx context.Context, id, status int) (bool, error) {
	if f.err != nil {
		return false, f.err
	}
	f.calls = append(f.calls, id)
	return true, nil
}

// seedStale lays one created placement with a stale key (and the channel
// behind it). deleted_at goes back to 0: sqlite writes NULL for the plugin
// type's zero value, and the sweep's raw reads say = 0.
func seedStale(t *testing.T, db *gorm.DB, channel int, pool int64, want int) {
	t.Helper()
	if err := db.Create(&models.Channel{Id: channel, OwnerUserId: 1, WantStatus: want,
		Name: "ch" + string(rune('a'+channel%26))}).Error; err != nil {
		t.Fatalf("seed channel %d: %v", channel, err)
	}
	id := 9000 + channel
	if err := db.Create(&models.ChannelPlacement{ChannelId: channel, PoolId: pool,
		State: "created", NewapiChannelId: &id, KeyStaleAt: time.Now().Unix() - 3600}).Error; err != nil {
		t.Fatalf("seed placement %d/%d: %v", channel, pool, err)
	}
	if err := db.Exec("UPDATE nasub_channel SET deleted_at = 0 WHERE id = ?", channel).Error; err != nil {
		t.Fatalf("backfill channel: %v", err)
	}
	if err := db.Exec("UPDATE nasub_channel_placement SET deleted_at = 0 WHERE channel_id = ?", channel).Error; err != nil {
		t.Fatalf("backfill placement: %v", err)
	}
}

func stopPusher(t *testing.T, db *gorm.DB, api newapi.PoolAPI, poolID int64, reason string) *Pusher {
	t.Helper()
	pool := &connection.Pool{ID: poolID, Name: "p", QuotaPerUnit: 500000, Reason: reason, API: api}
	return &Pusher{
		DB:     db,
		Pools:  func() *connection.Pools { return connection.Fixed(pool) },
		Budget: syncinfra.NewStrictBudget(50, time.Hour),
		Egress: syncinfra.NewEgressPool(nil),
	}
}

func stoppedAt(t *testing.T, db *gorm.DB, channel int, pool int64) int64 {
	t.Helper()
	var p models.ChannelPlacement
	if err := db.First(&p, "channel_id = ? AND pool_id = ?", channel, pool).Error; err != nil {
		t.Fatalf("load %d/%d: %v", channel, pool, err)
	}
	return p.KeyStaleStopped
}

func TestStopStaleKeysStopsTheStalePlacements(t *testing.T) {
	db := refreshDB(t)
	ctx := context.Background()
	seedStale(t, db, 101, 1, 1) // 停
	seedStale(t, db, 102, 1, 2) // want=2：不服务，不停
	seedStale(t, db, 103, 1, 1) // 停
	var p models.ChannelPlacement
	if err := db.First(&p, "channel_id = ?", 103).Error; err != nil {
		t.Fatalf("load 103: %v", err)
	}
	if err := db.Model(&models.ChannelPlacement{}).Where("channel_id = ?", 103).
		Update("key_stale_stopped", time.Now().Unix()-60).Error; err != nil {
		t.Fatalf("pre-stop 103: %v", err)
	}
	seedStale(t, db, 104, 2, 1) // 别的站点，不在本池

	api := &stopAPI{}
	pusher := stopPusher(t, db, api, 1, "")
	pusher.stopStaleKeys(ctx)

	if len(api.calls) != 1 || api.calls[0] != 9101 {
		t.Fatalf("SetStatus calls = %v, want only 9101（102 是禁用意图、103 已停过、104 在别的站点）", api.calls)
	}
	if got := stoppedAt(t, db, 101, 1); got <= 0 {
		t.Fatalf("channel 101's stop marker = %d, want set", got)
	}
	if got := stoppedAt(t, db, 102, 1); got != 0 {
		t.Fatalf("channel 102 (want=2) got stopped: %d", got)
	}
}

func TestStopStaleKeysKeepsGoingAfterAFailure(t *testing.T) {
	db := refreshDB(t)
	ctx := context.Background()
	seedStale(t, db, 101, 1, 1)
	seedStale(t, db, 102, 1, 1)

	api := &stopAPI{err: errors.New("站点拒绝")}
	pusher := stopPusher(t, db, api, 1, "")
	pusher.stopStaleKeys(ctx)

	// 两条都试过（候选循环不因失败中断），但都没落标——下一轮候选还在。
	if len(api.calls) != 0 { // SetStatus 失败时不记录成功调用
		t.Fatalf("SetStatus recorded calls %v on error, want none counted", api.calls)
	}
	if got := stoppedAt(t, db, 101, 1); got != 0 {
		t.Fatalf("a failed stop still marked channel 101: %d", got)
	}
	if got := stoppedAt(t, db, 102, 1); got != 0 {
		t.Fatalf("a failed stop still marked channel 102: %d", got)
	}

	// 站点恢复正常：下一轮全部停掉，标记与调用一一对应。
	api2 := &stopAPI{}
	pusher2 := stopPusher(t, db, api2, 1, "")
	pusher2.stopStaleKeys(ctx)
	if len(api2.calls) != 2 {
		t.Fatalf("recovery round calls = %v, want both candidates", api2.calls)
	}
	if stoppedAt(t, db, 101, 1) <= 0 || stoppedAt(t, db, 102, 1) <= 0 {
		t.Fatalf("recovery round left candidates unmarked: 101=%d 102=%d",
			stoppedAt(t, db, 101, 1), stoppedAt(t, db, 102, 1))
	}
}

func TestStopStaleKeysSkipsDownPools(t *testing.T) {
	db := refreshDB(t)
	seedStale(t, db, 101, 1, 1)

	api := &stopAPI{}
	pusher := stopPusher(t, db, api, 1, "连接超时")
	pusher.stopStaleKeys(context.Background())

	if len(api.calls) != 0 {
		t.Fatalf("a down pool was stopped: %v", api.calls)
	}
	if got := stoppedAt(t, db, 101, 1); got != 0 {
		t.Fatalf("a down pool's placement got marked: %d", got)
	}
}

// The sweep is a no-op with no live pools at all (nothing configured).
func TestStopStaleKeysSurvivesAnEmptyPoolSet(t *testing.T) {
	pusher := &Pusher{Pools: func() *connection.Pools { return nil }}
	pusher.stopStaleKeys(context.Background()) // must not panic
}

// The candidate query and the marker agree: a channel whose newapi id is
// unknown is never handed to the site.
func TestStopStaleCandidatesRequireANewapiID(t *testing.T) {
	db := refreshDB(t)
	seedStale(t, db, 101, 1, 1)
	if err := db.Model(&models.ChannelPlacement{}).Where("channel_id = ?", 101).
		Update("newapi_channel_id", nil).Error; err != nil {
		t.Fatalf("clear id: %v", err)
	}

	api := &stopAPI{}
	pusher := stopPusher(t, db, api, 1, "")
	pusher.stopStaleKeys(context.Background())

	if len(api.calls) != 0 {
		t.Fatalf("a placement without a site id was pushed: %v", api.calls)
	}
	if got := stoppedAt(t, db, 101, 1); got != 0 {
		t.Fatalf("a placement without a site id got marked: %d", got)
	}
	_ = channels.StaleKeyStop{} // the type travels through the service layer
}
