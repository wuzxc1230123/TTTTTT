package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	commonmodels "go-admin/common/models"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/dto"
)

// upload3 造「三把密钥 × 一条启用规则」的标准素材，返回站点 id。
func upload3(t *testing.T, db *gorm.DB, f *fakeChannelSite, split int) int {
	t.Helper()
	seedModelList(t, db, "anthropic", "claude-opus-4-5", "glm-4")
	// 明细是白名单：两行都启用 = 两个模型都可推
	siteId := enabledSiteWithRule(t, db, f.URL, "vip", split, []dto.SiteRuleModel{
		{Model: "claude-opus-4-5", Rate: 0.8, Enabled: true},
		{Model: "glm-4", Rate: 1, Enabled: true},
	})
	res, err := keysSvc(db).Create(context.Background(), 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5", "glm-4"}, Mode: models.SupplyKeyModeBatch,
		Key: "sk-a\nsk-b\nsk-c", RequestID: "req-push",
	})
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	if res.Tasks != 3 {
		t.Fatalf("tasks = %d, want 3", res.Tasks)
	}
	return siteId
}

// dueNow 把全部子表行拨回「立即到期」：重试退避把 next_attempt_at 推到未来，
// 测试里重跑 ProcessGroup 前用它跳过等待。
func dueNow(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := db.Model(&models.SupplyKeyChannel{}).Where("1=1").
		Updates(map[string]interface{}{"next_attempt_at": 0}).Error; err != nil {
		t.Fatalf("due now: %v", err)
	}
}

func loadSubs(t *testing.T, db *gorm.DB) []models.SupplyKeyChannel {
	t.Helper()
	var subs []models.SupplyKeyChannel
	if err := db.Order("id ASC").Find(&subs).Error; err != nil {
		t.Fatalf("load subs: %v", err)
	}
	return subs
}

// 分流按钥数攒批（每个规则独立计数、跨提交合并）：split=2 时一次提交 3 把
// → 只冲一块（sk-a,sk-b），第 3 把不足阈值攒着等（pending、不罚次数）；下
// 一次提交 1 把凑满 → 第二块（sk-c,sk-d，跨提交合并）。冻结的分组/模型/
// tag 按块首口径上站。
func TestKeyPushSweepAggregatesBySplit(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	_ = upload3(t, db, f, 2)

	resetSiteGuard()
	n := keyPushSvc(db).Sweep(context.Background())
	if n != 1 {
		t.Fatalf("sweep groups = %d, want 1", n)
	}
	creates, _ := f.snapshot()
	if len(creates) != 1 {
		t.Fatalf("creates = %d, want 1（凑满 2 把冲一块，第 3 把攒着等）", len(creates))
	}
	first := creates[0]
	if first.Mode != "multi_to_single" || first.MultiKeyMode != "random" || first.Channel.Key != "sk-a\nsk-b" {
		t.Fatalf("first chunk = mode %s mkm %s key %q", first.Mode, first.MultiKeyMode, first.Channel.Key)
	}
	if first.Channel.Type != 14 || first.Channel.Group != "vip" || first.Channel.Status != 1 ||
		first.Channel.Tag == "" || first.Channel.Name == "" || first.Channel.Remark == "" {
		t.Fatalf("first chunk channel = %+v", first.Channel)
	}
	// 模型 = 明细启用行 ∩ 目录：opus 与 glm 都在明细启用行里
	if first.Channel.Models != "claude-opus-4-5,glm-4" {
		t.Fatalf("first chunk models = %q, want rule-enabled lines", first.Channel.Models)
	}
	// 块内两行共享块首行的推送名与站点渠道 id；第 3 把留在 pending 攒着等
	subs := loadSubs(t, db)
	if subs[0].State != models.SupplyKeyChannelCreated || subs[1].State != models.SupplyKeyChannelCreated {
		t.Fatalf("chunk rows = %s/%s, want created", subs[0].State, subs[1].State)
	}
	if subs[0].NewapiChannelId == nil || *subs[0].NewapiChannelId != *subs[1].NewapiChannelId ||
		subs[0].ChannelName != subs[1].ChannelName {
		t.Fatalf("chunk rows diverge: %+v vs %+v", subs[0], subs[1])
	}
	if subs[2].State != models.SupplyKeyChannelPending || subs[2].Attempts != 0 || subs[2].LastError != "" {
		t.Fatalf("waiting row = %s attempts %d err %q, want pending 攒着等", subs[2].State, subs[2].Attempts, subs[2].LastError)
	}

	// 第二次提交 1 把（sk-d）：与攒着的 sk-c 凑满阈值，跨提交合成第二块
	if _, err := keysSvc(db).Create(context.Background(), 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Mode: models.SupplyKeyModeSingle,
		Key: "sk-d", Models: []string{"claude-opus-4-5", "glm-4"}, RequestID: "req-split-2",
	}); err != nil {
		t.Fatalf("second upload: %v", err)
	}
	dueNow(t, db)
	resetSiteGuard()
	keyPushSvc(db).Sweep(context.Background())
	creates, _ = f.snapshot()
	if len(creates) != 2 {
		t.Fatalf("creates = %d, want 2（跨提交凑满第二块）", len(creates))
	}
	second := creates[1]
	if second.Mode != "multi_to_single" || second.Channel.Key != "sk-c\nsk-d" {
		t.Fatalf("second chunk = mode %s key %q, want cross-submission sk-c+sk-d", second.Mode, second.Channel.Key)
	}
}

// 跨提交聚批的块配置整包沿用块首：模型选择不同的后并入提交（sk-d 只选
// glm-4）上同一条渠道，渠道模型面 = 块首（sk-c）的冻结名单；路由快照
// （优先级/权重）按各自提交冻结、下发取块首冻结值（分组改 99/77 不追溯）。
func TestKeyPushCrossSubmissionBlockHeadConfig(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	// 折扣分组先行：本测试两笔提交都带 17/5 的路由快照
	group := models.DiscountGroup{Name: "test-routing", Priority: 17, Weight: 5}
	if err := db.Create(&group).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&models.PortalProfile{UserId: 7, DiscountGroupId: group.Id}).Error; err != nil {
		t.Fatal(err)
	}
	upload3(t, db, f, 2)

	// 第二次提交（模型选择不同）：sk-d 冻结 glm-4 与 17/5
	_, err := keysSvc(db).Create(context.Background(), 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Mode: models.SupplyKeyModeSingle,
		Key: "sk-d", Models: []string{"glm-4"}, RequestID: "req-routing",
	})
	if err != nil {
		t.Fatal(err)
	}
	var key models.SupplyKey
	if err := db.Last(&key).Error; err != nil {
		t.Fatal(err)
	}
	if key.Priority != 17 || key.Weight != 5 || key.DiscountGroupId != group.Id {
		t.Fatalf("upload routing snapshot = group %d, priority %d, weight %d", key.DiscountGroupId, key.Priority, key.Weight)
	}
	subs := loadSubs(t, db)
	if priority := subs[len(subs)-1].Priority; priority == nil || *priority != 17 {
		t.Fatalf("channel priority was not saved: %v", priority)
	}
	if weight := subs[len(subs)-1].Weight; weight == nil || *weight != 5 {
		t.Fatalf("channel weight was not saved: %v", weight)
	}
	if err := db.Model(&group).Updates(map[string]interface{}{"priority": 99, "weight": 77}).Error; err != nil {
		t.Fatal(err)
	}
	resetSiteGuard()
	keyPushSvc(db).Sweep(context.Background())
	creates, _ := f.snapshot()
	// 4 行 pending：块一 = sk-a+sk-b（首提交配置）；块二 = sk-c+sk-d（块首
	// sk-c——后并入的 sk-d 沿用块首的模型面，冻结的 17/5 随块首下发）
	if len(creates) != 2 {
		t.Fatalf("creates = %d, want 2（两块各 2 把）", len(creates))
	}
	second := creates[1]
	if second.Channel.Key != "sk-c\nsk-d" || second.Channel.Models != "claude-opus-4-5,glm-4" ||
		second.Channel.Priority != 17 || second.Channel.Weight != 5 {
		t.Fatalf("cross-submission chunk = key %q models %q priority %d weight %d, want block-head config",
			second.Channel.Key, second.Channel.Models, second.Channel.Priority, second.Channel.Weight)
	}
	if creates[0].Channel.Priority != 17 || creates[0].Channel.Weight != 5 {
		t.Fatalf("first chunk routing = priority %d weight %d, want frozen 17/5",
			creates[0].Channel.Priority, creates[0].Channel.Weight)
	}
}

// 速率保护与外呼地址随渠道下发：setting 冻结 {"tpm":n,"rpm":m}；普通分类
// BaseURL 留空（站点本机），Vertex 部署地区随渠道 other 下发。
func TestKeyPushSettingAndBaseURL(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	seedModelList(t, db, "anthropic", "claude-opus-4-5")
	siteId := enabledSiteWithRule(t, db, f.URL, "vip", 1, nil)
	if _, err := keysSvc(db).Create(context.Background(), 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeSingle,
		Key: "sk-a", Tpm: 600000, Rpm: 300, RequestID: "req-setting",
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}
	resetSiteGuard()
	keyPushSvc(db).Sweep(context.Background())
	creates, _ := f.snapshot()
	if len(creates) != 1 {
		t.Fatalf("creates = %d, want 1", len(creates))
	}
	if creates[0].Channel.Setting != `{"tpm":600000,"rpm":300}` {
		t.Fatalf("setting = %q, want frozen tpm+rpm", creates[0].Channel.Setting)
	}
	if creates[0].Channel.BaseURL != "" {
		t.Fatalf("base_url = %q, want empty for non-proxy types", creates[0].Channel.BaseURL)
	}
	if creates[0].Channel.Other != "" {
		t.Fatalf("other = %q, want empty for non-vertex types", creates[0].Channel.Other)
	}

	// 带代理的提交：setting 追加 proxy 键（socks5(h)/http(s) 皆此口径），
	// 不带代理的提交照旧没有 proxy 键（站点默认直连）
	if _, err := keysSvc(db).Create(context.Background(), 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeSingle,
		Key: "sk-b", Tpm: 100000, Rpm: 60, Proxy: "socks5://u:p@10.0.0.1:1080", RequestID: "req-setting-proxy",
	}); err != nil {
		t.Fatalf("upload with proxy: %v", err)
	}
	resetSiteGuard()
	keyPushSvc(db).Sweep(context.Background())
	creates, _ = f.snapshot()
	if len(creates) != 2 {
		t.Fatalf("creates = %d, want 2", len(creates))
	}
	if creates[1].Channel.Setting != `{"tpm":100000,"rpm":60,"proxy":"socks5://u:p@10.0.0.1:1080"}` {
		t.Fatalf("proxied setting = %q, want tpm+rpm+proxy", creates[1].Channel.Setting)
	}

	// Vertex 分类：部署地区随渠道 other 下发（复用同一站点，另加一条规则）
	seedModelList(t, db, ChannelValueVertexGemini, "gemini-2.0-flash")
	if err := siteSvc(db).AddRule(context.Background(), siteId, dto.SitePushRuleAddReq{
		ChannelType: ChannelValueVertexGemini, GroupName: "default", Split: 1,
	}); err != nil {
		t.Fatalf("add vertex rule: %v", err)
	}
	if err := siteSvc(db).SetRuleStatus(context.Background(), siteId, ChannelValueVertexGemini, true); err != nil {
		t.Fatalf("enable vertex rule: %v", err)
	}
	if _, err := keysSvc(db).Create(context.Background(), 7, dto.SupplyKeyCreateReq{
		ChannelType: ChannelValueVertexGemini, Models: []string{"gemini-2.0-flash"}, Mode: models.SupplyKeyModeSingle,
		Key: "AIza-a", Region: `{"default":"global"}`, RequestID: "req-region",
	}); err != nil {
		t.Fatalf("vertex upload: %v", err)
	}
	dueNow(t, db)
	resetSiteGuard()
	keyPushSvc(db).Sweep(context.Background())
	creates, _ = f.snapshot()
	if len(creates) != 3 {
		t.Fatalf("creates = %d, want 3（anthropic×2 + vertex）", len(creates))
	}
	if creates[2].Channel.Other != `{"default":"global"}` {
		t.Fatalf("vertex other = %q, want frozen region json", creates[2].Channel.Other)
	}
}

// 确认被拒（4xx）直达终态不重试。
func TestKeyPushConfirmedRejectionFails(t *testing.T) {
	f := newFakeChannelSite(t)
	f.status = 403
	db := keysDB(t)
	upload3(t, db, f, 1)
	subs := loadSubs(t, db)

	resetSiteGuard()
	keyPushSvc(db).ProcessGroup(context.Background(), subs[0].SiteId, subs[0].RuleId)
	subs = loadSubs(t, db)
	for i := range subs {
		if subs[i].State != models.SupplyKeyChannelFailed || subs[i].LastError == "" {
			t.Fatalf("row %d = %s err %q, want failed with reason", i, subs[i].State, subs[i].LastError)
		}
	}
}

// Unknown creates retain their frozen batch and keep recovering at capped backoff.
func TestKeyPushAmbiguousRetriesKeepRecovery(t *testing.T) {
	f := newFakeChannelSite(t)
	f.status = 500
	db := keysDB(t)
	upload3(t, db, f, 1)
	subs := loadSubs(t, db)
	ruleId := subs[0].RuleId
	before := time.Now().Unix()

	push := keyPushSvc(db)
	resetSiteGuard()
	push.ProcessGroup(context.Background(), subs[0].SiteId, ruleId)
	subs = loadSubs(t, db)
	for i := range subs {
		if subs[i].State != models.SupplyKeyChannelPending || subs[i].Attempts != 1 {
			t.Fatalf("row %d = %s attempts %d, want pending/1", i, subs[i].State, subs[i].Attempts)
		}
		if subs[i].NextAttemptAt < before+models.SupplyKeyChannelBackoffMin-5 {
			t.Fatalf("row %d backoff = %d, want >= %d", i, subs[i].NextAttemptAt, before+60)
		}
	}

	// Reaching the old retry limit must not abandon a possibly created channel.
	if err := db.Model(&models.SupplyKeyChannel{}).Where("1=1").
		Updates(map[string]interface{}{"attempts": 7}).Error; err != nil {
		t.Fatalf("set attempts: %v", err)
	}
	dueNow(t, db)
	resetSiteGuard()
	push.ProcessGroup(context.Background(), subs[0].SiteId, ruleId)
	subs = loadSubs(t, db)
	if subs[0].State != models.SupplyKeyChannelPending || subs[0].Attempts != 8 || subs[0].PushBatchName == "" {
		t.Fatalf("unknown batch was abandoned: state=%s attempts=%d batch=%q", subs[0].State, subs[0].Attempts, subs[0].PushBatchName)
	}
}

// 歧义失败但按名找回（老部署无 id 回包 / 超时已建成）：找回即成功。
func TestKeyPushRecoveryByName(t *testing.T) {
	f := newFakeChannelSite(t)
	f.status = 500
	db := keysDB(t)
	upload3(t, db, f, 1)
	subs := loadSubs(t, db)
	// search 回块首行的推送名（含站点自加前缀的包含匹配形态）
	f.mu.Lock()
	f.search = []listedChannelShape{{ID: 777, Name: "xiaoqi-16-" + subs[0].ChannelName}}
	f.mu.Unlock()

	resetSiteGuard()
	keyPushSvc(db).ProcessGroup(context.Background(), subs[0].SiteId, subs[0].RuleId)
	subs = loadSubs(t, db)
	// 找回按块进行：块一命中回传的推送名即成，块二/三仍歧义退避
	if subs[0].State != models.SupplyKeyChannelCreated || subs[0].NewapiChannelId == nil ||
		*subs[0].NewapiChannelId != 777 {
		t.Fatalf("row 0 = %s id %v, want created/777", subs[0].State, subs[0].NewapiChannelId)
	}
	for i := 1; i < len(subs); i++ {
		if subs[i].State != models.SupplyKeyChannelPending || subs[i].Attempts != 1 {
			t.Fatalf("row %d = %s attempts %d, want pending/1", i, subs[i].State, subs[i].Attempts)
		}
	}
}

// 站点停用：配置变了不是行的错——顺延不罚次数。
func TestKeyPushDisabledSitePauses(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	upload3(t, db, f, 1)
	subs := loadSubs(t, db)
	before := time.Now().Unix()
	if err := db.Model(&models.Site{}).Where("id = ?", subs[0].SiteId).
		Update("enabled", false).Error; err != nil {
		t.Fatalf("disable site: %v", err)
	}

	resetSiteGuard()
	keyPushSvc(db).ProcessGroup(context.Background(), subs[0].SiteId, subs[0].RuleId)
	subs = loadSubs(t, db)
	for i := range subs {
		if subs[i].State != models.SupplyKeyChannelPending || subs[i].Attempts != 0 ||
			subs[i].NextAttemptAt < before+models.SupplyKeyChannelLeaseSec-5 {
			t.Fatalf("row %d = %s attempts %d next %d, want paused without penalty",
				i, subs[i].State, subs[i].Attempts, subs[i].NextAttemptAt)
		}
	}
	if creates, _ := f.snapshot(); len(creates) != 0 {
		t.Fatalf("disabled site must not be called: %d creates", len(creates))
	}
}

// 撤下与未建成行：pending 行被撤下即转 removed——推送认领从此看不见它，
// 同组干净行照常推，撤下行的渠道不许上站。
func TestKeyPushOfflineBlocksPending(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	_ = upload3(t, db, f, 1)
	subs := loadSubs(t, db)

	if err := keysSvc(db).Offline(context.Background(), 7, subs[0].SupplyKeyId); err != nil {
		t.Fatalf("offline: %v", err)
	}
	if got := loadSubs(t, db); got[0].State != models.SupplyKeyChannelRemoved || !got[0].Abandoned {
		t.Fatalf("pending row = %s abandoned %v, want removed/true", got[0].State, got[0].Abandoned)
	}

	resetSiteGuard()
	keyPushSvc(db).ProcessGroup(context.Background(), subs[0].SiteId, subs[0].RuleId)
	creates, _ := f.snapshot()
	if len(creates) != 2 || creates[0].Channel.Key != "sk-b" || creates[1].Channel.Key != "sk-c" {
		t.Fatalf("creates = %d, want 2 with sk-b/sk-c（撤下行的渠道不许上站）", len(creates))
	}
	subs = loadSubs(t, db)
	if subs[1].State != models.SupplyKeyChannelCreated || subs[2].State != models.SupplyKeyChannelCreated {
		t.Fatalf("clean rows = %s/%s, want created/created", subs[1].State, subs[2].State)
	}
	if subs[0].State != models.SupplyKeyChannelRemoved {
		t.Fatalf("offlined row drifted to %s, want removed", subs[0].State)
	}
}

// 撤下撞上在途推送：认领之后才发生的撤下给 pushing 行预打 want_delete——
// 租约到期收回后撤下先行收口，不建渠道。
func TestKeyPushOfflineDuringFlight(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	_ = upload3(t, db, f, 1)
	subs := loadSubs(t, db)

	// 三行都已被认领（pushing + 租约未到期）
	const NOW = int64(1_800_000_000)
	if err := db.Model(&models.SupplyKeyChannel{}).Where("1=1").
		Updates(map[string]interface{}{
			"state":            models.SupplyKeyChannelPushing,
			"next_attempt_at":  NOW + models.SupplyKeyChannelLeaseSec,
			"push_lease_token": "direct-claim",
		}).Error; err != nil {
		t.Fatalf("claim: %v", err)
	}
	// 撤下落在认领之后：在途行拿到的是 want_delete 预打（不是废弃）
	if err := keysSvc(db).Offline(context.Background(), 7, subs[0].SupplyKeyId); err != nil {
		t.Fatalf("offline: %v", err)
	}
	var row models.SupplyKeyChannel
	if err := db.First(&row, "id = ?", subs[0].Id).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if row.State != models.SupplyKeyChannelPushing || !row.WantDelete {
		t.Fatalf("in-flight row = %s want_delete %v, want pushing/true", row.State, row.WantDelete)
	}

	// 租约到期：收回 → 认领 → 撤下先行，不建渠道；同组干净行照常推
	push := keyPushSvc(db)
	push.nowf = func() int64 { return NOW + models.SupplyKeyChannelLeaseSec + 1 }
	resetSiteGuard()
	push.Sweep(context.Background())
	creates, _ := f.snapshot()
	if len(creates) != 2 || creates[0].Channel.Key != "sk-b" {
		t.Fatalf("creates = %d, want 2 starting sk-b（撤下行不建渠道）", len(creates))
	}
	if err := db.First(&row, "id = ?", subs[0].Id).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if row.State != models.SupplyKeyChannelRemoved || !row.Abandoned || row.WantDelete {
		t.Fatalf("raced row = %s abandoned %v want_delete %v, want removed/true/false",
			row.State, row.Abandoned, row.WantDelete)
	}
}

// 撤下撞上在途推送的另一面：推送带着待撤标记建成——created 不清标记，
// 对账轮 DeleteChannel 收尾，行转 removed 保留历史。
func TestKeyPushOfflineAfterCreate(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	siteId := upload3(t, db, f, 1)
	subs := loadSubs(t, db)

	const NOW = int64(1_800_000_000)
	if err := db.Model(&models.SupplyKeyChannel{}).Where("id = ?", subs[0].Id).
		Updates(map[string]interface{}{
			"state":            models.SupplyKeyChannelPushing,
			"next_attempt_at":  NOW + models.SupplyKeyChannelLeaseSec,
			"push_lease_token": "direct-claim",
		}).Error; err != nil {
		t.Fatalf("claim: %v", err)
	}
	var row models.SupplyKeyChannel
	if err := db.First(&row, "id = ?", subs[0].Id).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}

	// 在途推送建成（白盒：直接推这一行，跳过 ProcessGroup 的撤下先行）
	box, err := runtime.MasterBox()
	if err != nil {
		t.Fatalf("master box: %v", err)
	}
	var site models.Site
	if err := db.First(&site, "id = ?", siteId).Error; err != nil {
		t.Fatalf("site: %v", err)
	}
	// Withdraw while the POST is already in flight, after pushChunk's lookup.
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/channel/" {
			if err := keysSvc(db).Offline(context.Background(), 7, row.SupplyKeyId); err != nil {
				t.Errorf("withdraw during create: %v", err)
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
		}
		f.Config.Handler.ServeHTTP(w, r)
	}))
	defer upstream.Close()
	site.BaseUrl = upstream.URL
	client, err := SiteClient(db, box, site)
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	var keyRow models.SupplyKey
	if err := db.First(&keyRow, "id = ?", subs[0].SupplyKeyId).Error; err != nil {
		t.Fatalf("key row: %v", err)
	}
	push := keyPushSvc(db)
	push.nowf = func() int64 { return NOW }
	resetSiteGuard()
	push.pushChunk(context.Background(), client, siteId, []models.SupplyKeyChannel{row},
		map[int]models.SupplyKey{keyRow.Id: keyRow}, box, "direct-claim")

	if err := db.First(&row, "id = ?", subs[0].Id).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if row.State != models.SupplyKeyChannelCreated || !row.WantDelete || row.NewapiChannelId == nil {
		t.Fatalf("created row = %s want_delete %v id %v, want created/true/non-nil",
			row.State, row.WantDelete, row.NewapiChannelId)
	}

	// 对账轮收尾：DeleteChannel → removed
	resetSiteGuard()
	push.ReconcileUpdates(context.Background())
	f.mu.Lock()
	n := f.deletes
	f.mu.Unlock()
	if n != 1 {
		t.Fatalf("site DeleteChannel calls = %d, want 1", n)
	}
	if err := db.First(&row, "id = ?", subs[0].Id).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if row.State != models.SupplyKeyChannelRemoved || !row.Abandoned {
		t.Fatalf("final row = %s abandoned %v, want removed/true", row.State, row.Abandoned)
	}
}

// 块内一把密钥解不开（密文损坏/主密钥换过）：只收口坏行，好行照常建渠道
// ——坏钥不上站，也不许被整块的 created 掩盖。
func TestKeyPushPartialDecryptFailure(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	_ = upload3(t, db, f, 3) // split=3：三行一块
	subs := loadSubs(t, db)
	if err := db.Model(&models.SupplyKey{}).Where("id = ?", subs[1].SupplyKeyId).
		Update("key_sealed", []byte("corrupted-ciphertext")).Error; err != nil {
		t.Fatalf("corrupt key: %v", err)
	}

	resetSiteGuard()
	keyPushSvc(db).ProcessGroup(context.Background(), subs[0].SiteId, subs[0].RuleId)
	creates, _ := f.snapshot()
	if len(creates) != 1 {
		t.Fatalf("creates = %d, want 1", len(creates))
	}
	if creates[0].Channel.Key != "sk-a\nsk-c" {
		t.Fatalf("key = %q, want sk-a + sk-c（坏钥不上站）", creates[0].Channel.Key)
	}
	subs = loadSubs(t, db)
	if subs[0].State != models.SupplyKeyChannelCreated || subs[2].State != models.SupplyKeyChannelCreated {
		t.Fatalf("good rows = %s/%s, want created/created", subs[0].State, subs[2].State)
	}
	if subs[1].State != models.SupplyKeyChannelFailed || !strings.Contains(subs[1].LastError, "解密失败") {
		t.Fatalf("bad row = %s err %q, want failed with decrypt reason", subs[1].State, subs[1].LastError)
	}
}

// 业务拒绝的新信封（HTTP 200 + success=false）也是确认被拒：建渠道立即终
// 态不重试——旧判定只认 4xx，这类拒绝（分组不存在/校验失败）会被当歧义
// 白白按名找回 + 退避 8 次。
func TestKeyPushBizRefusalFailsImmediately(t *testing.T) {
	f := newFakeChannelSite(t)
	f.bizRefuse = true
	db := keysDB(t)
	upload3(t, db, f, 1)
	subs := loadSubs(t, db)

	resetSiteGuard()
	keyPushSvc(db).ProcessGroup(context.Background(), subs[0].SiteId, subs[0].RuleId)
	subs = loadSubs(t, db)
	for i := range subs {
		if subs[i].State != models.SupplyKeyChannelFailed || subs[i].Attempts != 0 ||
			!strings.Contains(subs[i].LastError, "分组不存在") {
			t.Fatalf("row %d = %s attempts %d err %q, want failed/0/业务拒绝原文",
				i, subs[i].State, subs[i].Attempts, subs[i].LastError)
		}
	}
}

// 推送前已停用的密钥：建渠道按停用建（Status 2）——SetStatus 的脏标记只
// 打建成行，pending 行若不尊重主表状态，停用钥就会建成启用渠道。
func TestKeyPushDisabledKeyCreatesDisabled(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	upload3(t, db, f, 1)
	subs := loadSubs(t, db)
	if _, _, err := keysSvc(db).SetStatus(context.Background(), 7, subs[0].SupplyKeyId, false); err != nil {
		t.Fatalf("disable: %v", err)
	}

	resetSiteGuard()
	keyPushSvc(db).ProcessGroup(context.Background(), subs[0].SiteId, subs[0].RuleId)
	creates, _ := f.snapshot()
	if len(creates) != 3 {
		t.Fatalf("creates = %d, want 3", len(creates))
	}
	if creates[0].Channel.Status != models.SiteChannelStatusDisabled ||
		creates[1].Channel.Status != models.SiteChannelStatusEnabled ||
		creates[2].Channel.Status != models.SiteChannelStatusEnabled {
		t.Fatalf("statuses = %d/%d/%d, want 2/1/1（停用钥的渠道建成即禁用）",
			creates[0].Channel.Status, creates[1].Channel.Status, creates[2].Channel.Status)
	}
}

// 换钥清脏的版本 CAS：rebuild 读到的版本与主表当前一致才清脏——SetKey
// 往返期间又被换过的钥（版本对不上）其行保脏，下一轮按新钥重推。
func TestClearKeysDirtyCAS(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	upload3(t, db, f, 1)
	markCreated(t, db)
	subs := loadSubs(t, db)
	if err := db.Model(&models.SupplyKey{}).Where("id = ?", subs[0].SupplyKeyId).
		Update("key_updated_at", 100).Error; err != nil {
		t.Fatalf("stamp: %v", err)
	}
	if err := db.Model(&models.SupplyKeyChannel{}).Where("id = ?", subs[0].Id).
		Updates(map[string]interface{}{"keys_dirty": true, "update_lease_token": "cas-test"}).Error; err != nil {
		t.Fatalf("dirty: %v", err)
	}

	push := keyPushSvc(db)
	push.clearKeysDirty(context.Background(), subs[0].NewapiChannelId,
		map[int]int64{subs[0].SupplyKeyId: 99}, "cas-test")
	var row models.SupplyKeyChannel
	if err := db.First(&row, "id = ?", subs[0].Id).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if !row.KeysDirty {
		t.Fatal("stale version must keep keys_dirty")
	}
	push.clearKeysDirty(context.Background(), subs[0].NewapiChannelId,
		map[int]int64{subs[0].SupplyKeyId: 100}, "cas-test")
	if err := db.First(&row, "id = ?", subs[0].Id).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if row.KeysDirty {
		t.Fatal("matching version must clear keys_dirty")
	}
}

// 站点消失的收口（P2，全量审计 2026-12-11）：站点行确认不存在时，
// pending 行就地收口（removed+abandoned，日志归属保留）——旧口径是无
// 限 pause：行每轮被认领再让路，永远空转且 last_error 停在「站点不存
// 在」污染排查视图。停用站点仍是 pause（配置态可逆）。
func TestKeyPushWithdrawsWhenSiteGone(t *testing.T) {
	db := keysDB(t)
	if err := db.Create(&models.SupplyKeyChannel{
		Model: commonmodels.Model{Id: 1}, SupplyKeyId: 1, SiteId: 999, RuleId: 1,
		State: models.SupplyKeyChannelPending, ChannelType: "anthropic", ChannelName: "gone-n",
	}).Error; err != nil {
		t.Fatalf("seed row: %v", err)
	}
	keyPushSvc(db).ProcessGroup(context.Background(), 999, 1)
	var row models.SupplyKeyChannel
	if err := db.First(&row, "id = ?", 1).Error; err != nil {
		t.Fatalf("load row: %v", err)
	}
	if row.State != models.SupplyKeyChannelRemoved || !row.Abandoned || row.LastError == "" {
		t.Fatalf("row = %s/%v err %q, want removed/abandoned/带原因（收口不是无限 pause）", row.State, row.Abandoned, row.LastError)
	}
}
