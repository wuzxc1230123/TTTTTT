package channels

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
)

// 认领路径（ClaimJob / ClaimStatusBatch）的行为测试。这两条候选读带着
// FOR UPDATE SKIP LOCKED，此前在 sqlite 上跑不了，整个认领路径没有测试；现在
// 行锁按方言开关，sqlite 上的认领读不加锁（并发语义仍由 MySQL 守），逻辑得以
// 在这里被钉住。本地渠道 id 从 10000 起，夹具照此取值。

var claimDBRun atomic.Int64

func claimDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), claimDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Channel{}, &models.ChannelPlacement{}, &models.Pool{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Create(&models.Pool{Name: "p9", BaseUrl: "http://p9.invalid", AcceptNew: true}).Error; err != nil {
		t.Fatalf("seed pool: %v", err)
	}
	if err := db.Exec("UPDATE nasub_pool SET id = 9 WHERE name = 'p9'").Error; err != nil {
		t.Fatalf("seed pool id: %v", err)
	}
	return db
}

// seedClaimable 造一条立即可认领的投放：渠道带着禁用意图（want_status=2），
// created 的置 status_dirty，在途的（pushing）等 worker 接手创建。
func seedClaimable(t *testing.T, db *gorm.DB, channelID, newapiID int, state string) {
	t.Helper()
	ch := models.Channel{OwnerUserId: 7, AdminId: 7, Label: "l", Name: fmt.Sprintf("ch%d", channelID), WantStatus: 2}
	ch.Id = channelID
	if err := db.Create(&ch).Error; err != nil {
		t.Fatalf("seed channel %d: %v", channelID, err)
	}
	pl := models.ChannelPlacement{ChannelId: channelID, PoolId: 9, State: state, NewapiChannelId: &newapiID,
		StatusDirty: state == "created", NextAttemptAt: time.Now().Unix(), Remark: fmt.Sprintf("portal:u7:c%d", channelID)}
	if err := db.Create(&pl).Error; err != nil {
		t.Fatalf("seed placement %d: %v", channelID, err)
	}
}

func placementsOf(t *testing.T, db *gorm.DB, channelIDs []int) []models.ChannelPlacement {
	t.Helper()
	var rows []models.ChannelPlacement
	if err := db.Where("channel_id IN ?", channelIDs).Order("channel_id").Find(&rows).Error; err != nil {
		t.Fatalf("load placements: %v", err)
	}
	return rows
}

// 软删的渠道不是孤儿：SoftDelete 是意图先行，请求内没能送达禁用的投放留着
// status_dirty，由 worker 补到位；推送进行中被删的渠道同样要有人把创建落库。
// 认领时若按软删除作用域读渠道行，读不到就把投放删掉——站点上的渠道从此
// 永远启用，本地再无记录。
func TestClaimJobKeepsSoftDeletedChannelsPendingWork(t *testing.T) {
	db := claimDB(t)
	ctx := context.Background()
	seedClaimable(t, db, 4101, 501, "created") // 禁用没送达：脏投放等着补
	seedClaimable(t, db, 4102, 502, "pushing")  // 推送中被删：创建还没落库
	for _, id := range []int{4101, 4102} {
		if err := SoftDeleteChannel(ctx, db, id, 7); err != nil {
			t.Fatalf("soft-delete channel %d: %v", id, err)
		}
	}

	// created 的脏投放排在前面被认领，带着渠道行的名字与意图。
	j, err := ClaimJob(ctx, db, nil)
	if err != nil {
		t.Fatalf("claim: %v — a soft-deleted channel's pending disable must still be claimed", err)
	}
	if j.ChannelID != 4101 || j.State != "created" || !j.StatusDirty || j.WantStatus != 2 || j.NewAPIID != 501 {
		t.Fatalf("first job = %+v, want channel 4101 created status_dirty want=2 newapi 501", j)
	}
	if err := ClearDirty(ctx, db, j); err != nil {
		t.Fatalf("the worker's delivery must clear the flag under the lease it claimed: %v", err)
	}

	// 在途的那条随后被认领。
	j2, err := ClaimJob(ctx, db, nil)
	if err != nil {
		t.Fatalf("second claim: %v — a push interrupted by the delete must still be recorded", err)
	}
	if j2.ChannelID != 4102 || j2.State != "pushing" || j2.Remark == "" {
		t.Fatalf("second job = %+v, want channel 4102 pushing with its remark", j2)
	}

	rows := placementsOf(t, db, []int{4101, 4102})
	if len(rows) != 2 {
		t.Fatalf("placements left = %d, want 2 — neither may be dropped as an orphan", len(rows))
	}
	for _, r := range rows {
		if r.ChannelId == 4101 && r.StatusDirty {
			t.Fatal("the delivered disable's flag must be cleared")
		}
	}
}

// 物理清除的渠道（行已不在）才是孤儿：它的投放认领不到任何东西，当场清掉，
// 同一轮接着认领下一条。
func TestClaimJobDropsPurgedChannelsPlacements(t *testing.T) {
	db := claimDB(t)
	ctx := context.Background()
	seedClaimable(t, db, 4103, 503, "created")
	seedClaimable(t, db, 4104, 504, "created")
	if err := db.Unscoped().Where("id = ?", 4103).Delete(&models.Channel{}).Error; err != nil {
		t.Fatalf("purge channel 4103: %v", err)
	}

	j, err := ClaimJob(ctx, db, nil)
	if err != nil {
		t.Fatalf("claim: %v — the loop must skip the orphan and take the next candidate", err)
	}
	if j.ChannelID != 4104 {
		t.Fatalf("claimed channel %d, want 4104 (4103 is an orphan)", j.ChannelID)
	}
	if rows := placementsOf(t, db, []int{4103}); len(rows) != 0 {
		t.Fatalf("a purged channel left %d placements, want them dropped", len(rows))
	}
	if rows := placementsOf(t, db, []int{4104}); len(rows) != 1 {
		t.Fatalf("the live candidate's placement = %d rows, want 1 kept", len(rows))
	}
}

// 批量认领走的是另一条路（按池与目标状态分桶），软删渠道的脏投放照常入批。
func TestClaimStatusBatchKeepsSoftDeletedChannels(t *testing.T) {
	db := claimDB(t)
	ctx := context.Background()
	seedClaimable(t, db, 4105, 505, "created")
	seedClaimable(t, db, 4106, 506, "created")
	for _, id := range []int{4105, 4106} {
		if err := SoftDeleteChannel(ctx, db, id, 7); err != nil {
			t.Fatalf("soft-delete channel %d: %v", id, err)
		}
	}

	jobs, err := ClaimStatusBatch(ctx, db, nil, 50)
	if err != nil {
		t.Fatalf("batch claim: %v", err)
	}
	if len(jobs) != 2 {
		t.Fatalf("batch claimed %d jobs, want 2", len(jobs))
	}
	for _, j := range jobs {
		if !j.StatusDirty || j.WantStatus != 2 || j.Lease <= time.Now().Unix() {
			t.Fatalf("job = %+v, want a status-dirty disable carrying a live lease", j)
		}
		if err := ClearDirty(ctx, db, j); err != nil {
			t.Fatalf("clear job %d under its lease: %v", j.ChannelID, err)
		}
	}
	if rows := placementsOf(t, db, []int{4105, 4106}); len(rows) != 2 {
		t.Fatalf("placements left = %d, want 2", len(rows))
	}
}
