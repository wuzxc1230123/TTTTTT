package service

import (
	"context"
	"strings"
	"testing"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/dto"
	"go-admin/app/nasub/service/newapi"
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

func TestContentHashIncludesStableLogIdentityFields(t *testing.T) {
	base := newapi.LogRow{
		CreatedAt: 100, Type: models.KeyLogConsume, ChannelID: 7,
		ModelName: "model", TokenName: "token", Content: "ok",
		Quota: 20, PromptTokens: 2, CompletionTokens: 3, UseTime: 4,
	}
	baseHash := contentHash(&base)
	if baseHash >= 0 {
		t.Fatalf("content hash %d must remain outside positive remote IDs", baseHash)
	}
	variants := []newapi.LogRow{
		func() newapi.LogRow { v := base; v.ChannelID++; return v }(),
		func() newapi.LogRow { v := base; v.Type++; return v }(),
		func() newapi.LogRow { v := base; v.PromptTokens++; return v }(),
		func() newapi.LogRow { v := base; v.TokenName += "x"; return v }(),
		func() newapi.LogRow { v := base; v.IsStream = true; return v }(),
	}
	for i := range variants {
		if got := contentHash(&variants[i]); got == baseHash {
			t.Fatalf("stable field variant %d collided with base hash %d", i, got)
		}
	}
	if got := contentHash(&base); got != baseHash {
		t.Fatalf("same row hash changed: %d != %d", got, baseHash)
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
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeBatch,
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
			ModelName: "claude-opus-4-5", Quota: 7, UseTime: 1, Content: "upstream 401 with key sk-abcdef123456"},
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

	// 只落有归属的行：消费明细 101、102 两行；999（无归属）不落，type=5
	// 的行落错误表（同窗同Route），充值/管理类既不是用量也不是失败，丢弃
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
	// 错误表：type=5 的行带着归属与文案落库（成功率的分母）
	var errs []models.KeyErrorLog
	if err := db.Order("log_id ASC").Find(&errs).Error; err != nil {
		t.Fatalf("load error logs: %v", err)
	}
	if len(errs) != 1 {
		t.Fatalf("error logs = %d, want 1", len(errs))
	}
	if errs[0].LogId != 3 || errs[0].SupplyKeyId <= 0 || errs[0].OwnerUserId != 7 ||
		errs[0].NewapiChannelId != 102 || errs[0].Content == "" {
		t.Fatalf("error log 3 = %+v", errs[0])
	}
	// 游标推进到窗口顶（LastRows 含错误行）
	var cur models.KeyLogCursor
	if err := db.First(&cur, "site_id = ?", 1).Error; err != nil {
		t.Fatalf("load cursor: %v", err)
	}
	if cur.CursorAt != NOW || cur.LastRows != 3 || cur.LastError != "" {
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
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeSingle, Key: "sk-a", RequestID: "req-backlog",
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}
	markCreated(t, db)

	const NOW = int64(1_800_000_000)
	// 2200 行有归属（channel 101，新在前）+ 100 行无归属噪音（更旧）：第
	// 一轮 15 页 × 100 只抄到最新 1500 行，立欠账
	f.mu.Lock()
	for i := 0; i < 2200; i++ {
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
	// 第一轮：最新 1500 行入库；新数据上界照常推进（新数据不断档），旧段
	// 立欠账（低水位 = 第 15 页最早行 = NOW-2499）
	if rows != 1500 {
		t.Fatalf("first round rows = %d, want 1500", rows)
	}
	if cur.CursorAt != NOW || cur.BacklogFrom != NOW-2499 {
		t.Fatalf("first round cursor = at %d backlog %d, want NOW / NOW-2499", cur.CursorAt, cur.BacklogFrom)
	}

	// 第二轮追账：固定页窗续翻 15 页，写入另 700 行，欠账仍在；下一轮读
	// 完尾页并清零。噪音行只占分页空间，不进入归属表。
	resetSiteGuard()
	sync.Round(context.Background())
	db.Model(&models.KeyRequestLog{}).Count(&rows)
	db.First(&cur, "site_id = ?", 1)
	if rows != 2200 || cur.BacklogFrom != 0 || cur.CursorAt != NOW {
		t.Fatalf("after catch-up rows = %d backlog = %d cursor = %d, want 2200 / 0 / NOW",
			rows, cur.BacklogFrom, cur.CursorAt)
	}
}

func TestKeyLogSyncKeepsDisabledSiteChannelsRunning(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	typeCode(t, db, "anthropic", 14)
	seedModelList(t, db, "anthropic", "claude-opus-4-5")
	siteId := enabledSiteWithRule(t, db, f.URL, "vip", 1, nil)
	if _, err := keysSvc(db).Create(context.Background(), 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeSingle,
		Key: "sk-a", RequestID: "req-disabled-site-log",
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}
	markCreated(t, db)
	if err := db.Model(&models.Site{}).Where("id = ?", siteId).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	const now = int64(1_800_000_000)
	f.mu.Lock()
	f.logs = append(f.logs, keyLogShape{ID: 77, CreatedAt: now - 30, Type: models.KeyLogConsume,
		ChannelID: 101, ModelName: "claude-opus-4-5", Quota: 9})
	f.mu.Unlock()
	resetSiteGuard()
	(&KeyLogSync{Service: logSvc(db), nowf: func() int64 { return now }}).Round(context.Background())
	var count int64
	if err := db.Model(&models.KeyRequestLog{}).Where("site_id = ? AND log_id = ?", siteId, 77).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("disabled-site request logs = %d, want 1", count)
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
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeBatch,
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

// 渠道明细的新读数：Key 脱敏（首 4 + **** + 尾 4，明文永不回显）与成功率
// （消费/错误两表按站点渠道聚合，聚批渠道的行与同伴行同值）；主表行的
// 最后更新时间随子表行推进。
func TestKeyChannelsMaskedKeyAndSuccessRate(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	typeCode(t, db, "anthropic", 14)
	seedModelList(t, db, "anthropic", "claude-opus-4-5")
	enabledSiteWithRule(t, db, f.URL, "vip", 1, nil)

	ctx := context.Background()
	if _, err := keysSvc(db).Create(ctx, 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeBatch,
		Key: "sk-abcdefgh12345678\nsk-second-key-9999", RequestID: "req-mask",
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}
	// 两行各自建成（split=1 一行一个站点渠道：201 与 202）
	var subs []models.SupplyKeyChannel
	if err := db.Order("id ASC").Find(&subs).Error; err != nil {
		t.Fatalf("load subs: %v", err)
	}
	if len(subs) != 2 {
		t.Fatalf("subs = %d, want 2", len(subs))
	}
	for i := range subs {
		if err := db.Model(&models.SupplyKeyChannel{}).Where("id = ?", subs[i].Id).
			Updates(map[string]interface{}{"state": models.SupplyKeyChannelCreated, "newapi_channel_id": 201 + i}).Error; err != nil {
			t.Fatalf("mark created: %v", err)
		}
	}

	const NOW = NOWConst
	// 渠道 201：8 成功 2 失败 → 80%；渠道 202：零请求 → 无成功率可谈
	for i := int64(0); i < 8; i++ {
		if err := db.Create(&models.KeyRequestLog{SiteId: 1, LogId: 11 + i, CreatedAt: NOW - 100 - i,
			SupplyKeyId: subs[0].SupplyKeyId, ChannelRowId: subs[0].Id, NewapiChannelId: 201,
			OwnerUserId: 7, ModelName: "claude-opus-4-5", Quota: 10, UseTime: 1}).Error; err != nil {
			t.Fatalf("seed ok log: %v", err)
		}
	}
	for i := int64(0); i < 2; i++ {
		if err := db.Create(&models.KeyErrorLog{SiteId: 1, LogId: 101 + i, CreatedAt: NOW - 300 - i,
			SupplyKeyId: subs[0].SupplyKeyId, ChannelRowId: subs[0].Id, NewapiChannelId: 201,
			OwnerUserId: 7, ModelName: "claude-opus-4-5", Content: "upstream 401", UseTime: 1}).Error; err != nil {
			t.Fatalf("seed fail log: %v", err)
		}
	}

	s := keysSvc(db)
	channels := make([]dto.SupplyKeyChannelItem, 0)
	var count int64
	if err := s.KeyChannels(ctx, 7, dto.SupplyKeyChannelGetReq{SubmitId: "req-mask"}, &channels, &count); err != nil {
		t.Fatalf("channels: %v", err)
	}
	if count != 2 || len(channels) != 2 {
		t.Fatalf("count=%d len=%d, want 2", count, len(channels))
	}
	if channels[0].KeyMasked != "sk-a****5678" || channels[1].KeyMasked != "sk-s****9999" {
		t.Fatalf("masked = %q / %q", channels[0].KeyMasked, channels[1].KeyMasked)
	}
	if channels[0].ReqSuccess != 8 || channels[0].ReqFailed != 2 || channels[0].SuccessRate != 80 {
		t.Fatalf("rate row1 = %d/%d %v, want 8/2 80%%", channels[0].ReqSuccess, channels[0].ReqFailed, channels[0].SuccessRate)
	}
	if channels[1].ReqSuccess != 0 || channels[1].ReqFailed != 0 || channels[1].SuccessRate != 0 {
		t.Fatalf("rate row2 = %d/%d %v, want 0/0 0（无请求显示 —）", channels[1].ReqSuccess, channels[1].ReqFailed, channels[1].SuccessRate)
	}

	// 清单的最后更新时间：子表行一动就顶上来（≥提交时刻）
	list := make([]dto.SupplyKeyItem, 0)
	if err := s.List(ctx, 7, dto.SupplyKeyGetPageReq{}, &list, &count); err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 1 || list[0].UpdatedAt < list[0].CreatedAt {
		t.Fatalf("updatedAt = %d, want ≥ createdAt %d", list[0].UpdatedAt, list[0].CreatedAt)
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
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeBatch, Key: keys, RequestID: requestID,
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

// 整批落库失败时不能越过失败批推进游标；修复存储后重跑必须能从同一窗口
// 自动补齐，避免只记录 last_error 却把缺口永久留给人工发现。攒批后一
// 段一批：本段两行一批同落，失败按批粒度计数（2 行）。
func TestKeyLogSyncInsertFailureMarkedOnCursor(t *testing.T) {
	f := newFakeChannelSite(t)
	f.exportStream = true
	sync, db := streamSeed(t, f, "sk-a", "req-failmark")

	const NOW = NOWConst
	// 预置游标把窗口压到一个小时内（两段），测试不用陪着回看窗睡间隔
	if err := db.Create(&models.KeyLogCursor{SiteId: 1, CursorAt: NOW - 3600,
		BacklogFrom: 0, LastRunAt: NOW - 60}).Error; err != nil {
		t.Fatalf("seed cursor: %v", err)
	}
	f.mu.Lock()
	f.logs = []keyLogShape{
		{ID: 1, CreatedAt: NOW - 60, Type: models.KeyLogConsume, ChannelID: 101,
			ModelName: "claude-opus-4-5", PromptTokens: 10, CompletionTokens: 5, Quota: 15, UseTime: 1},
		{ID: 2, CreatedAt: NOW - 50, Type: models.KeyLogConsume, ChannelID: 101,
			ModelName: "claude-opus-4-5", PromptTokens: 20, CompletionTokens: 10, Quota: 30, UseTime: 2},
	}
	f.mu.Unlock()

	// 弄坏明细表：整批 insert 全数失败（窗口级读取一切正常）
	if err := db.Migrator().DropTable(&models.KeyRequestLog{}); err != nil {
		t.Fatalf("drop table: %v", err)
	}
	resetSiteGuard()
	sync.Round(context.Background())

	var cur models.KeyLogCursor
	if err := db.First(&cur, "site_id = ?", 1).Error; err != nil {
		t.Fatalf("cursor: %v", err)
	}
	// The preceding export chunk finished successfully, so its boundary may be
	// checkpointed; the failed chunk's rows remain strictly ahead of the cursor
	// and inside the next round's overlap window.
	if cur.CursorAt != NOW-models.KeyLogOverlapSec || cur.CursorAt >= NOW-60 || cur.BacklogFrom != 0 {
		t.Fatalf("cursor = %+v, want previous chunk boundary before failed rows near %d", cur, NOW-60)
	}
	if !strings.Contains(cur.LastError, "入库失败 2 行") {
		t.Fatalf("last_error = %q, want failed batch (2 rows) to stop this segment", cur.LastError)
	}
	if err := db.AutoMigrate(&models.KeyRequestLog{}); err != nil {
		t.Fatalf("restore log table: %v", err)
	}
	resetSiteGuard()
	sync.Round(context.Background())
	if count := countLogs(t, db); count != 2 {
		t.Fatalf("replayed logs = %d, want 2", count)
	}
	if err := db.First(&cur, "site_id = ?", 1).Error; err != nil {
		t.Fatalf("cursor after replay: %v", err)
	}
	if cur.CursorAt != NOW || cur.LastError != "" {
		t.Fatalf("cursor after replay = %+v, want at=%d with cleared error", cur, NOW)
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
