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

// 补推上限：站点明确拒绝（login-mode 站点的供应商账号被远端禁启停）或连续
// 失败到 pushMaxAttempts 次，run 必须停掉定时重试（GiveUpDirty），而不是按
// 退避节奏无限空转；脏标记与 last_error 保留，等下一次 MarkDirty 唤醒。

type giveupAPI struct {
	newapi.PoolAPI
	err error
}

func (f *giveupAPI) SetStatus(ctx context.Context, id, status int) (bool, error) {
	return false, f.err
}

// seedDirtyJob 造一条已建渠道的 status_dirty 补推：want_status=2，投放落在
// poolID 上，attempts 可指定，next_attempt_at 即租约。
func seedDirtyJob(t *testing.T, db *gorm.DB, channelID int, poolID int64, attempts int) channels.Job {
	t.Helper()
	seedPlacement(t, db, channelID, poolID, "created", idPtr(44))
	if err := db.Model(&models.Channel{}).Where("id = ?", channelID).Update("want_status", 2).Error; err != nil {
		t.Fatalf("seed want_status: %v", err)
	}
	lease := time.Now().Unix()
	if err := db.Model(&models.ChannelPlacement{}).
		Where("channel_id = ? AND pool_id = ?", channelID, poolID).
		Updates(map[string]any{"status_dirty": true, "attempts": attempts, "next_attempt_at": lease}).Error; err != nil {
		t.Fatalf("seed dirty: %v", err)
	}
	return channels.Job{ChannelID: channelID, PoolID: poolID, State: "created", NewAPIID: 44,
		StatusDirty: true, WantStatus: 2, Attempts: attempts, Lease: lease, Name: "ch"}
}

func giveUpPusher(t *testing.T, db *gorm.DB, api newapi.PoolAPI, poolID int64) *Pusher {
	t.Helper()
	pool := &connection.Pool{ID: poolID, Name: "p", QuotaPerUnit: 500000, API: api}
	return &Pusher{
		DB:     db, // 与种子同一个库：refreshDB 每次调用都开一份新内存库
		Pools:  func() *connection.Pools { return connection.Fixed(pool) },
		Budget: syncinfra.NewStrictBudget(50, time.Hour),
		Egress: syncinfra.NewEgressPool(nil),
	}
}

func parkedPlacement(t *testing.T, db *gorm.DB, channelID int, poolID int64) models.ChannelPlacement {
	t.Helper()
	var pl models.ChannelPlacement
	if err := db.First(&pl, "channel_id = ? AND pool_id = ?", channelID, poolID).Error; err != nil {
		t.Fatalf("load placement: %v", err)
	}
	return pl
}

func TestRunGivesUpDirtyOnRejected(t *testing.T) {
	// 站点明确拒绝：一次就停，不再按退避节奏把注定失败的调用打满十次。
	db := refreshDB(t)
	api := &giveupAPI{err: &newapi.Rejected{Method: "POST", Path: "/api/channel/44/status",
		Message: "Suppliers cannot delete or manually disable channels."}}
	p := giveUpPusher(t, db, api, 91)
	j := seedDirtyJob(t, db, 800, 91, 0)

	p.run(context.Background(), j)

	pl := parkedPlacement(t, db, 800, 91)
	if pl.Attempts != 1 {
		t.Fatalf("attempts = %d, want 1", pl.Attempts)
	}
	if !pl.StatusDirty {
		t.Fatalf("status_dirty 被清掉：放弃不能冲掉「站点未达 want_status」的事实")
	}
	if pl.NextAttemptAt < time.Now().Add(dirtyGiveUpPark-time.Minute).Unix() {
		t.Fatalf("next_attempt_at = %d: 站点明确拒绝后必须停泊（不再定时重试）", pl.NextAttemptAt)
	}
}

func TestRunGivesUpDirtyAtCap(t *testing.T) {
	// 非拒绝的普通失败：第 pushMaxAttempts 次失败即停，而不是永远退避重排。
	db := refreshDB(t)
	api := &giveupAPI{err: errors.New("new-api POST /api/channel/44/status: connection refused")}
	p := giveUpPusher(t, db, api, 92)
	j := seedDirtyJob(t, db, 801, 92, pushMaxAttempts-1)

	p.run(context.Background(), j)

	pl := parkedPlacement(t, db, 801, 92)
	if pl.Attempts != pushMaxAttempts {
		t.Fatalf("attempts = %d, want %d（本轮必须计入）", pl.Attempts, pushMaxAttempts)
	}
	if pl.NextAttemptAt < time.Now().Add(dirtyGiveUpPark-time.Minute).Unix() {
		t.Fatalf("next_attempt_at = %d: 补推到次必须停泊", pl.NextAttemptAt)
	}
}

func TestRunDirtyBelowCapStillBacksoff(t *testing.T) {
	// 上限之内：普通失败照常退避重排，不提前放弃。
	db := refreshDB(t)
	api := &giveupAPI{err: errors.New("new-api POST /api/channel/44/status: connection refused")}
	p := giveUpPusher(t, db, api, 93)
	j := seedDirtyJob(t, db, 802, 93, 2)

	p.run(context.Background(), j)

	pl := parkedPlacement(t, db, 802, 93)
	if pl.Attempts != 3 {
		t.Fatalf("attempts = %d, want 3", pl.Attempts)
	}
	if !pl.StatusDirty {
		t.Fatalf("status_dirty 必须保留")
	}
	if pl.NextAttemptAt >= time.Now().Add(dirtyGiveUpPark-time.Minute).Unix() {
		t.Fatalf("next_attempt_at = %d: 上限之内不得停泊", pl.NextAttemptAt)
	}
}
