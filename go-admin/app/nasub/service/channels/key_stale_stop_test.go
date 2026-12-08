package channels

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
)

// 方案决策点 D3C：站点恢复后，带 key_stale_at（换钥未送达）的投放不许带着
// 旧密钥恢复服务——恢复轮停投（StaleKeyStops → MarkKeyStaleStopped），认领
// 查询不再碰它；重新提交密钥送达（MarkKeyRotation fresh）即清停标记并按
// want_status 重新收敛。

var stopDBRun atomic.Int64

func stopDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), stopDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	// nasub_pool：认领查询 JOIN 它判 pending/pushing 的 accept_new。
	if err := db.AutoMigrate(&models.Channel{}, &models.ChannelPlacement{}, &models.Pool{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// seedStop lays one created placement with a stale key; the flags decide
// whether the recovery round may stop it. deleted_at goes back to 0 (sqlite
// writes NULL for the plugin type's zero value; the raw reads say = 0).
func seedStop(t *testing.T, db *gorm.DB, channel int, pool int64, want int, opts map[string]any) {
	t.Helper()
	// 同一渠道的第二处投放（同 id 渠道只建一次）：投放照常落。
	var n int64
	if err := db.Model(&models.Channel{}).Where("id = ?", channel).Count(&n).Error; err != nil {
		t.Fatalf("count channel %d: %v", channel, err)
	}
	if n == 0 {
		c := models.Channel{Id: channel, OwnerUserId: 1, WantStatus: want, Name: fmt.Sprintf("c%d", channel)}
		if err := db.Create(&c).Error; err != nil {
			t.Fatalf("seed channel %d: %v", channel, err)
		}
	}
	p := models.ChannelPlacement{ChannelId: channel, PoolId: pool, State: models.PlacementCreated, KeyStaleAt: time.Now().Unix() - 3600}
	if v, ok := opts["newapi"]; ok && v == false {
		p.NewapiChannelId = nil
	} else {
		id := 9000 + channel
		p.NewapiChannelId = &id
	}
	if v, ok := opts["stopped"]; ok {
		p.KeyStaleStopped = v.(int64)
	}
	if v, ok := opts["dirty"]; ok && v == true {
		p.StatusDirty = true
		p.NextAttemptAt = time.Now().Unix()
	}
	if err := db.Create(&p).Error; err != nil {
		t.Fatalf("seed placement %d/%d: %v", channel, pool, err)
	}
	if err := db.Exec("UPDATE nasub_channel SET deleted_at = 0 WHERE id = ?", channel).Error; err != nil {
		t.Fatalf("backfill channel: %v", err)
	}
	if err := db.Exec("UPDATE nasub_channel_placement SET deleted_at = 0 WHERE channel_id = ?", channel).Error; err != nil {
		t.Fatalf("backfill placement: %v", err)
	}
}

// Only the placements the stop is for: created, live, stale, not stopped
// yet, newapi id set, want enabled. Everything else stays out — a want=2
// channel is not serving and its own dirty push will disable it.
func TestStaleKeyStopsAnswersTheRecoveryCandidates(t *testing.T) {
	db := stopDB(t)
	ctx := context.Background()
	seedStop(t, db, 101, 1, 1, nil)                                               // 停：活着、未停、启用
	seedStop(t, db, 102, 1, 1, map[string]any{"stopped": time.Now().Unix() - 60}) // 已停过
	seedStop(t, db, 103, 1, 2, nil)                                               // want=2：不服务
	seedStop(t, db, 104, 1, 1, map[string]any{"newapi": false})                   // 无站点渠道 id：无处可停
	seedStop(t, db, 105, 2, 1, nil)                                               // 别的站点：不在本池候选

	got, err := StaleKeyStops(ctx, db, 1)
	if err != nil {
		t.Fatalf("candidates: %v", err)
	}
	if len(got) != 1 || got[0].ChannelID != 101 || got[0].PoolID != 1 || got[0].NewAPIID != 9101 {
		t.Fatalf("candidates = %+v, want channel 101 only", got)
	}
	if got[0].Since <= 0 || got[0].Name != "c101" {
		t.Fatalf("candidate = %+v, want the since stamp and the name", got[0])
	}
}

// The stop marker is idempotent: the first stop time stays — a re-stop never
// refreshes it, the page's 「停于」 stays the moment the site came back.
func TestMarkKeyStaleStoppedKeepsTheFirstTime(t *testing.T) {
	db := stopDB(t)
	ctx := context.Background()
	seedStop(t, db, 101, 1, 1, nil)

	first := time.Now().Unix()
	if err := MarkKeyStaleStopped(ctx, db, 101, 1, first); err != nil {
		t.Fatalf("mark: %v", err)
	}
	var p models.ChannelPlacement
	if err := db.First(&p, "channel_id = ? AND pool_id = ?", 101, int64(1)).Error; err != nil {
		t.Fatalf("load: %v", err)
	}
	if p.KeyStaleStopped != first {
		t.Fatalf("key_stale_stopped = %d, want %d", p.KeyStaleStopped, first)
	}
	if err := MarkKeyStaleStopped(ctx, db, 101, 1, first+999); err != nil {
		t.Fatalf("remark: %v", err)
	}
	if err := db.First(&p, "channel_id = ? AND pool_id = ?", 101, int64(1)).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if p.KeyStaleStopped != first {
		t.Fatalf("a re-stop refreshed the time: %d, want %d", p.KeyStaleStopped, first)
	}
}

// A key resubmission reaching a stopped pool clears the stop and wakes the
// placement back into reconciliation; a pool that was merely stale (never
// stopped) clears its stale mark without a status push; a pool that always
// had the fresh key is untouched.
func TestMarkKeyRotationResumesTheStoppedPools(t *testing.T) {
	db := stopDB(t)
	ctx := context.Background()
	seedStop(t, db, 101, 1, 1, map[string]any{"stopped": time.Now().Unix() - 30}) // 停过：恢复收敛
	stoppedAt := time.Now().Unix() - 60
	seedStop(t, db, 101, 2, 1, map[string]any{"stopped": stoppedAt}) // 同渠道另一站，也停过
	seedStop(t, db, 101, 3, 1, nil)                                  // 同渠道另一站：只是 stale，从未被停
	if err := db.Exec("UPDATE nasub_channel_placement SET next_attempt_at = 555 WHERE channel_id = 101 AND pool_id = 1").Error; err != nil {
		t.Fatalf("pin next_attempt: %v", err)
	}

	if err := MarkKeyRotation(ctx, db, 101, []int64{1, 2, 3}, nil, time.Now().Unix()); err != nil {
		t.Fatalf("rotation: %v", err)
	}
	check := func(pool int64) models.ChannelPlacement {
		t.Helper()
		var p models.ChannelPlacement
		if err := db.First(&p, "channel_id = ? AND pool_id = ?", 101, pool).Error; err != nil {
			t.Fatalf("load pool %d: %v", pool, err)
		}
		return p
	}
	p1 := check(1)
	if p1.KeyStaleAt != 0 || p1.KeyStaleStopped != 0 || !p1.StatusDirty || p1.NextAttemptAt == 555 {
		t.Fatalf("stopped pool 1 after resubmission = stale %d stop %d dirty %v wake %d, want cleared, dirty and woken",
			p1.KeyStaleAt, p1.KeyStaleStopped, p1.StatusDirty, p1.NextAttemptAt)
	}
	p2 := check(2)
	if p2.KeyStaleAt != 0 || p2.KeyStaleStopped != 0 || !p2.StatusDirty {
		t.Fatalf("stopped pool 2 after resubmission = stale %d stop %d dirty %v, want cleared, dirty and woken",
			p2.KeyStaleAt, p2.KeyStaleStopped, p2.StatusDirty)
	}
	var staleCh models.ChannelPlacement
	if err := db.First(&staleCh, "channel_id = ? AND pool_id = ?", 101, int64(3)).Error; err != nil {
		t.Fatalf("load 101/3: %v", err)
	}
	if staleCh.KeyStaleAt != 0 || staleCh.KeyStaleStopped != 0 || staleCh.StatusDirty {
		t.Fatalf("the stale-only pool after resubmission = stale %d stop %d dirty %v, want the stale mark cleared but no status push (it was never stopped)",
			staleCh.KeyStaleAt, staleCh.KeyStaleStopped, staleCh.StatusDirty)
	}
}

// A stopped placement is nobody's job: neither the single claim nor the
// status batch may pick it up — pushing it would resume the old key.
// 单条认领跳过已停投放：补推它就是让旧钥恢复服务。
func TestClaimJobSkipsStoppedPlacements(t *testing.T) {
	db := stopDB(t)
	ctx := context.Background()
	// 认领查询 JOIN nasub_pool（pending/pushing 分支判 accept_new）：站点行要真的在。
	if err := db.Create(&models.Pool{Id: 1, Name: "一号站"}).Error; err != nil {
		t.Fatalf("seed pool: %v", err)
	}
	seedStop(t, db, 101, 1, 1, map[string]any{"stopped": time.Now().Unix() - 60, "dirty": true})
	seedStop(t, db, 102, 1, 1, map[string]any{"dirty": true}) // 未停：照常认领

	j, err := ClaimJob(ctx, db, nil)
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if j.ChannelID != 102 {
		t.Fatalf("claimed %+v, want channel 102 (101 is stopped)", j)
	}
	if again, aerr := ClaimJob(ctx, db, nil); !errors.Is(aerr, ErrNotFound) || again.ChannelID != 0 {
		t.Fatalf("second claim = %+v, %v, want ErrNotFound (101 is stopped)", again, aerr)
	}
}

// 状态批同样跳过：已停投放不进桶、不占名额。
func TestClaimStatusBatchSkipsStoppedPlacements(t *testing.T) {
	db := stopDB(t)
	ctx := context.Background()
	if err := db.Create(&models.Pool{Id: 1, Name: "一号站"}).Error; err != nil {
		t.Fatalf("seed pool: %v", err)
	}
	seedStop(t, db, 101, 1, 1, map[string]any{"stopped": time.Now().Unix() - 60, "dirty": true})
	seedStop(t, db, 102, 1, 1, map[string]any{"dirty": true})
	seedStop(t, db, 103, 1, 1, map[string]any{"dirty": true}) // 凑成 ≥2 的桶

	jobs, err := ClaimStatusBatch(ctx, db, nil, 10)
	if err != nil {
		t.Fatalf("batch: %v", err)
	}
	if len(jobs) != 2 {
		t.Fatalf("batch jobs = %+v, want the two unstopped channels only", jobs)
	}
	for _, j := range jobs {
		if j.ChannelID == 101 {
			t.Fatalf("the batch picked up the stopped placement 101")
		}
	}
}
