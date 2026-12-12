package service

import (
	"context"
	"fmt"
	"testing"
	"time"

	adminmodels "go-admin/app/admin/models"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/syncinfra"
)

// 本文件补推送舰队的回收/退避/围栏细节（歧义找回、部分解密失败等主路径
// 见 keys_push_test.go / sync_regression_test.go）：
//  1. ProcessGroup 开头的租约回收：崩溃遗留的过期 pushing 行收回重排，
//     与同组 pending 行一起进块，不丢不重；
//  2. retryChunk 的退避阶梯与终态：attempts 耗尽只对无批次名的行转 failed，
//     冻结批次行按 1h 封顶退避无限重试（歧义创建可按名找回的设计意图）；
//  3. applyChunk 的认领令牌 CAS：过期令牌的旧持有者覆盖不了收口；
//  4. SweepAnomalies 三类超时候选落台账 + 指纹去重；
//  5. 状态回读调度写的租约围栏（fenceWorker）。

// 过期 pushing 行收回重排：在途进程崩溃留下的 pushing 行（租约已过）被
// ProcessGroup 首步收回 pending，与同组 pending 行一起认领进块——不因崩
// 溃卡死在 pushing，也不重复建渠道（同一块一个推送名）。
func TestKeyPushProcessGroupReclaimsExpiredPushing(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	siteId := upload3(t, db, f, 2)
	subs := loadSubs(t, db)
	// 全部行拨到立即到期，再模拟崩溃遗留：首行 pushing 且租约已过（令牌
	// 是上一任持有者的）
	dueNow(t, db)
	if err := db.Model(&models.SupplyKeyChannel{}).Where("id = ?", subs[0].Id).
		Updates(map[string]interface{}{"state": models.SupplyKeyChannelPushing,
			"next_attempt_at": 1, "push_lease_token": "stale-token"}).Error; err != nil {
		t.Fatalf("seed stuck row: %v", err)
	}

	p := keyPushSvc(db)
	resetSiteGuard()
	p.ProcessGroup(context.Background(), siteId, subs[0].RuleId)

	creates, _ := f.snapshot()
	if len(creates) != 1 {
		t.Fatalf("creates = %d, want 1（收回的行与 pending 行同块一次推送）", len(creates))
	}
	subs = loadSubs(t, db)
	if subs[0].State != models.SupplyKeyChannelCreated || subs[1].State != models.SupplyKeyChannelCreated {
		t.Fatalf("rows = %s/%s, want created（过期租约收回后正常收口）", subs[0].State, subs[1].State)
	}
	if subs[0].PushLeaseToken != "" || subs[1].PushLeaseToken != "" {
		t.Fatal("created rows kept a lease token")
	}
	if subs[2].State != models.SupplyKeyChannelPending {
		t.Fatalf("third row = %s, want pending（不足阈值攒着等）", subs[2].State)
	}
	// 建成后站点行回读调度复位（下一拍就翻渠道清单）
	var site models.Site
	if err := db.Where("id = ?", siteId).Take(&site).Error; err != nil {
		t.Fatalf("load site: %v", err)
	}
	if site.StateReadNextAt != 0 {
		t.Fatalf("state_read_next_at = %d, want 0（建成即排程回读）", site.StateReadNextAt)
	}
}

// 退避阶梯与终态不对称：无批次名的行 attempts 耗尽转 failed（确认没人能
// 按名找回）；带冻结批次名的行永不终态——歧义创建可能已在站点上，重试沿
// 冻结名找回（上限封顶 1h 退避）。
func TestKeyPushRetryBackoffAndTerminalCap(t *testing.T) {
	db := keysDB(t)
	rowFresh := seedChannelRow(t, db, func(r *models.SupplyKeyChannel) { r.Attempts = 7 })
	rowMid := seedChannelRow(t, db, func(r *models.SupplyKeyChannel) { r.Attempts = 5 })
	rowFrozen := seedChannelRow(t, db, func(r *models.SupplyKeyChannel) {
		r.Attempts = 99
		r.PushBatchName = "frozen-tag"
		r.ChannelName = "frozen-tag"
	})

	p := pushBatchSvc(db)
	fresh, mid, frozen := loadSubRow(t, db, rowFresh.Id), loadSubRow(t, db, rowMid.Id), loadSubRow(t, db, rowFrozen.Id)
	p.retryChunk([]models.SupplyKeyChannel{fresh, mid, frozen}, "站点超时", "")

	afterFresh := loadSubRow(t, db, rowFresh.Id)
	if afterFresh.State != models.SupplyKeyChannelFailed || afterFresh.Attempts != 7 {
		t.Fatalf("fresh row = %s attempts %d, want failed(耗尽, 不再涨) ", afterFresh.State, afterFresh.Attempts)
	}
	afterMid := loadSubRow(t, db, rowMid.Id)
	if afterMid.State != models.SupplyKeyChannelPending || afterMid.Attempts != 6 ||
		afterMid.NextAttemptAt != pushBatchNow+1920 { // 60 << (6-1) = 1920
		t.Fatalf("mid row = %s attempts %d next %d, want pending/6/now+1920", afterMid.State, afterMid.Attempts, afterMid.NextAttemptAt)
	}
	afterFrozen := loadSubRow(t, db, rowFrozen.Id)
	if afterFrozen.State != models.SupplyKeyChannelPending || afterFrozen.Attempts != models.SupplyKeyChannelAttemptMax ||
		afterFrozen.NextAttemptAt != pushBatchNow+models.SupplyKeyChannelBackoffMax {
		t.Fatalf("frozen row = %s attempts %d next %d, want pending/%d/now+%d（冻结名行不终态，退避封顶）",
			afterFrozen.State, afterFrozen.Attempts, afterFrozen.NextAttemptAt,
			models.SupplyKeyChannelAttemptMax, models.SupplyKeyChannelBackoffMax)
	}
	if afterFrozen.PushBatchName != "frozen-tag" {
		t.Fatalf("frozen row batch = %q, want 沿用冻结名", afterFrozen.PushBatchName)
	}
}

// applyChunk 的收口 CAS：认领令牌不符（租约已被接管/收回）的旧持有者
// 覆盖不了行状态——收口必须发生在有效认领之下；令牌相符照常收口。
func TestKeyPushApplyChunkStaleClaimTokenCannotWrite(t *testing.T) {
	db := keysDB(t)
	row := seedChannelRow(t, db, nil)
	if err := db.Model(&models.SupplyKeyChannel{}).Where("id = ?", row.Id).
		Updates(map[string]interface{}{"state": models.SupplyKeyChannelPushing,
			"push_lease_token": "tok-a", "next_attempt_at": 9_999_999}).Error; err != nil {
		t.Fatalf("seed claim: %v", err)
	}
	p := pushBatchSvc(db)
	live := loadSubRow(t, db, row.Id)

	p.applyChunk([]models.SupplyKeyChannel{live}, map[string]interface{}{
		"state": models.SupplyKeyChannelCreated, "newapi_channel_id": 42,
	}, "created", "tok-b")
	stale := loadSubRow(t, db, row.Id)
	if stale.State != models.SupplyKeyChannelPushing || stale.NewapiChannelId != nil {
		t.Fatalf("stale token wrote through: %s id %+v", stale.State, stale.NewapiChannelId)
	}

	p.applyChunk([]models.SupplyKeyChannel{live}, map[string]interface{}{
		"state": models.SupplyKeyChannelCreated, "newapi_channel_id": 42,
	}, "created", "tok-a")
	done := loadSubRow(t, db, row.Id)
	if done.State != models.SupplyKeyChannelCreated || done.NewapiChannelId == nil || *done.NewapiChannelId != 42 {
		t.Fatalf("valid token write failed: %s id %+v", done.State, done.NewapiChannelId)
	}
}

// SweepAnomalies 三类超时候选：failed 行落 push_stuck；created 行脏标记挂
// 着且送达租约超时落 delivery_stuck；回读连续错误超阈值按站点落一行
// site_read_error（rowId=0）。攒批等待行（attempts=0）不在判定面。指纹唯
// 一键去重：重复扫描不刷台账。
func TestKeyPushAnomalySweepFilesThreeTimeouts(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	_ = upload3(t, db, f, 1)
	if err := db.AutoMigrate(&models.KeyAnomaly{}); err != nil {
		t.Fatalf("migrate anomaly: %v", err)
	}
	if err := db.Create(&adminmodels.SysUser{UserId: 7, Username: "u7", NickName: "七号", Status: "2"}).Error; err != nil {
		t.Fatalf("seed owner: %v", err)
	}

	const NOW = int64(3_000_000)
	subs := loadSubs(t, db)
	// row0：终态失败（等人工）→ push_stuck
	if err := db.Model(&models.SupplyKeyChannel{}).Where("id = ?", subs[0].Id).
		Update("state", models.SupplyKeyChannelFailed).Error; err != nil {
		t.Fatalf("seed failed row: %v", err)
	}
	// row1：created + 脏标记 + 送达租约超时 → delivery_stuck
	if err := db.Model(&models.SupplyKeyChannel{}).Where("id = ?", subs[1].Id).
		Updates(map[string]interface{}{"state": models.SupplyKeyChannelCreated,
			"newapi_channel_id": 201, "status_dirty": true,
			"update_next_at": NOW - int64(AnomalyStuckDeliveryAfter/time.Second) - 1}).Error; err != nil {
		t.Fatalf("seed stale delivery row: %v", err)
	}
	// row2：created + 回读连续错误超阈值 → site_read_error（站点级一行）
	if err := db.Model(&models.SupplyKeyChannel{}).Where("id = ?", subs[2].Id).
		Updates(map[string]interface{}{"state": models.SupplyKeyChannelCreated,
			"newapi_channel_id": 202, "state_read_error_since": NOW - int64(AnomalyReadErrorAfter/time.Second) - 1}).Error; err != nil {
		t.Fatalf("seed read error row: %v", err)
	}

	p := keyPushSvc(db)
	p.nowf = func() int64 { return NOW }
	resetSiteGuard()
	p.SweepAnomalies(context.Background())

	countByKind := func(kind string) int64 {
		var n int64
		db.Model(&models.KeyAnomaly{}).Where("kind = ?", kind).Count(&n)
		return n
	}
	if countByKind(models.KeyAnomalyPushStuck) != 1 {
		t.Fatalf("push_stuck rows = %d, want 1", countByKind(models.KeyAnomalyPushStuck))
	}
	if countByKind(models.KeyAnomalyDeliveryStuck) != 1 {
		t.Fatalf("delivery_stuck rows = %d, want 1", countByKind(models.KeyAnomalyDeliveryStuck))
	}
	if countByKind(models.KeyAnomalySiteReadError) != 1 {
		t.Fatalf("site_read_error rows = %d, want 1（站点级一行）", countByKind(models.KeyAnomalySiteReadError))
	}
	var siteLevel models.KeyAnomaly
	if err := db.Where("kind = ?", models.KeyAnomalySiteReadError).First(&siteLevel).Error; err != nil {
		t.Fatalf("load site-level anomaly: %v", err)
	}
	if siteLevel.RowId != 0 {
		t.Fatalf("site_read_error row_id = %d, want 0", siteLevel.RowId)
	}

	// 指纹去重：再扫一轮不新增行（同问题并一行历史）
	p.SweepAnomalies(context.Background())
	var total int64
	db.Model(&models.KeyAnomaly{}).Count(&total)
	if total != 3 {
		t.Fatalf("anomalies after re-sweep = %d, want 3（指纹去重不刷台账）", total)
	}
}

// 状态回读调度的租约围栏：持有租约时排程写照常；租约被接管后，旧持有
// 者的排程写被 fenceWorker 拦下——回读节奏不归丢了租约的轮管。
func TestKeyPushStateReadScheduleFencedByLease(t *testing.T) {
	db := keysDB(t)
	if err := db.AutoMigrate(&syncinfra.WorkerLease{}); err != nil {
		t.Fatalf("migrate lease: %v", err)
	}
	_ = upload3(t, db, newFakeChannelSite(t), 1)
	const NOW = int64(4_000_000)
	if err := db.Model(&models.Site{}).Where("id = ?", 1).Update("state_read_next_at", 100).Error; err != nil {
		t.Fatalf("seed schedule: %v", err)
	}

	l := syncinfra.NewLease(db, "t:push:lease", syncinfra.LeaseSlotPush)
	p := keyPushSvc(db)
	p.nowf = func() int64 { return NOW }
	p.lease = l
	ctx := context.Background()

	if !l.Acquire(NOW) {
		t.Fatal("acquire = false")
	}
	if err := p.setStateReadNextAt(ctx, 1, 900); err != nil {
		t.Fatalf("schedule while held: %v", err)
	}
	var site models.Site
	db.Where("id = ?", 1).Take(&site)
	if site.StateReadNextAt != 900 {
		t.Fatalf("state_read_next_at = %d, want 900（持租约正常排程）", site.StateReadNextAt)
	}

	// 接管（过期 + 换主）：旧持有者的排程写被围栏拦下
	if err := db.Model(&syncinfra.WorkerLease{}).Where("id = ?", syncinfra.LeaseSlotPush).
		Updates(map[string]interface{}{"holder": "intruder", "held_until": NOW + 120}).Error; err != nil {
		t.Fatalf("steal lease: %v", err)
	}
	if err := p.setStateReadNextAt(ctx, 1, 1000); err != nil {
		t.Fatalf("fenced write errored (want silent skip): %v", err)
	}
	db.Where("id = ?", 1).Take(&site)
	if site.StateReadNextAt != 900 {
		t.Fatalf("state_read_next_at = %d, want 900（丢租约的轮改不动排程）", site.StateReadNextAt)
	}
}

// loadSubRow 按 id 取一条子表行。
func loadSubRow(t *testing.T, db *gorm.DB, id int) models.SupplyKeyChannel {
	t.Helper()
	var row models.SupplyKeyChannel
	if err := db.Where("id = ?", id).Take(&row).Error; err != nil {
		t.Fatalf("load sub row %d: %v", id, err)
	}
	return row
}

// 建渠道歧义的台账：create 歧义失败（500）且按名一直找不回——重试次数到
// 封顶（第 8 次）落 push_ambiguous 并随每轮复现涨次数；阈值前不落台账。
// 行保持 pending 冻结名无限重试（可能已在站点建成，终态失败会误伤）。
func TestKeyPushAmbiguousRetryFilesAnomaly(t *testing.T) {
	f := newFakeChannelSite(t)
	f.status = 500
	db := keysDB(t)
	if err := db.AutoMigrate(&models.KeyAnomaly{}); err != nil {
		t.Fatalf("migrate anomaly: %v", err)
	}
	if err := db.Create(&adminmodels.SysUser{UserId: 7, Username: "u7", NickName: "七号", Status: "2"}).Error; err != nil {
		t.Fatalf("seed owner: %v", err)
	}
	siteId := uploadOne(t, db, f, "req-amb")
	subs := loadSubs(t, db)

	push := keyPushSvc(db)
	resetSiteGuard()
	push.ProcessGroup(context.Background(), siteId, subs[0].RuleId)
	var n int64
	db.Model(&models.KeyAnomaly{}).Where("kind = ?", models.KeyAnomalyPushAmbiguous).Count(&n)
	if n != 0 {
		t.Fatalf("anomalies at first ambiguous retry = %d, want 0（阈值前不落台账）", n)
	}

	// 拨到重试封顶前：本轮 7→8 歧义 → 落台账
	dueNow(t, db)
	if err := db.Model(&models.SupplyKeyChannel{}).Where("id = ?", subs[0].Id).
		Update("attempts", AnomalyAmbiguousAfter-1).Error; err != nil {
		t.Fatalf("set attempts: %v", err)
	}
	resetSiteGuard()
	push.ProcessGroup(context.Background(), siteId, subs[0].RuleId)
	db.Model(&models.KeyAnomaly{}).Where("kind = ?", models.KeyAnomalyPushAmbiguous).Count(&n)
	if n != 1 {
		t.Fatalf("anomalies at retry cap = %d, want 1", n)
	}
	subs = loadSubs(t, db)
	if subs[0].State != models.SupplyKeyChannelPending || subs[0].Attempts != AnomalyAmbiguousAfter || subs[0].PushBatchName == "" {
		t.Fatalf("row = %s attempts %d batch %q, want pending/%d/冻结名（歧义行不终态）",
			subs[0].State, subs[0].Attempts, subs[0].PushBatchName, AnomalyAmbiguousAfter)
	}

	// 再来一轮歧义：同指纹并一行，涨次数（台账心跳不刷屏）
	dueNow(t, db)
	resetSiteGuard()
	push.ProcessGroup(context.Background(), siteId, subs[0].RuleId)
	var anomalies []models.KeyAnomaly
	db.Where("kind = ?", models.KeyAnomalyPushAmbiguous).Find(&anomalies)
	if len(anomalies) != 1 || anomalies[0].Occurrences < 2 {
		t.Fatalf("anomalies = %d occurrences %d, want 1 行 occurrences >= 2", len(anomalies), anomalies[0].Occurrences)
	}
}

// 回归钉（2eeb53f 曾把未完扫描的 checkpoint 推 state_read_next_at=now+120s）：
// 翻页进行中的站点下一拍必须仍够得着门槛（state_read_next_at <= now），
// checkpoint 只进页码——推了排程会把 10 页/轮的大站拖成 4 倍周期，
// remote_deleted 判定与状态快照整体滞后。
func TestKeyPushInProgressScanKeepsNextTickEligible(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	_ = upload3(t, db, f, 1)
	markCreated(t, db)
	for id := 1200; id >= 101; id-- { // 1100 渠道 = 11 页：一轮翻不完
		f.channels = append(f.channels, channelRowShape{ID: id, Name: fmt.Sprintf("channel-%d", id), Status: 3, UsedQuota: 123})
	}
	resetSiteGuard()
	keyPushSvc(db).ReconcileStates(context.Background())

	var site models.Site
	if err := db.Where("id = ?", 1).Take(&site).Error; err != nil {
		t.Fatalf("load site: %v", err)
	}
	if site.StateScanPage == 0 {
		t.Fatalf("scan checkpoint not advanced: page=%d", site.StateScanPage)
	}
	if site.StateReadNextAt > time.Now().Unix() {
		t.Fatalf("in-progress scan pushed state_read_next_at to %d（下一拍被门槛拦掉）", site.StateReadNextAt)
	}
	// 紧随的下一拍立即续翻：整份清单翻完、渠道 101 拿到快照
	resetSiteGuard()
	keyPushSvc(db).ReconcileStates(context.Background())
	var row models.SupplyKeyChannel
	db.Where("newapi_channel_id = ?", 101).First(&row)
	if row.CachedStatus != 3 {
		t.Fatalf("channel 101 cached_status = %d after second tick, want 3（续翻到页 11）", row.CachedStatus)
	}
}
