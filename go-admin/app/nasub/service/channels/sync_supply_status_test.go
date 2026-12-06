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
	commonmodels "go-admin/common/models"
)

// SyncSupplyStatuses 的派生规则契约（非对称 + want 护栏）：全关翻 2、有一条
// want=1 的「启用」翻 1；「启用」全来自 want=2 渠道（带外改动）不翻——那是
// 失联页该裁决的冲突；空批次与全软删批次不判；同值 no-op 不写审计。
var syncSupplyDBRun atomic.Int64

func syncSupplyDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), syncSupplyDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Supply{}, &models.Channel{}, &models.ChannelPlacement{}, &models.AuditLog{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func seedSyncSupply(t *testing.T, db *gorm.DB, id, status int) {
	t.Helper()
	if err := db.Create(&models.Supply{Model: commonmodels.Model{Id: id}, Status: status}).Error; err != nil {
		t.Fatalf("seed supply %d: %v", id, err)
	}
}

func seedSyncChannel(t *testing.T, db *gorm.DB, id, supplyID, want int, cached *int) {
	t.Helper()
	sid := supplyID
	if err := db.Create(&models.Channel{Id: id, SupplyId: &sid, WantStatus: want, CachedStatus: cached}).Error; err != nil {
		t.Fatalf("seed channel %d: %v", id, err)
	}
}

func supplyStatus(t *testing.T, db *gorm.DB, id int) int {
	t.Helper()
	var row models.Supply
	if err := db.First(&row, "id = ?", id).Error; err != nil {
		t.Fatalf("reload supply %d: %v", id, err)
	}
	return row.Status
}

func auditCount(t *testing.T, db *gorm.DB, action string) int {
	t.Helper()
	var n int64
	if err := db.Model(&models.AuditLog{}).Where("action = ?", action).Count(&n).Error; err != nil {
		t.Fatalf("count audit %s: %v", action, err)
	}
	return int(n)
}

func TestSyncSupplyAutoFlipsAllOffThenAnyOn(t *testing.T) {
	db := syncSupplyDB(t)
	seedSyncSupply(t, db, 9, 1)
	seedSyncChannel(t, db, 51, 9, 1, intPtr(2)) // 人工停用
	seedSyncChannel(t, db, 52, 9, 1, intPtr(3)) // 站点自动禁用：也是「关」

	SyncSupplyStatuses(context.Background(), db, []int{9})

	if got := supplyStatus(t, db, 9); got != 2 {
		t.Fatalf("全关（含快照3）应把批次翻成 2, 得 %d", got)
	}
	if n := auditCount(t, db, "supply.auto_status"); n != 1 {
		t.Fatalf("真实翻状态应写 1 条审计, 得 %d", n)
	}
	var row models.AuditLog
	if err := db.Where("action = ?", "supply.auto_status").First(&row).Error; err != nil {
		t.Fatalf("load audit: %v", err)
	}
	if row.ActorName != "system" || row.TargetId != "9" || !row.Success {
		t.Fatalf("审计应为 system/channel 目标 9/成功, 得 %+v", row)
	}

	// 恢复：一条回「启用」（want 从未变过，护栏不挡）→ 批次翻回 1
	if err := db.Model(&models.Channel{}).Where("id = ?", 51).Update("cached_status", 1).Error; err != nil {
		t.Fatalf("re-enable channel: %v", err)
	}
	SyncSupplyStatuses(context.Background(), db, []int{9, 9}) // 重复 id 去重
	if got := supplyStatus(t, db, 9); got != 1 {
		t.Fatalf("有一条 want=1 的「启用」应把批次翻回 1, 得 %d", got)
	}
	if n := auditCount(t, db, "supply.auto_status"); n != 2 {
		t.Fatalf("两次真实翻转应共 2 条审计, 得 %d", n)
	}
}

func TestSyncSupplyAutoGuardBlocksWantOffExternalOn(t *testing.T) {
	db := syncSupplyDB(t)
	seedSyncSupply(t, db, 9, 2) // 人工刚停批次
	// 旧快照仍读「启用」但 want=2（收敛在途）；另一条已是「关」
	seedSyncChannel(t, db, 51, 9, 2, intPtr(1))
	seedSyncChannel(t, db, 52, 9, 2, intPtr(2))

	SyncSupplyStatuses(context.Background(), db, []int{9})

	if got := supplyStatus(t, db, 9); got != 2 {
		t.Fatalf("护栏：带外「启用」全来自 want=2 渠道时批次不得翻回 1, 得 %d", got)
	}
	if n := auditCount(t, db, "supply.auto_status"); n != 0 {
		t.Fatalf("未翻转不应写审计, 得 %d", n)
	}
}

// 停用方向的投递收口护栏：人工启用收敛在途时（投放置脏、站点还没收到），
// 旧快照的「关」是在途残影，不得把批次翻回停用——否则人工启用被打回去
// （站点宕机时永远翻不回来）。投放收口且快照跟上来之后才认实况；站点在
// 投递之后自动禁用（投放干净 + 快照 3）则照常判停用。
func TestSyncSupplyAutoOffWaitsForCleanDelivery(t *testing.T) {
	db := syncSupplyDB(t)
	seedSyncSupply(t, db, 9, 1)
	seedSyncChannel(t, db, 51, 9, 1, intPtr(2)) // 人工启用收敛在途：快照还是旧的「关」
	pl := models.ChannelPlacement{ChannelId: 51, PoolId: 7, State: "created", StatusDirty: true}
	if err := db.Create(&pl).Error; err != nil {
		t.Fatalf("seed placement: %v", err)
	}

	ctx := context.Background()
	SyncSupplyStatuses(ctx, db, []int{9})
	if got := supplyStatus(t, db, 9); got != 1 {
		t.Fatalf("投递未收口不得把人工启用翻成停用, 得 %d", got)
	}
	if n := auditCount(t, db, "supply.auto_status"); n != 0 {
		t.Fatalf("未翻转不应写审计, 得 %d", n)
	}

	// 失败投放不算未收口：创建失败是终态（方案 B 无钥可重试，永远不会把
	// 人工启用送达），快照已被 DemoteGoneStatuses 降成 2 的全关实况由此能
	// 落成停用——「远端已删/创建失败」批次不再被死投放撑住。
	if err := db.Model(&models.ChannelPlacement{}).Where("channel_id = 51").
		Updates(map[string]any{"status_dirty": false, "state": "failed"}).Error; err != nil {
		t.Fatalf("stage failed placement: %v", err)
	}
	SyncSupplyStatuses(ctx, db, []int{9})
	if got := supplyStatus(t, db, 9); got != 2 {
		t.Fatalf("failed 投放是终态，全关实况应判停用, 得 %d", got)
	}
	if n := auditCount(t, db, "supply.auto_status"); n != 1 {
		t.Fatalf("翻转应写 1 条审计, 得 %d", n)
	}

	// 收口 + 快照跟上来（重推成功、复刻读回启用）→ on_intent 规则把批次
	// 自愈翻回启用
	if err := db.Model(&models.ChannelPlacement{}).Where("channel_id = 51").
		Update("state", "created").Error; err != nil {
		t.Fatalf("stage delivered: %v", err)
	}
	if err := db.Model(&models.Channel{}).Where("id = 51").Update("cached_status", 1).Error; err != nil {
		t.Fatalf("stage read-back: %v", err)
	}
	SyncSupplyStatuses(ctx, db, []int{9})
	if got := supplyStatus(t, db, 9); got != 1 {
		t.Fatalf("收口且实况启用应把批次翻回 1, 得 %d", got)
	}
	if n := auditCount(t, db, "supply.auto_status"); n != 2 {
		t.Fatalf("两次真实翻转应共 2 条审计, 得 %d", n)
	}

	// 投放干净之后站点自动禁用（快照 3）→ 实况赢了，照常判停用
	if err := db.Model(&models.Channel{}).Where("id = 51").Update("cached_status", 3).Error; err != nil {
		t.Fatalf("stage auto-disable: %v", err)
	}
	SyncSupplyStatuses(ctx, db, []int{9})
	if got := supplyStatus(t, db, 9); got != 2 {
		t.Fatalf("投递收口后站点自动禁用应把批次翻成 2, 得 %d", got)
	}
	if n := auditCount(t, db, "supply.auto_status"); n != 3 {
		t.Fatalf("三次真实翻转应共 3 条审计, 得 %d", n)
	}
}

func TestSyncSupplyAutoUnknownSnapshotFallsBackToWant(t *testing.T) {
	db := syncSupplyDB(t)
	seedSyncSupply(t, db, 8, 1)
	seedSyncChannel(t, db, 61, 8, 2, nil) // 未探测：回退 want=2 → 全关
	seedSyncSupply(t, db, 9, 1)
	seedSyncChannel(t, db, 62, 9, 1, intPtr(0)) // 快照 0 同样回退 want=1 → 保持 1

	SyncSupplyStatuses(context.Background(), db, []int{8, 9})

	if got := supplyStatus(t, db, 8); got != 2 {
		t.Fatalf("未探测回退 want=2 后全关应翻 2, 得 %d", got)
	}
	if got := supplyStatus(t, db, 9); got != 1 {
		t.Fatalf("快照 0 回退 want=1 应保持 1, 得 %d", got)
	}
	if n := auditCount(t, db, "supply.auto_status"); n != 1 {
		t.Fatalf("只有批次 8 真实翻转, 应 1 条审计, 得 %d", n)
	}
}

func TestSyncSupplyAutoSkipsEmptyAndSoftDeleted(t *testing.T) {
	db := syncSupplyDB(t)
	seedSyncSupply(t, db, 7, 1) // 无渠道
	seedSyncSupply(t, db, 8, 1) // 只剩软删渠道
	seedSyncChannel(t, db, 71, 8, 2, nil)
	// 软删标记走裸 UPDATE：DeletedAt 是 soft_delete 插件类型，字面量赋值绕路
	if err := db.Exec(`UPDATE nasub_channel SET deleted_at = ? WHERE id = 71`, time.Now().UnixMilli()).Error; err != nil {
		t.Fatalf("soft-delete channel 71: %v", err)
	}

	SyncSupplyStatuses(context.Background(), db, []int{7, 8, 0, -1, 999})

	if got := supplyStatus(t, db, 7); got != 1 {
		t.Fatalf("空批次不判, 应保持 1, 得 %d", got)
	}
	if got := supplyStatus(t, db, 8); got != 1 {
		t.Fatalf("全软删批次（无在册渠道）不判, 应保持 1, 得 %d", got)
	}
	if n := auditCount(t, db, "supply.auto_status"); n != 0 {
		t.Fatalf("不应写审计, 得 %d", n)
	}
}

// 全量兜底与按 id 派生同一套规则：不定 id 时全库对一遍——渠道已被
// StaleDisabledIDs 挡在补读之外的批次（子渠道全关的正例）靠它跟上；空批次、
// 全软删批次照旧不判，软删批次整行不参与。
func TestSyncAllSupplyStatusesSweepsEveryBatch(t *testing.T) {
	db := syncSupplyDB(t)
	seedSyncSupply(t, db, 9, 1)
	seedSyncChannel(t, db, 51, 9, 1, intPtr(2)) // 全关 → 批次 2
	seedSyncSupply(t, db, 8, 1)                 // 空批次 → 保持 1
	seedSyncSupply(t, db, 7, 2)
	seedSyncChannel(t, db, 61, 7, 2, intPtr(1)) // 带外「启用」全来自 want=2 → 不翻

	SyncAllSupplyStatuses(context.Background(), db)

	if got := supplyStatus(t, db, 9); got != 2 {
		t.Fatalf("全量兜底应把全关批次翻成 2, 得 %d", got)
	}
	if got := supplyStatus(t, db, 8); got != 1 {
		t.Fatalf("空批次不判, 应保持 1, 得 %d", got)
	}
	if got := supplyStatus(t, db, 7); got != 2 {
		t.Fatalf("带外启用全来自 want=2 渠道不回写, 得 %d", got)
	}
	if n := auditCount(t, db, "supply.auto_status"); n != 1 {
		t.Fatalf("只有批次 9 真实翻转, 应 1 条审计, 得 %d", n)
	}

	// 再跑一遍：同值 no-op，不重复写审计。
	SyncAllSupplyStatuses(context.Background(), db)
	if n := auditCount(t, db, "supply.auto_status"); n != 1 {
		t.Fatalf("兜底幂等, 仍应 1 条审计, 得 %d", n)
	}
}

func TestAdoptTargetNormalizesAutoDisabled(t *testing.T) {
	if got, ok := adoptTarget(intPtr(3)); !ok || got != 2 {
		t.Fatalf("快照 3 应归一化成 want=2, 得 (%d,%v)", got, ok)
	}
	if got, ok := adoptTarget(intPtr(1)); !ok || got != 1 {
		t.Fatalf("快照 1 应原样采纳, 得 (%d,%v)", got, ok)
	}
	if _, ok := adoptTarget(nil); ok {
		t.Fatal("无快照不可采纳")
	}
	if _, ok := adoptTarget(intPtr(0)); ok {
		t.Fatal("快照 0（未探测）不可采纳")
	}
}

func TestAdoptRemoteThenSyncClearsBatchDivergence(t *testing.T) {
	// 「以站点为准」的收敛终点：采纳（want 改站点实值）后派生步把批次行拉到
	// 同一边——batch_diverged 的失联行随之消掉（lostChannelCond 的
	// s.status <> c.want_status 不再命中）。
	db := syncSupplyDB(t)
	seedSyncSupply(t, db, 9, 1)
	seedSyncChannel(t, db, 51, 9, 1, intPtr(2)) // 站点已人工停用

	if err := AdoptRemoteStatus(context.Background(), db, 51, 2); err != nil {
		t.Fatalf("AdoptRemoteStatus: %v", err)
	}
	SyncSupplyStatuses(context.Background(), db, []int{9})

	if got := supplyStatus(t, db, 9); got != 2 {
		t.Fatalf("采纳站点停用后批次应跟随翻 2, 得 %d", got)
	}
	// 采纳后的对账条件不再命中：批次与渠道意图一致、远端一致、无脏投放
	var n int64
	if err := db.Raw(`SELECT COUNT(*) FROM nasub_channel c
		JOIN nasub_supply s ON s.id = c.supply_id
		WHERE c.supply_id = 9 AND c.deleted_at = 0 AND ` + fmt.Sprintf(lostChannelCond, "s.status")).Scan(&n).Error; err != nil {
		t.Fatalf("recount lost: %v", err)
	}
	if n != 0 {
		t.Fatalf("采纳+校准后批次下不应再有失联渠道, 得 %d", n)
	}
}
