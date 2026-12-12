package service

import (
	"context"
	"testing"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/dto"
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/syncinfra"
)

// uploadOne 造「一把密钥 × 一条启用规则」的最小素材并返回站点 id。
func uploadOne(t *testing.T, db *gorm.DB, f *fakeChannelSite, requestID string) int {
	t.Helper()
	typeCode(t, db, "anthropic", 14)
	seedModelList(t, db, "anthropic", "claude-opus-4-5")
	siteId := enabledSiteWithRule(t, db, f.URL, "vip", 1, nil)
	if _, err := keysSvc(db).Create(context.Background(), 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeSingle,
		Key: "sk-a", RequestID: requestID,
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}
	return siteId
}

// 本文件钉死日志同步的「不丢数据」契约：
//  1. 欠账水位绝不被静默清零（哪怕整页都是损坏时间戳的行）——清零 = 更旧
//     的页永远没人追（回归：pageOldest==0 && more 保底）。
//  2. 翻页断点在窗口读完时必须清除——断点残留把下一轮钉回旧分页窗，
//     CursorAt 回退并卡死，新数据只剩顺带抄新的两页在救（回归）。
//  3. 两张日志表的部分落盘失败：成功的一半先落住，失败的一半靠下轮重读。
//  4. 游标回写被租约围栏拦住：丢了租约的旧持有者推进不了进度。
//  5. 停同步水位（stop_after/stopped_at）与恢复同步的清痕。
//  6. prune 的保留期边界（严格 <，边界行不删）。

// noSiteGuardForEachRound 冻结时钟下每轮轮首要清最小间隔与熔断计数。
func noSiteGuardForEachRound(t *testing.T, sync *KeyLogSync, rounds int) {
	t.Helper()
	for i := 0; i < rounds; i++ {
		resetSiteGuard()
		sync.Round(context.Background())
	}
}

// 回归 1+2（最苛刻形态）：站点整页返回 CreatedAt=0 的损坏行——
//   R1（欠账追账，16 页量）：pageOldest 无人可压 → 欠账原地不动（修复前
//      这里清零 = 更旧的页永远没人追）；翻页断点推进到第 16 页；
//   R2（断点续翻读完）：欠账清零 + 翻页断点归零（修复前断点残留）；
//   R3（正常新窗口）：CursorAt 不回退（修复前被钉回 page_end=300）。
// 损坏行本身不入库（无时间戳无法进结算日窗），一行都不落是预期。
func TestKeyLogBacklogSurvivesTimestamplessPages(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	siteId := uploadOne(t, db, f, "req-loss")
	markCreated(t, db)

	const NOW = NOWConst
	// 欠账 300：窗口 start = 300−24h−600 < 0 → fake 的 start 过滤失效，
	// 全部 CreatedAt=0 的行都进窗（1600 行 = 15 满页 + 1 满页，页页打满）
	f.mu.Lock()
	for i := 0; i < 1600; i++ {
		f.logs = append(f.logs, keyLogShape{ID: int64(i + 1), CreatedAt: 0, Type: models.KeyLogConsume,
			ChannelID: 101, ModelName: "claude-opus-4-5", PromptTokens: 10, CompletionTokens: 5, Quota: 15, UseTime: 1})
	}
	f.mu.Unlock()
	if err := db.Create(&models.KeyLogCursor{SiteId: int64(siteId), CursorAt: NOW,
		BacklogFrom: 300, LastRunAt: NOW - 60}).Error; err != nil {
		t.Fatalf("seed cursor: %v", err)
	}

	sync := &KeyLogSync{Service: logSvc(db), nowf: func() int64 { return NOW }}
	noSiteGuardForEachRound(t, sync, 1)
	var cur models.KeyLogCursor
	if err := db.First(&cur, "site_id = ?", siteId).Error; err != nil {
		t.Fatalf("load cursor: %v", err)
	}
	if cur.BacklogFrom != 300 {
		t.Fatalf("R1 backlog = %d, want 300（损坏行不得清欠账水位）", cur.BacklogFrom)
	}
	if cur.NextPage != 16 || cur.PageEnd != 300 {
		t.Fatalf("R1 checkpoint = page %d end %d, want 16/300", cur.NextPage, cur.PageEnd)
	}
	if n := countLogs(t, db); n != 0 {
		t.Fatalf("R1 logs = %d, want 0（无时间戳行不入库）", n)
	}

	noSiteGuardForEachRound(t, sync, 1)
	db.First(&cur, "site_id = ?", siteId)
	if cur.BacklogFrom != 0 {
		t.Fatalf("R2 backlog = %d, want 0（分页读完欠账清零）", cur.BacklogFrom)
	}
	if cur.NextPage != 0 || cur.PageStart != 0 || cur.PageEnd != 0 {
		t.Fatalf("R2 checkpoint = %d/%d/%d, want 0/0/0（断点必须清，残留钉死下一轮）",
			cur.PageStart, cur.PageEnd, cur.NextPage)
	}

	noSiteGuardForEachRound(t, sync, 1)
	db.First(&cur, "site_id = ?", siteId)
	if cur.CursorAt != NOW {
		t.Fatalf("R3 cursor_at = %d, want %d（游标不得回退到旧分页窗）", cur.CursorAt, NOW)
	}
	if n := countLogs(t, db); n != 0 {
		t.Fatalf("R3 logs = %d, want 0", n)
	}
}

// 回归 2（自然形态，真实时间戳）：2200 行翻两轮追完——追完那轮必须把
// 翻页断点清掉，第三轮回到正常新窗口（CursorAt 停在 NOW、不再翻旧页）。
func TestKeyLogPaginationCheckpointClearedWhenWindowExhausted(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	siteId := uploadOne(t, db, f, "req-ckpt")
	markCreated(t, db)

	const NOW = NOWConst
	f.mu.Lock()
	for i := 0; i < 2200; i++ {
		f.logs = append(f.logs, keyLogShape{ID: int64(i + 1), CreatedAt: NOW - int64(1000+i), Type: models.KeyLogConsume,
			ChannelID: 101, ModelName: "claude-opus-4-5", PromptTokens: 10, CompletionTokens: 5, Quota: 15, UseTime: 1})
	}
	f.mu.Unlock()

	sync := &KeyLogSync{Service: logSvc(db), nowf: func() int64 { return NOW }}
	noSiteGuardForEachRound(t, sync, 2)
	var cur models.KeyLogCursor
	if err := db.First(&cur, "site_id = ?", siteId).Error; err != nil {
		t.Fatalf("load cursor: %v", err)
	}
	if n := countLogs(t, db); n != 2200 || cur.BacklogFrom != 0 {
		t.Fatalf("R2 rows=%d backlog=%d, want 2200/0", n, cur.BacklogFrom)
	}
	if cur.NextPage != 0 || cur.PageStart != 0 || cur.PageEnd != 0 {
		t.Fatalf("R2 checkpoint = %d/%d/%d, want 0/0/0（窗口读完断点清零）",
			cur.PageStart, cur.PageEnd, cur.NextPage)
	}
	noSiteGuardForEachRound(t, sync, 1)
	db.First(&cur, "site_id = ?", siteId)
	if cur.CursorAt != NOW {
		t.Fatalf("R3 cursor_at = %d, want %d（追完不得回退旧窗）", cur.CursorAt, NOW)
	}
}

// 部分落盘失败：消费批成了就落住（inserted 记账），错误批失败整批舍弃并
// 上抛——游标不动，下一轮重叠窗重读，消费行被幂等主键去重、错误行补齐。
func TestKeyLogPartialFlushFailureKeepsConsumeRowsAndReplaysErrors(t *testing.T) {
	db := keysDB(t)
	sync := &KeyLogSync{Service: logSvc(db), nowf: func() int64 { return NOWConst }}
	ctx := context.Background()

	// 弄坏错误表：错误批 insert 必败（消费表不受牵连）
	if err := db.Migrator().DropTable(&models.KeyErrorLog{}); err != nil {
		t.Fatalf("drop error table: %v", err)
	}
	b := &logRowBatch{siteId: 1, keyOwner: map[int]int{11: 7}, fails: &rowFailures{}}
	fillBatch(t, b)
	if err := sync.batchFlush(ctx, b); err == nil {
		t.Fatal("flush with broken error table = nil, want error")
	}
	if b.inserted != 1 {
		t.Fatalf("inserted = %d, want 1（消费行先落住）", b.inserted)
	}
	if n := countLogs(t, db); n != 1 {
		t.Fatalf("consume rows = %d, want 1", n)
	}

	// 补偿重放（游标没动 → 下一轮同窗重读）：两桶重新进缓冲，消费行幂等
	// 去重不重复，错误行补齐
	if err := db.AutoMigrate(&models.KeyErrorLog{}); err != nil {
		t.Fatalf("restore error table: %v", err)
	}
	b2 := &logRowBatch{siteId: 1, keyOwner: map[int]int{11: 7}, fails: &rowFailures{}}
	fillBatch(t, b2)
	if err := sync.batchFlush(ctx, b2); err != nil {
		t.Fatalf("replay flush: %v", err)
	}
	if b2.inserted != 1 {
		t.Fatalf("replay inserted = %d, want 1（消费行去重不计，错误行补 1）", b2.inserted)
	}
	if n := countLogs(t, db); n != 1 {
		t.Fatalf("consume rows after replay = %d, want 1（幂等去重）", n)
	}
	var errs []models.KeyErrorLog
	if err := db.Find(&errs).Error; err != nil {
		t.Fatalf("load errors: %v", err)
	}
	if len(errs) != 1 || errs[0].LogId != 9 {
		t.Fatalf("error rows = %+v, want log_id 9 补齐", errs)
	}
}

// fillBatch 给攒批缓冲装一对标准行：消费 1 行（log_id 1）+ 错误 1 行（log_id 9）。
func fillBatch(t *testing.T, b *logRowBatch) {
	t.Helper()
	owner := keyLogOwner{supplyKeyId: 11, channelRowId: 1}
	b.consume = append(b.consume, ownedLogRow{row: newapi.LogRow{
		ID: 1, CreatedAt: NOWConst - 100, Type: models.KeyLogConsume, ChannelID: 101,
		ModelName: "claude-opus-4-5", PromptTokens: 10, CompletionTokens: 5, Quota: 15, UseTime: 1,
	}, owner: owner})
	b.errors = append(b.errors, ownedLogRow{row: newapi.LogRow{
		ID: 9, CreatedAt: NOWConst - 100, Type: models.KeyLogError, ChannelID: 101,
		ModelName: "claude-opus-4-5", Content: "upstream 401", UseTime: 1,
	}, owner: owner})
}

// 游标围栏：持有租约时游标照常推进；租约被别的实例接管后，旧持有者的
// 游标回写必须被 EXISTS 围栏拦下——进度不归丢了租约的轮管。
func TestKeyLogRecordCursorFencedByLease(t *testing.T) {
	db := keysDB(t)
	if err := db.AutoMigrate(&syncinfra.WorkerLease{}); err != nil {
		t.Fatalf("migrate lease: %v", err)
	}
	const NOW = NOWConst
	if err := db.Create(&models.KeyLogCursor{SiteId: 1, CursorAt: 100, LastRunAt: NOW - 60}).Error; err != nil {
		t.Fatalf("seed cursor: %v", err)
	}
	l := syncinfra.NewLease(db, "t:fence:keylogs", syncinfra.LeaseSlotKeyLog)
	sync := &KeyLogSync{Service: logSvc(db), nowf: func() int64 { return NOW }, lease: l}
	ctx := context.Background()

	if !l.Acquire(NOW) {
		t.Fatal("acquire = false")
	}
	sync.recordCursor(ctx, 1, 200, 0, 5, "", NOW)
	var cur models.KeyLogCursor
	if err := db.First(&cur, "site_id = ?", 1).Error; err != nil {
		t.Fatalf("load cursor: %v", err)
	}
	if cur.CursorAt != 200 {
		t.Fatalf("cursor_at = %d, want 200（持租约正常推进）", cur.CursorAt)
	}

	// 第三方接管（过期 + 换主）：旧持有者的游标回写被围栏拦下
	if err := db.Model(&syncinfra.WorkerLease{}).Where("id = ?", syncinfra.LeaseSlotKeyLog).
		Updates(map[string]interface{}{"holder": "intruder", "held_until": NOW + 120}).Error; err != nil {
		t.Fatalf("steal lease: %v", err)
	}
	sync.recordCursor(ctx, 1, 300, 0, 5, "", NOW)
	db.First(&cur, "site_id = ?", 1)
	if cur.CursorAt != 200 {
		t.Fatalf("cursor_at = %d, want 200（丢租约的旧持有者推进不了进度）", cur.CursorAt)
	}
}

// 停同步水位：无存活渠道 → 到点且游标过顶落 stopped_at 荒痕并停抄；
// 渠道恢复存活 → 两枚水位标记一起清掉，同步照常恢复。
func TestKeyLogStopWatermarkStampAndResume(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	siteId := uploadOne(t, db, f, "req-stop")
	// 只上传、不建成：站点上没有可产出日志的存活渠道
	const NOW = NOWConst
	if err := db.Create(&models.KeyLogCursor{SiteId: int64(siteId), CursorAt: NOW,
		StopAfter: NOW - 1, LastRunAt: NOW - 60}).Error; err != nil {
		t.Fatalf("seed cursor: %v", err)
	}

	sync := &KeyLogSync{Service: logSvc(db), nowf: func() int64 { return NOW }}
	var site models.Site
	if err := db.Where("id = ?", siteId).Take(&site).Error; err != nil {
		t.Fatalf("load site: %v", err)
	}
	resetSiteGuard()
	sync.SyncSite(context.Background(), &site, NOW)
	var cur models.KeyLogCursor
	if err := db.First(&cur, "site_id = ?", siteId).Error; err != nil {
		t.Fatalf("load cursor: %v", err)
	}
	if cur.StoppedAt != NOW {
		t.Fatalf("stopped_at = %d, want %d（到点落荒痕）", cur.StoppedAt, NOW)
	}

	// 渠道建成（存活）→ 恢复同步，水位标记清掉
	markCreated(t, db)
	resetSiteGuard()
	sync.SyncSite(context.Background(), &site, NOW)
	db.First(&cur, "site_id = ?", siteId)
	if cur.StopAfter != 0 || cur.StoppedAt != 0 {
		t.Fatalf("watermarks after resume = %d/%d, want 0/0（恢复同步清痕）", cur.StopAfter, cur.StoppedAt)
	}
}

// prune 保留期边界：严格 < 截点——恰在边界上的行不删，过界的删。
func TestKeyLogPruneKeepsRetentionBoundary(t *testing.T) {
	db := keysDB(t)
	sync := &KeyLogSync{Service: logSvc(db), nowf: func() int64 { return NOWConst }}
	const NOW = NOWConst
	cutoff := NOW - models.KeyLogRetentionSec
	rows := []models.KeyRequestLog{
		{SiteId: 1, LogId: 1, CreatedAt: cutoff - 10, IngestedAt: cutoff - 10}, // 过界：删
		{SiteId: 1, LogId: 2, CreatedAt: cutoff, IngestedAt: cutoff},           // 恰在边界：留
		{SiteId: 1, LogId: 3, CreatedAt: cutoff + 10, IngestedAt: cutoff + 10}, // 新鲜：留
	}
	for i := range rows {
		if err := db.Create(&rows[i]).Error; err != nil {
			t.Fatalf("seed log %d: %v", rows[i].LogId, err)
		}
	}
	if err := db.Create(&models.KeyErrorLog{SiteId: 1, LogId: 9, CreatedAt: cutoff - 10, IngestedAt: cutoff - 10}).Error; err != nil {
		t.Fatalf("seed error log: %v", err)
	}

	sync.prune(context.Background(), NOW)
	var logs []models.KeyRequestLog
	if err := db.Order("log_id ASC").Find(&logs).Error; err != nil {
		t.Fatalf("load logs: %v", err)
	}
	if len(logs) != 2 || logs[0].LogId != 2 || logs[1].LogId != 3 {
		t.Fatalf("logs after prune = %+v, want 保留边界行 2/3", logs)
	}
	var errs int64
	db.Model(&models.KeyErrorLog{}).Count(&errs)
	if errs != 0 {
		t.Fatalf("error logs after prune = %d, want 0（过界错误行同窗清）", errs)
	}
}
