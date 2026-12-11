package service

// key_logs_audit_test.go —— 日志同步的数据完整性防线（结算金额的上游：
// 明细表少一行/多一行，每天的账就错一天）：
//
//   - 欠账追账期间新数据不断档：追旧段的轮次顺带抄新窗口（pullNewWhile
//     Backlog），新行不等欠账清完就入库；多轮追完总量精确等于种子量——
//     不丢（欠账期间的新行）也不重（幂等键去重）；
//   - 保留期清理只删 30 天外：29 天的行还在（重算窗的账还查得到明细）；
//   - 常量关系钉死：日志保留期 > 结算补账窗（重算窗内的日子明细永远在）、
//     首出延迟 > 同步重叠窗（闸门等得起收尾）——谁改常量改出倒挂当场红。

import (
	"context"
	"testing"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/dto"
)

// 欠账追账期间新数据照抄：1200 行立欠账后冒出 5 行新数据——追账轮（第 2
// 轮）里新行先入库（pullNewWhileBacklog，最多 2 页），欠账还没清完它们已
// 在账上；再一轮追完，总行数精确 = 1200 + 5（不丢不重）。
func TestKeyLogSyncBacklogAlsoIngestsNewRows(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	typeCode(t, db, "anthropic", 14)
	seedModelList(t, db, "anthropic", "claude-opus-4-5")
	enabledSiteWithRule(t, db, f.URL, "vip", 1, nil)

	if _, err := keysSvc(db).Create(context.Background(), 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeSingle, Key: "sk-a", RequestID: "req-audit",
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}
	markCreated(t, db)

	const NOW = int64(1_800_000_000)
	// 1200 行有归属（新在前，跨 [NOW-2199, NOW-1000]）
	f.mu.Lock()
	for i := 0; i < 1200; i++ {
		f.logs = append(f.logs, keyLogShape{ID: int64(i + 1), CreatedAt: NOW - 1000 - int64(i),
			Type: models.KeyLogConsume, ChannelID: 101, ModelName: "claude-opus-4-5",
			PromptTokens: 10, CompletionTokens: 5, Quota: 15, UseTime: 1})
	}
	f.mu.Unlock()

	sync := &KeyLogSync{Service: logSvc(db), nowf: func() int64 { return NOW }}

	// 第 1 轮：无导出流回退分页，5 页 × 100 = 500 行（最新），立欠账
	resetSiteGuard()
	sync.Round(context.Background())
	var rows int64
	db.Model(&models.KeyRequestLog{}).Count(&rows)
	if rows != 500 {
		t.Fatalf("round1 rows = %d, want 500", rows)
	}
	var cur models.KeyLogCursor
	db.First(&cur, "site_id = ?", 1)
	if cur.BacklogFrom == 0 {
		t.Fatalf("round1 backlog = 0, want low watermark set")
	}

	// 欠账期间冒新数据：5 行（比第 1 轮最新还新）
	f.mu.Lock()
	for i := 0; i < 5; i++ {
		f.logs = append(f.logs, keyLogShape{ID: int64(2001 + i), CreatedAt: NOW - 50 - int64(i),
			Type: models.KeyLogConsume, ChannelID: 101, ModelName: "claude-opus-4-5",
			PromptTokens: 1, CompletionTokens: 1, Quota: 2, UseTime: 1})
	}
	f.mu.Unlock()

	// 第 2 轮（追账轮）：新行先入库——不等欠账清完
	resetSiteGuard()
	sync.Round(context.Background())
	db.Model(&models.KeyRequestLog{}).Count(&rows)
	var fresh int64
	db.Model(&models.KeyRequestLog{}).Where("log_id >= 2001").Count(&fresh)
	if fresh != 5 {
		t.Fatalf("fresh rows during backlog = %d, want 5（追账期间新数据断档=丢数）", fresh)
	}
	// 欠账未清完（1200 - 500 - 495 = 205 旧行还在追）。第 2 轮优先续翻第 1
	// 轮留下的页检查点（NextPage=6，同一窗口第 6~10 页 = i 495..994：5 行重
	// 叠去重 + 495 新行）；已入库 = 500 旧 + 5 新 + 495 追账
	if rows != 1000 {
		t.Fatalf("round2 rows = %d, want 1000（500 旧 + 5 新 + 495 续翻）", rows)
	}
	db.First(&cur, "site_id = ?", 1)
	if cur.BacklogFrom == 0 {
		t.Fatalf("round2 backlog cleared early: %+v", cur)
	}

	// 第 3 轮：追完欠账——总量精确 1205，不丢不重
	resetSiteGuard()
	sync.Round(context.Background())
	db.Model(&models.KeyRequestLog{}).Count(&rows)
	db.First(&cur, "site_id = ?", 1)
	if rows != 1205 || cur.BacklogFrom != 0 || cur.CursorAt != NOW {
		t.Fatalf("round3 rows = %d cursor = %+v, want 1205 / backlog 0 / at NOW（不丢不重）", rows, cur)
	}
}

// 保留期清理只删 30 天外：29 天前的行还在（重算窗的明细下钻查得到），
// 31 天前的行删掉。结算的补账窗（7 天）远在保留期内——常量关系一并钉死。
func TestKeyLogSyncPruneKeepsSettlementWindow(t *testing.T) {
	db := keysDB(t)
	const NOW = int64(1_800_000_000)
	sync := &KeyLogSync{Service: logSvc(db), nowf: func() int64 { return NOW }}

	day := int64(86400)
	keep := models.KeyRequestLog{SiteId: 1, LogId: 1, CreatedAt: NOW - 29*day, SupplyKeyId: 1}
	gone := models.KeyRequestLog{SiteId: 1, LogId: 2, CreatedAt: NOW - 31*day, SupplyKeyId: 1}
	for _, row := range []models.KeyRequestLog{keep, gone} {
		if err := db.Create(&row).Error; err != nil {
			t.Fatalf("seed log %d: %v", row.LogId, err)
		}
	}
	sync.prune(context.Background(), NOW)
	var rows int64
	db.Model(&models.KeyRequestLog{}).Count(&rows)
	if rows != 1 {
		t.Fatalf("rows after prune = %d, want 1（29 天保留、31 天删除）", rows)
	}

	// 常量关系：谁改常量改出倒挂（保留期吞掉重算窗/补账窗、首出延迟盖不住
	// 同步重叠窗）当场红——这些不等式是「账单数据永远查得到明细」的地基。
	if models.KeyLogRetentionSec <= int64(models.SettlementBackfillDays)*day {
		t.Fatalf("log retention %ds must outlive the %dd backfill window", models.KeyLogRetentionSec, models.SettlementBackfillDays)
	}
	if models.SettlementRecomputeDays > models.SettlementBackfillDays {
		t.Fatalf("recompute window %dd exceeds backfill window %dd", models.SettlementRecomputeDays, models.SettlementBackfillDays)
	}
	if models.SettlementDelaySec <= models.KeyLogOverlapSec {
		t.Fatalf("first-issue delay %ds must cover the %ds sync overlap", models.SettlementDelaySec, models.KeyLogOverlapSec)
	}
	if models.KeyLogRoundEverySec >= models.SettlementDelaySec {
		t.Fatalf("sync round %ds is slower than the first-issue delay %ds", models.KeyLogRoundEverySec, models.SettlementDelaySec)
	}
}
