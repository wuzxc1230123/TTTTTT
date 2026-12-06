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

// 意图先行（CAP 本地消息表顺序）的存储端契约：CommitWantStatus 把
// want_status 与**全部已建投放**的 status_dirty 在同一事务落库（fast path
// 还没跑，谁会送达还不知道，所以全部先标脏）；ClearDirtyPools 是它的对偶
// ——现场送达的池撤旗，未送达的保持 dirty 由 worker 收敛。
// -count=N 重跑时共享内存库按名字复用会撞上第一遍的数据：包级序号让每次
// 开库（含重跑）都拿一份全新库。
var setWantDBRun atomic.Int64

func TestCommitWantStatusMarksAllCreatedDirty(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), setWantDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Channel{}, &models.ChannelPlacement{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	seed := []models.ChannelPlacement{
		{ChannelId: 500, PoolId: 7, State: "created"},
		{ChannelId: 500, PoolId: 8, State: "created"},
		{ChannelId: 500, PoolId: 9, State: "failed"},
	}
	for i := range seed {
		if err := db.Create(&seed[i]).Error; err != nil {
			t.Fatalf("seed placement: %v", err)
		}
	}
	if err := db.Create(&models.Channel{Id: 500, WantStatus: 1}).Error; err != nil {
		t.Fatalf("seed channel: %v", err)
	}

	if err := CommitWantStatus(context.Background(), db, 500, 2); err != nil {
		t.Fatalf("CommitWantStatus: %v", err)
	}
	var ch models.Channel
	if err := db.First(&ch, "id = ?", 500).Error; err != nil {
		t.Fatalf("reload channel: %v", err)
	}
	if ch.WantStatus != 2 {
		t.Fatalf("want_status 应更新为 2, 得 %d", ch.WantStatus)
	}
	var rows []models.ChannelPlacement
	if err := db.Where("channel_id = ?", 500).Order("pool_id").Find(&rows).Error; err != nil {
		t.Fatalf("reload placements: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("应有 3 条投放, 得 %d", len(rows))
	}
	// 已建投放（created）全部标脏——进程此时中断，worker 也会按标志补到位
	if !rows[0].StatusDirty || !rows[1].StatusDirty {
		t.Fatalf("created 投放（池 7/8）都应标记 status_dirty（意图先行）")
	}
	// 非 created（failed）不抢跑：它的状态由 RetryPlacement 管理
	if rows[2].StatusDirty {
		t.Fatalf("failed 投放（池 9）不应被 CommitWantStatus 标脏")
	}
}

func TestClearDirtyPoolsClearsOnlyDelivered(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), setWantDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Channel{}, &models.ChannelPlacement{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	seed := []models.ChannelPlacement{
		{ChannelId: 500, PoolId: 7, State: "created"},
		{ChannelId: 500, PoolId: 8, State: "created", LastError: "站点曾经不可达"},
	}
	for i := range seed {
		if err := db.Create(&seed[i]).Error; err != nil {
			t.Fatalf("seed placement: %v", err)
		}
	}
	if err := db.Create(&models.Channel{Id: 500, WantStatus: 1}).Error; err != nil {
		t.Fatalf("seed channel: %v", err)
	}
	if err := CommitWantStatus(context.Background(), db, 500, 2); err != nil {
		t.Fatalf("CommitWantStatus: %v", err)
	}

	// fast path 只送达了池 7：撤它的旗，池 8 保持 dirty 等 worker
	if err := ClearDirtyPools(context.Background(), db, 500, []int64{7}, true, false, false); err != nil {
		t.Fatalf("ClearDirtyPools: %v", err)
	}
	var rows []models.ChannelPlacement
	if err := db.Where("channel_id = ?", 500).Order("pool_id").Find(&rows).Error; err != nil {
		t.Fatalf("reload placements: %v", err)
	}
	if rows[0].StatusDirty {
		t.Fatalf("已送达的池 7 应撤旗（worker 不重复下发）")
	}
	if !rows[1].StatusDirty {
		t.Fatalf("未送达的池 8 应保持 status_dirty")
	}
	if rows[1].LastError == "" {
		t.Fatalf("仍有脏标志的池 8 不应清 last_error（页面与对账要看它）")
	}

	// 池 8 送达后（flags 全清）：last_error 一并清掉
	if err := ClearDirtyPools(context.Background(), db, 500, []int64{8}, true, false, false); err != nil {
		t.Fatalf("ClearDirtyPools(8): %v", err)
	}
	var clean models.ChannelPlacement
	if err := db.Where("channel_id = ? AND pool_id = ?", 500, 8).First(&clean).Error; err != nil {
		t.Fatalf("reload pool 8: %v", err)
	}
	if clean.StatusDirty || clean.LastError != "" {
		t.Fatalf("flags 全清后应连带清 last_error, 得 dirty=%v err=%q", clean.StatusDirty, clean.LastError)
	}

	// delivered 为空是合法调用（全部命中失败/无 live）：不炸不误清
	if err := ClearDirtyPools(context.Background(), db, 500, nil, true, false, false); err != nil {
		t.Fatalf("ClearDirtyPools(empty): %v", err)
	}
}

func iptr(v int) *int { return &v }

// 同值重提修复漂移：want=1、站点已漂到 2（cached_status=2）时再提交 1——
// want 没变（MySQL 影响行数 0），但快照≠目标，投放仍要置脏让 worker 把
// 站点拉回来。这是「n==0 短路」修复后的核心行为。
func TestCommitWantStatusSameValueRepairsDrift(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), setWantDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Channel{}, &models.ChannelPlacement{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Create(&models.Channel{Id: 600, WantStatus: 1, CachedStatus: iptr(2)}).Error; err != nil {
		t.Fatalf("seed channel: %v", err)
	}
	if err := db.Create(&models.ChannelPlacement{ChannelId: 600, PoolId: 7, State: "created"}).Error; err != nil {
		t.Fatalf("seed placement: %v", err)
	}

	if err := CommitWantStatus(context.Background(), db, 600, 1); err != nil {
		t.Fatalf("CommitWantStatus: %v", err)
	}
	var row models.ChannelPlacement
	if err := db.Where("channel_id = ?", 600).First(&row).Error; err != nil {
		t.Fatalf("reload placement: %v", err)
	}
	if !row.StatusDirty {
		t.Fatalf("漂移渠道的同值重提必须置脏（worker 才会补推）")
	}
}

// 同值重提且已收敛（cached_status == 目标、投放干净）：不置脏、不动
// next_attempt_at——重复点击不产生站点写入。
func TestCommitWantStatusSameValueConvergedStaysQuiet(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), setWantDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Channel{}, &models.ChannelPlacement{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Create(&models.Channel{Id: 700, WantStatus: 1, CachedStatus: iptr(1)}).Error; err != nil {
		t.Fatalf("seed channel: %v", err)
	}
	if err := db.Create(&models.ChannelPlacement{ChannelId: 700, PoolId: 7, State: "created", NextAttemptAt: 555}).Error; err != nil {
		t.Fatalf("seed placement: %v", err)
	}

	if err := CommitWantStatus(context.Background(), db, 700, 1); err != nil {
		t.Fatalf("CommitWantStatus: %v", err)
	}
	var row models.ChannelPlacement
	if err := db.Where("channel_id = ?", 700).First(&row).Error; err != nil {
		t.Fatalf("reload placement: %v", err)
	}
	if row.StatusDirty || row.NextAttemptAt != 555 {
		t.Fatalf("已收敛的同值重提应保持安静, 得 dirty=%v next=%d", row.StatusDirty, row.NextAttemptAt)
	}
}

// 批次同值重提：漂移渠道置脏并计数，收敛渠道安静；返回值 = 需补推的渠道数。
// 同时证明置脏语句的子查询写法在 SQLite 上可跑（生产 MySQL 语法通用）。
func TestCommitSupplyStatusSameValueFlagsOnlyDrift(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), setWantDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Supply{}, &models.Channel{}, &models.ChannelPlacement{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	supply := models.Supply{Label: "audit-20260101-0000-abc"}
	if err := db.Create(&supply).Error; err != nil {
		t.Fatalf("seed supply: %v", err)
	}
	drift := models.Channel{WantStatus: 1, SupplyId: &[]int{int(supply.Id)}[0], CachedStatus: iptr(2)}
	calmed := models.Channel{WantStatus: 1, SupplyId: &[]int{int(supply.Id)}[0], CachedStatus: iptr(1)}
	for _, ch := range []*models.Channel{&drift, &calmed} {
		if err := db.Create(ch).Error; err != nil {
			t.Fatalf("seed channel: %v", err)
		}
		if err := db.Create(&models.ChannelPlacement{ChannelId: ch.Id, PoolId: 7, State: "created"}).Error; err != nil {
			t.Fatalf("seed placement: %v", err)
		}
	}

	n, err := CommitSupplyStatus(context.Background(), db, int(supply.Id), 1)
	if err != nil {
		t.Fatalf("CommitSupplyStatus: %v", err)
	}
	if n != 1 {
		t.Fatalf("同值重提应只补推漂移渠道, 得 n=%d", n)
	}
	var drifted, quiet models.ChannelPlacement
	if err := db.Where("channel_id = ?", drift.Id).First(&drifted).Error; err != nil {
		t.Fatalf("reload drift placement: %v", err)
	}
	if err := db.Where("channel_id = ?", calmed.Id).First(&quiet).Error; err != nil {
		t.Fatalf("reload calm placement: %v", err)
	}
	if !drifted.StatusDirty {
		t.Fatalf("漂移渠道的投放应置脏")
	}
	if quiet.StatusDirty {
		t.Fatalf("收敛渠道的投放应保持安静")
	}
}

// 撤状态旗连带清过期的外部归因：我方状态送达即覆盖了带外改动，那份
// 「为什么不一致」的说明已过时；只撤 config/keys 旗时归因保留。
func TestClearDirtyPoolsClearsExternalNoteWithStatus(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), setWantDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Channel{}, &models.ChannelPlacement{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Create(&models.Channel{Id: 800, WantStatus: 1}).Error; err != nil {
		t.Fatalf("seed channel: %v", err)
	}
	seed := []models.ChannelPlacement{
		{ChannelId: 800, PoolId: 7, State: "created", StatusDirty: true, ExternalNote: `{"actor":"ops-alice","action":"channel.status_update","at":100}`},
		{ChannelId: 800, PoolId: 8, State: "created", ConfigDirty: true, ExternalNote: `{"actor":"ops-bob","action":"channel.update","at":101}`},
	}
	for i := range seed {
		if err := db.Create(&seed[i]).Error; err != nil {
			t.Fatalf("seed placement: %v", err)
		}
	}

	// 池 7 撤状态旗 → 归因一并清；池 8 只撤 config 旗 → 归因保留
	if err := ClearDirtyPools(context.Background(), db, 800, []int64{7}, true, false, false); err != nil {
		t.Fatalf("ClearDirtyPools(7): %v", err)
	}
	if err := ClearDirtyPools(context.Background(), db, 800, []int64{8}, false, true, false); err != nil {
		t.Fatalf("ClearDirtyPools(8): %v", err)
	}
	var s, c models.ChannelPlacement
	if err := db.Where("channel_id = ? AND pool_id = ?", 800, 7).First(&s).Error; err != nil {
		t.Fatalf("reload pool 7: %v", err)
	}
	if err := db.Where("channel_id = ? AND pool_id = ?", 800, 8).First(&c).Error; err != nil {
		t.Fatalf("reload pool 8: %v", err)
	}
	if s.ExternalNote != "" {
		t.Fatalf("状态送达后归因应清空, 得 %q", s.ExternalNote)
	}
	if c.ExternalNote == "" {
		t.Fatalf("仅撤 config 旗时归因应保留")
	}
}

// 补齐失败命中：渠道挂到既有批次下（不新建主表行），新渠道的意图沿批次
// 状态——停用批次补齐的渠道落停用意图，批次/渠道不分叉。
func TestAttachChannelsFollowsBatchStatus(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), setWantDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Supply{}, &models.Channel{}, &models.ChannelPlacement{}, &models.Pool{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	supply := models.Supply{Label: "audit-batch", Status: 2}
	if err := db.Create(&supply).Error; err != nil {
		t.Fatalf("seed supply: %v", err)
	}
	chs := []NewChannel{{OwnerUserID: 9, AdminID: 9, Label: supply.Label, Name: "audit-batch-20260101-0000-zz1",
		SupplyID: int(supply.Id), PoolID: 7, NewAPIID: 4242}}
	ids, err := attachChannels(context.Background(), db, chs, int(supply.Id))
	if err != nil {
		t.Fatalf("attachChannels: %v", err)
	}
	if len(ids) != 1 {
		t.Fatalf("应落 1 条渠道, 得 %d", len(ids))
	}
	var supCount int64
	db.Model(&models.Supply{}).Count(&supCount)
	if supCount != 1 {
		t.Fatalf("补齐不得新建主表行, 得 %d 行", supCount)
	}
	var ch models.Channel
	if err := db.First(&ch, "id = ?", ids[0]).Error; err != nil {
		t.Fatalf("reload channel: %v", err)
	}
	if ch.SupplyId == nil || *ch.SupplyId != int(supply.Id) || ch.WantStatus != 2 {
		t.Fatalf("渠道应挂原批次且意图沿批次停用, 得 supply=%v want=%d", ch.SupplyId, ch.WantStatus)
	}
}

// 提交幂等：同 request_id 命中原批次，existingBatchResult 返回其渠道清单。
func TestIdempotentReplayReturnsOriginalBatch(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), setWantDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Supply{}, &models.Channel{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	rid := "req-uuid-1"
	supply := models.Supply{Label: "audit-batch", Status: 1, RequestId: &rid}
	if err := db.Create(&supply).Error; err != nil {
		t.Fatalf("seed supply: %v", err)
	}
	if err := db.Create(&models.Channel{Id: 901, OwnerUserId: 9, SupplyId: &[]int{int(supply.Id)}[0]}).Error; err != nil {
		t.Fatalf("seed channel: %v", err)
	}
	if err := db.Exec("UPDATE nasub_channel SET deleted_at = 0 WHERE id = 901").Error; err != nil {
		t.Fatalf("fix deleted_at: %v", err)
	}

	if sup := supplyByRequestID(context.Background(), db, "req-uuid-1"); sup == nil || sup.Id != supply.Id {
		t.Fatalf("同键应命中原批次, 得 %+v", sup)
	}
	if sup := supplyByRequestID(context.Background(), db, "req-uuid-other"); sup != nil {
		t.Fatalf("异键不应命中, 得 %+v", sup)
	}
	res, err := existingBatchResult(context.Background(), db, supplyByRequestID(context.Background(), db, "req-uuid-1"))
	if err != nil {
		t.Fatalf("existingBatchResult: %v", err)
	}
	if res.SupplyID != int(supply.Id) || len(res.Channels) != 1 || res.Channels[0].ID != 901 {
		t.Fatalf("幂等回放应返回原批次与渠道, 得 %+v", res)
	}
}

// 每日兜底的候选集：48h 窗口内关闭、且这一个复核周期里没复核过的 watch 进
// 复核，最久没复核的先来；更老的、未关闭的、刚复核过的都不进（未关闭的由
// 常规 2 分钟循环管）。复核过的行盖上时刻（关闭后 due_at 记的就是它）、排到
// 队尾，updated_at 不动。
func TestSweepableBillChecks(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), setWantDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.BillCheck{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	now := time.Now()
	rows := []models.BillCheck{
		{ChannelId: 811, PoolId: 1, NewApiId: 11, Done: true, Until: now.Unix(), FirstSeen: now.Unix(), DueAt: now.Add(-3 * time.Hour).Unix()},
		{ChannelId: 812, PoolId: 1, NewApiId: 12, Done: true, Until: now.Unix(), FirstSeen: now.Unix(), DueAt: now.Add(-5 * time.Hour).Unix()},
		{ChannelId: 813, PoolId: 1, NewApiId: 13, Done: false, Until: now.Unix(), FirstSeen: now.Unix()},
		{ChannelId: 814, PoolId: 1, NewApiId: 14, Done: true, Until: now.Unix(), FirstSeen: now.Unix()},
		{ChannelId: 815, PoolId: 1, NewApiId: 15, Done: true, Until: now.Unix(), FirstSeen: now.Unix(), DueAt: now.Add(-time.Minute).Unix()},
	}
	for i := range rows {
		if err := db.Create(&rows[i]).Error; err != nil {
			t.Fatalf("seed row %d: %v", i, err)
		}
	}
	// 814 关闭于 72h 前（窗口外），其余关闭于 1h 前。
	for id, at := range map[int]time.Time{811: now.Add(-time.Hour), 812: now.Add(-time.Hour), 813: now.Add(-time.Hour),
		814: now.Add(-72 * time.Hour), 815: now.Add(-time.Hour)} {
		if err := db.Model(&models.BillCheck{}).Where("channel_id = ?", id).Update("updated_at", at).Error; err != nil {
			t.Fatalf("set updated_at of %d: %v", id, err)
		}
	}

	ctx := context.Background()
	since, sweptBefore := now.Add(-48*time.Hour).Unix(), now.Add(-BillCheckEvery)
	got := SweepableBillChecks(ctx, db, since, sweptBefore, 100)
	if len(got) != 2 || got[0].ChannelId != 812 || got[1].ChannelId != 811 {
		ids := make([]int, len(got))
		for i, r := range got {
			ids[i] = r.ChannelId
		}
		t.Fatalf("候选 = %v, want [812 811] — inside the window, not swept in the last cycle, least recently swept first", ids)
	}

	// 复核 812 之后盖戳：它排到 811 之后；updated_at 不动（窗口成员资格不变）。
	var before models.BillCheck
	if err := db.Where("channel_id = ?", 812).First(&before).Error; err != nil {
		t.Fatal(err)
	}
	stamp := now.Add(time.Second).Truncate(time.Second)
	if err := MarkBillChecksSwept(ctx, db, []int{before.Id}, stamp.Unix()); err != nil {
		t.Fatalf("mark swept: %v", err)
	}
	var after models.BillCheck
	if err := db.Where("channel_id = ?", 812).First(&after).Error; err != nil {
		t.Fatal(err)
	}
	if after.DueAt != stamp.Unix() {
		t.Fatalf("812 due_at = %d, want the sweep stamp %d", after.DueAt, stamp.Unix())
	}
	if !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Fatalf("812 updated_at moved from %v to %v — the stamp must not move the row in the window", before.UpdatedAt, after.UpdatedAt)
	}
	if got := SweepableBillChecks(ctx, db, since, sweptBefore, 100); len(got) != 1 || got[0].ChannelId != 811 {
		t.Fatalf("候选 = %+v, want only 811 once 812 is stamped", got)
	}
}

// 外部归因落库：正常写、守卫（空操作者不写）、最新覆盖旧值。
func TestNoteExternalChange(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), setWantDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.ChannelPlacement{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Create(&models.ChannelPlacement{ChannelId: 900, PoolId: 3, State: "created"}).Error; err != nil {
		t.Fatalf("seed placement: %v", err)
	}

	NoteExternalChange(context.Background(), db, 900, 3, "ops-alice", "channel.status_update", 100)
	var row models.ChannelPlacement
	if err := db.Where("channel_id = ?", 900).First(&row).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if !contains(row.ExternalNote, "ops-alice") || !contains(row.ExternalNote, "channel.status_update") {
		t.Fatalf("归因应落库, 得 %q", row.ExternalNote)
	}

	// 空操作者 = 无归因可记，保持原值
	NoteExternalChange(context.Background(), db, 900, 3, "", "channel.update", 101)
	if err := db.Where("channel_id = ?", 900).First(&row).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if !contains(row.ExternalNote, "ops-alice") {
		t.Fatalf("空操作者不应覆盖, 得 %q", row.ExternalNote)
	}

	// 最新覆盖
	NoteExternalChange(context.Background(), db, 900, 3, "ops-bob", "channel.update", 200)
	if err := db.Where("channel_id = ?", 900).First(&row).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if !contains(row.ExternalNote, "ops-bob") || contains(row.ExternalNote, "ops-alice") {
		t.Fatalf("最新归因应覆盖旧值, 得 %q", row.ExternalNote)
	}
}
