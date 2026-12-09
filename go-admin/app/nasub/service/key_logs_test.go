package service

import (
	"context"
	"strings"
	"testing"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/dto"
)

// markCreated 把全部子表行拨到已建成（站点渠道 id 从 101 起）——日志同步
// 的归属映射就建立在这些行上。
func markCreated(t *testing.T, db *gorm.DB) {
	t.Helper()
	var subs []models.SupplyKeyChannel
	if err := db.Order("id ASC").Find(&subs).Error; err != nil {
		t.Fatalf("load subs: %v", err)
	}
	if len(subs) == 0 {
		t.Fatalf("no sub rows to mark")
	}
	for i := range subs {
		if err := db.Model(&models.SupplyKeyChannel{}).Where("id = ?", subs[i].Id).
			Updates(map[string]interface{}{"state": models.SupplyKeyChannelCreated, "newapi_channel_id": 101 + i}).Error; err != nil {
			t.Fatalf("mark created: %v", err)
		}
	}
}

// 日志同步：增量抄取、归属过滤、幂等去重、游标推进、无归属不落库、保留期。
func TestKeyLogSyncRound(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	typeCode(t, db, "anthropic", 14)
	seedModelList(t, db, "anthropic", "claude-opus-4-5")
	enabledSiteWithRule(t, db, f.URL, "vip", 1, nil)

	if _, err := keysSvc(db).Create(context.Background(), 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Mode: models.SupplyKeyModeBatch,
		Key: "sk-a\nsk-b\nsk-c", RequestID: "req-log",
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}
	markCreated(t, db)

	const NOW = int64(1_800_000_000)
	f.mu.Lock()
	f.logs = []keyLogShape{
		{ID: 1, CreatedAt: NOW - 60, Type: models.KeyLogConsume, ChannelID: 101,
			ModelName: "claude-opus-4-5", PromptTokens: 100, CompletionTokens: 50, Quota: 500, UseTime: 2},
		{ID: 2, CreatedAt: NOW - 90, Type: models.KeyLogConsume, ChannelID: 999,
			ModelName: "claude-opus-4-5", PromptTokens: 9, CompletionTokens: 9, Quota: 9, UseTime: 1},
		{ID: 3, CreatedAt: NOW - 120, Type: 5, ChannelID: 102,
			ModelName: "claude-opus-4-5", PromptTokens: 7, CompletionTokens: 7, Quota: 7, UseTime: 1},
		{ID: 4, CreatedAt: NOW - 150, Type: models.KeyLogConsume, ChannelID: 102,
			ModelName: "glm-4", PromptTokens: 30, CompletionTokens: 20, Quota: 80, UseTime: 3},
	}
	f.mu.Unlock()

	resetSiteGuard() // 冻结时钟下清最小间隔
	resetSiteGuard() // 冻结时钟下清最小间隔
	sync := &KeyLogSync{Service: logSvc(db), nowf: func() int64 { return NOW }}
	if n := sync.Round(context.Background()); n != 1 {
		t.Fatalf("round sites = %d, want 1", n)
	}

	// 只落有归属的消费日志：101、102 的两行；999（无归属）与 type=5 被丢
	var logs []models.KeyRequestLog
	if err := db.Order("log_id ASC").Find(&logs).Error; err != nil {
		t.Fatalf("load logs: %v", err)
	}
	if len(logs) != 2 {
		t.Fatalf("logs = %d, want 2", len(logs))
	}
	if logs[0].LogId != 1 || logs[0].SupplyKeyId <= 0 || logs[0].OwnerUserId != 7 ||
		logs[0].ModelName != "claude-opus-4-5" || logs[0].Quota != 500 {
		t.Fatalf("log 1 = %+v", logs[0])
	}
	if logs[1].LogId != 4 || logs[1].NewapiChannelId != 102 {
		t.Fatalf("log 4 = %+v", logs[1])
	}
	// 游标推进到窗口顶
	var cur models.KeyLogCursor
	if err := db.First(&cur, "site_id = ?", 1).Error; err != nil {
		t.Fatalf("load cursor: %v", err)
	}
	if cur.CursorAt != NOW || cur.LastRows != 2 || cur.LastError != "" {
		t.Fatalf("cursor = %+v", cur)
	}

	// 第二轮（窗口带重叠重读同样的行）：幂等主键去重，不重复入库
	resetSiteGuard()
	if n := sync.Round(context.Background()); n != 1 {
		t.Fatalf("round 2 sites = %d", n)
	}
	var n2 int64
	db.Model(&models.KeyRequestLog{}).Count(&n2)
	if n2 != 2 {
		t.Fatalf("logs after overlap = %d, want 2（幂等去重）", n2)
	}
	db.First(&cur, "site_id = ?", 1)
	if cur.LastRows != 0 {
		t.Fatalf("second round rows = %d, want 0（全是重复）", cur.LastRows)
	}

	// 无 id 的行：负 content 哈希顶替幂等键，照常入库
	f.mu.Lock()
	f.logs = append(f.logs, keyLogShape{ID: 0, CreatedAt: NOW - 30, Type: models.KeyLogConsume,
		ChannelID: 103, ModelName: "glm-4", PromptTokens: 5, CompletionTokens: 6, Quota: 60, UseTime: 1})
	f.mu.Unlock()
	resetSiteGuard()
	sync.Round(context.Background())
	logs = nil
	db.Where("log_id < 0").Find(&logs)
	if len(logs) != 1 || logs[0].SupplyKeyId <= 0 {
		t.Fatalf("id-less row = %+v, want one negative-key row", logs)
	}
}

// 翻页积压：窗口行数超过单轮页数时立欠账（BacklogFrom 低水位），下一轮
// 先追旧段——新数据不断档，旧欠账按轮消化，追完清零。
func TestKeyLogSyncBacklog(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	typeCode(t, db, "anthropic", 14)
	seedModelList(t, db, "anthropic", "claude-opus-4-5")
	enabledSiteWithRule(t, db, f.URL, "vip", 1, nil)

	if _, err := keysSvc(db).Create(context.Background(), 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Mode: models.SupplyKeyModeSingle, Key: "sk-a", RequestID: "req-backlog",
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}
	markCreated(t, db)

	const NOW = int64(1_800_000_000)
	// 700 行有归属（channel 101，新在前）+ 100 行无归属噪音（更旧，第一轮
	// 的 5 页够不到）：第一轮 5 页 × 100 只抄到最新 500 行，立欠账
	f.mu.Lock()
	for i := 0; i < 700; i++ {
		f.logs = append(f.logs, keyLogShape{ID: int64(i + 1), CreatedAt: NOW - int64(1000+i), Type: models.KeyLogConsume,
			ChannelID: 101, ModelName: "claude-opus-4-5", PromptTokens: 10, CompletionTokens: 5, Quota: 15, UseTime: 1})
	}
	for i := 0; i < 100; i++ {
		f.logs = append(f.logs, keyLogShape{ID: int64(5000 + i), CreatedAt: NOW - int64(5000+i), Type: models.KeyLogConsume,
			ChannelID: 999, ModelName: "x", PromptTokens: 1, CompletionTokens: 1, Quota: 1, UseTime: 1})
	}
	f.mu.Unlock()

	resetSiteGuard() // 冻结时钟下清最小间隔
	sync := &KeyLogSync{Service: logSvc(db), nowf: func() int64 { return NOW }}
	sync.Round(context.Background())

	var cur models.KeyLogCursor
	db.First(&cur, "site_id = ?", 1)
	var rows int64
	db.Model(&models.KeyRequestLog{}).Count(&rows)
	// 第一轮：最新 500 行入库；新数据上界照常推进（新数据不断档），旧段
	// 立欠账（低水位 = 第 5 页最早行 = NOW-1499）
	if rows != 500 {
		t.Fatalf("first round rows = %d, want 500", rows)
	}
	if cur.CursorAt != NOW || cur.BacklogFrom != NOW-1499 {
		t.Fatalf("first round cursor = at %d backlog %d, want NOW / NOW-1499", cur.CursorAt, cur.BacklogFrom)
	}

	// 第二轮追账：窗口 [欠账−重叠, 欠账]——余下 200 行入库（含 1 行重叠去
	// 重），追完欠账清零；全程 700 行齐
	resetSiteGuard()
	sync.Round(context.Background())
	db.Model(&models.KeyRequestLog{}).Count(&rows)
	db.First(&cur, "site_id = ?", 1)
	if rows != 700 || cur.BacklogFrom != 0 || cur.CursorAt != NOW {
		t.Fatalf("after catch-up rows = %d backlog = %d cursor = %d, want 700 / 0 / NOW",
			rows, cur.BacklogFrom, cur.CursorAt)
	}
}

// 查询：KeyLogs 只回自己的提交，最新在前，模型名可过滤。
func TestKeyLogsQuery(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	typeCode(t, db, "anthropic", 14)
	seedModelList(t, db, "anthropic", "claude-opus-4-5", "glm-4")
	enabledSiteWithRule(t, db, f.URL, "vip", 1, nil)

	if _, err := keysSvc(db).Create(context.Background(), 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Mode: models.SupplyKeyModeBatch,
		Key: "sk-a\nsk-b", RequestID: "req-q", Label: "查询批次",
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}
	markCreated(t, db)

	const NOW = int64(1_800_000_000)
	// 直接入库两条日志（跳过同步面，查询面单测）
	var subs []models.SupplyKeyChannel
	db.Order("id ASC").Find(&subs)
	rows := []models.KeyRequestLog{
		{SiteId: 1, LogId: 11, CreatedAt: NOW - 100, SupplyKeyId: subs[0].SupplyKeyId,
			ChannelRowId: subs[0].Id, NewapiChannelId: 101, OwnerUserId: 7,
			ModelName: "claude-opus-4-5", PromptTokens: 100, CompletionTokens: 50, Quota: 500, UseTime: 2},
		{SiteId: 1, LogId: 12, CreatedAt: NOW - 200, SupplyKeyId: subs[1].SupplyKeyId,
			ChannelRowId: subs[1].Id, NewapiChannelId: 102, OwnerUserId: 7,
			ModelName: "glm-4", PromptTokens: 20, CompletionTokens: 10, Quota: 60, UseTime: 1},
	}
	for i := range rows {
		if err := db.Create(&rows[i]).Error; err != nil {
			t.Fatalf("seed log: %v", err)
		}
	}

	s := keysSvc(db)
	list := make([]dto.SupplyKeyLogItem, 0)
	var count int64
	req := dto.SupplyKeyLogGetReq{SubmitId: "req-q"}
	if err := s.KeyLogs(context.Background(), 7, req, &list, &count); err != nil {
		t.Fatalf("query: %v", err)
	}
	if count != 2 || len(list) != 2 {
		t.Fatalf("count=%d len=%d, want 2", count, len(list))
	}
	if list[0].ModelName != "claude-opus-4-5" || list[0].SiteName == "" || list[0].CreatedAt != NOW-100 {
		t.Fatalf("newest first broken: %+v", list[0])
	}

	// 模型名过滤
	req.ModelName = "glm-4"
	list = make([]dto.SupplyKeyLogItem, 0)
	if err := s.KeyLogs(context.Background(), 7, req, &list, &count); err != nil {
		t.Fatalf("query by model: %v", err)
	}
	if count != 1 || list[0].ModelName != "glm-4" {
		t.Fatalf("model filter = %d rows, want glm-4 only", count)
	}

	// 归属：别人的提交查不到
	if err := s.KeyLogs(context.Background(), 8, dto.SupplyKeyLogGetReq{SubmitId: "req-q"}, &list, &count); err == nil ||
		!strings.Contains(err.Error(), "提交不存在") {
		t.Fatalf("foreign submit: err = %v", err)
	}
}

// streamSeed 起一台「有建成渠道」的最小环境，回同步器与它所用的库。
func streamSeed(t *testing.T, f *fakeChannelSite, keys, requestID string) (*KeyLogSync, *gorm.DB) {
	t.Helper()
	db := keysDB(t)
	typeCode(t, db, "anthropic", 14)
	seedModelList(t, db, "anthropic", "claude-opus-4-5")
	enabledSiteWithRule(t, db, f.URL, "vip", 1, nil)
	if _, err := keysSvc(db).Create(context.Background(), 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Mode: models.SupplyKeyModeBatch, Key: keys, RequestID: requestID,
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}
	markCreated(t, db)
	sync := &KeyLogSync{Service: logSvc(db), nowf: func() int64 { return NOWConst }}
	return sync, db
}

// NOWConst 是日志同步测试共用的冻结时钟。
const NOWConst = int64(1_800_000_000)

// countLogs 统计明细行数。
func countLogs(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Model(&models.KeyRequestLog{}).Count(&n).Error; err != nil {
		t.Fatalf("count logs: %v", err)
	}
	return n
}

// 流式导出：按段切批抄完整窗口——一轮游标推到窗口顶，重叠轮幂等去重。
func TestKeyLogSyncStreamWindow(t *testing.T) {
	f := newFakeChannelSite(t)
	f.exportStream = true
	sync, db := streamSeed(t, f, "sk-a\nsk-b\nsk-c", "req-stream")

	const NOW = NOWConst
	f.mu.Lock()
	f.logs = []keyLogShape{
		{ID: 1, CreatedAt: NOW - 86000, Type: models.KeyLogConsume, ChannelID: 101,
			ModelName: "claude-opus-4-5", PromptTokens: 100, CompletionTokens: 50, Quota: 500, UseTime: 2},
		{ID: 2, CreatedAt: NOW - 3600, Type: models.KeyLogConsume, ChannelID: 101,
			ModelName: "claude-opus-4-5", PromptTokens: 10, CompletionTokens: 5, Quota: 50, UseTime: 1},
		{ID: 3, CreatedAt: NOW - 60, Type: models.KeyLogConsume, ChannelID: 102,
			ModelName: "claude-opus-4-5", PromptTokens: 30, CompletionTokens: 20, Quota: 80, UseTime: 3},
	}
	f.mu.Unlock()

	resetSiteGuard()
	if n := sync.Round(context.Background()); n != 1 {
		t.Fatalf("round sites = %d, want 1", n)
	}
	if f.exportHits == 0 {
		t.Fatalf("export stream never called")
	}
	if n := countLogs(t, db); n != 3 {
		t.Fatalf("logs = %d, want 3", n)
	}
	var cur models.KeyLogCursor
	db.First(&cur, "site_id = ?", 1)
	if cur.CursorAt != NOW || cur.BacklogFrom != 0 || cur.LastRows != 3 || cur.LastError != "" {
		t.Fatalf("cursor = %+v", cur)
	}

	// 第二轮（段边界带重叠重读）：全是重复，不重复入库
	resetSiteGuard()
	sync.Round(context.Background())
	if n := countLogs(t, db); n != 3 {
		t.Fatalf("logs after overlap = %d, want 3（幂等去重）", n)
	}
	db.First(&cur, "site_id = ?", 1)
	if cur.LastRows != 0 {
		t.Fatalf("second round rows = %d, want 0（全是重复）", cur.LastRows)
	}
}

// 流式中途 500：已抄段不白抄——游标压到已完成段边界、错误落账本；下一
// 轮从游标−重叠续抄收齐全量。
func TestKeyLogSyncStreamFailKeepsProgress(t *testing.T) {
	f := newFakeChannelSite(t)
	f.exportStream = true
	f.exportFailAt = 2 // 第 2 次导出请求回 500：第一段成了，第二段断
	sync, db := streamSeed(t, f, "sk-a\nsk-b\nsk-c", "req-fail")

	const NOW = NOWConst
	START := NOW - models.KeyLogBackfillSec - models.KeyLogOverlapSec // 首轮窗口底
	CHUNK1 := START + models.KeyLogStreamChunkSec                     // 第一段边界
	f.mu.Lock()
	f.logs = []keyLogShape{
		{ID: 1, CreatedAt: START + 100, Type: models.KeyLogConsume, ChannelID: 101,
			ModelName: "claude-opus-4-5", PromptTokens: 100, CompletionTokens: 50, Quota: 500, UseTime: 2},
		{ID: 2, CreatedAt: START + 200, Type: models.KeyLogConsume, ChannelID: 101,
			ModelName: "claude-opus-4-5", PromptTokens: 10, CompletionTokens: 5, Quota: 50, UseTime: 1},
		{ID: 3, CreatedAt: NOW - 100, Type: models.KeyLogConsume, ChannelID: 102,
			ModelName: "claude-opus-4-5", PromptTokens: 30, CompletionTokens: 20, Quota: 80, UseTime: 3},
		{ID: 4, CreatedAt: NOW - 90, Type: models.KeyLogConsume, ChannelID: 103,
			ModelName: "claude-opus-4-5", PromptTokens: 30, CompletionTokens: 20, Quota: 80, UseTime: 3},
	}
	f.mu.Unlock()

	resetSiteGuard()
	sync.Round(context.Background())
	// 第一段抄到 2 行；第二段 500：进度落游标（段边界），欠账不掺和
	if n := countLogs(t, db); n != 2 {
		t.Fatalf("round1 logs = %d, want 2", n)
	}
	var cur models.KeyLogCursor
	db.First(&cur, "site_id = ?", 1)
	if cur.CursorAt != CHUNK1 || cur.BacklogFrom != 0 || cur.LastError == "" {
		t.Fatalf("round1 cursor = %+v, want at=%d backlog=0 with error", cur, CHUNK1)
	}

	// 第二轮：从游标−重叠续抄，收齐全量、清掉错误
	resetSiteGuard()
	sync.Round(context.Background())
	if n := countLogs(t, db); n != 4 {
		t.Fatalf("round2 logs = %d, want 4", n)
	}
	db.First(&cur, "site_id = ?", 1)
	if cur.CursorAt != NOW || cur.BacklogFrom != 0 || cur.LastError != "" {
		t.Fatalf("round2 cursor = %+v, want at=%d backlog=0 clean", cur, NOW)
	}
}

// 导出流答数与信封对不上（流被截）：不推游标，回退分页清单把窗口抄齐。
func TestKeyLogSyncStreamTruncatedFallsBack(t *testing.T) {
	f := newFakeChannelSite(t)
	f.exportStream = true
	f.exportTruncate = true // 行交半数、信封照报全数
	sync, db := streamSeed(t, f, "sk-a\nsk-b\nsk-c", "req-trunc")

	const NOW = NOWConst
	f.mu.Lock()
	for i := 0; i < 5; i++ {
		f.logs = append(f.logs, keyLogShape{ID: int64(i + 1), CreatedAt: NOW - 100 - int64(i), Type: models.KeyLogConsume,
			ChannelID: 101, ModelName: "claude-opus-4-5", PromptTokens: 10, CompletionTokens: 5, Quota: 15, UseTime: 1})
	}
	f.mu.Unlock()

	resetSiteGuard()
	sync.Round(context.Background())
	if f.exportHits == 0 {
		t.Fatalf("export stream never called")
	}
	// 截流被答数校验抓到，回退分页清单把窗口抄齐——一行不丢
	if n := countLogs(t, db); n != 5 {
		t.Fatalf("logs = %d, want 5（截流回退后收齐）", n)
	}
	var cur models.KeyLogCursor
	db.First(&cur, "site_id = ?", 1)
	if cur.CursorAt != NOW || cur.BacklogFrom != 0 || cur.LastError != "" {
		t.Fatalf("cursor = %+v", cur)
	}
}

// 裸数组老部署（无 items/total 信封）：total 未知时满页必须继续翻——
// 首满页就判「窗口读完」会把 100 行后的行永远丢在窗口里。
func TestKeyLogSyncBareListPageThrough(t *testing.T) {
	f := newFakeChannelSite(t)
	f.bareList = true
	sync, db := streamSeed(t, f, "sk-a\nsk-b\nsk-c", "req-bare")

	const NOW = NOWConst
	f.mu.Lock()
	for i := 0; i < 250; i++ { // 2.5 页：老代码在首满页就收口，只抄得到 100
		f.logs = append(f.logs, keyLogShape{ID: int64(i + 1), CreatedAt: NOW - 1000 - int64(i), Type: models.KeyLogConsume,
			ChannelID: 101, ModelName: "claude-opus-4-5", PromptTokens: 10, CompletionTokens: 5, Quota: 15, UseTime: 1})
	}
	f.mu.Unlock()

	resetSiteGuard()
	if n := sync.Round(context.Background()); n != 1 {
		t.Fatalf("round sites = %d", n)
	}
	if n := countLogs(t, db); n != 250 {
		t.Fatalf("logs = %d, want 250（裸数组满页要继续翻）", n)
	}
	var cur models.KeyLogCursor
	db.First(&cur, "site_id = ?", 1)
	if cur.CursorAt != NOW || cur.BacklogFrom != 0 || cur.LastRows != 250 {
		t.Fatalf("cursor = %+v", cur)
	}
}
