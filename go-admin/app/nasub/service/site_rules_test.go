package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/dto"
)

// 推送规则：表格按需添加——没添加过的分类不显示、同分类只允许添加一次
// （重复显式拒绝）、单行修改（分类落库即定）、启停只动开关、目录停用行
// 留库不显示。
func TestSiteRulesLifecycle(t *testing.T) {
	f := newFakeNewAPI(t, false)
	db := siteDB(t)
	s := siteSvc(db)
	ctx := context.Background()

	view, err := s.Create(ctx, dto.SiteControl{
		Name: "规则站", BaseUrl: f.URL, Platform: models.PlatformNewAPIToken, Token: "sk-1",
	}, 1, "a")
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	// 建站零规则：没添加过的分类不显示
	rules, err := s.ListRules(ctx, view.Id)
	if err != nil {
		t.Fatalf("list rules: %v", err)
	}
	if len(rules) != 0 {
		t.Fatalf("rules after create = %d, want 0", len(rules))
	}

	// 添加：出厂禁用；分组 trim/去重；模型明细名字 trim/保序去重
	if err := s.AddRule(ctx, view.Id, dto.SitePushRuleAddReq{
		ChannelType: "anthropic", GroupName: " vip , default , vip ", Split: 3,
		Models: []dto.SiteRuleModel{
			{Model: " claude-opus-4-5 ", Rate: 0.8, Enabled: true},
			{Model: "claude-opus-4-5", Rate: 0.1, Enabled: true},
			{Model: "glm-4", Rate: 0, Enabled: true},
		},
	}); err != nil {
		t.Fatalf("add rule: %v", err)
	}
	rules, err = s.ListRules(ctx, view.Id)
	if err != nil {
		t.Fatalf("list after add: %v", err)
	}
	if len(rules) != 1 {
		t.Fatalf("rules = %d, want 1", len(rules))
	}
	got := rules[0]
	if got.ChannelType != "anthropic" || got.GroupName != "vip,default" || got.Split != 3 {
		t.Fatalf("added rule = %+v", got)
	}
	if len(got.Models) != 2 || got.Models[0].Model != "claude-opus-4-5" || got.Models[0].Rate != 0.8 ||
		got.Models[1].Model != "glm-4" || got.Models[1].Rate != 0 {
		t.Fatalf("models = %+v, want trimmed/deduped (first occurrence wins)", got.Models)
	}
	if got.Id == 0 || got.Enabled != false {
		t.Fatalf("added rule must be materialized disabled: %+v", got)
	}

	// 同分类只允许添加一次
	err = s.AddRule(ctx, view.Id, dto.SitePushRuleAddReq{
		ChannelType: "anthropic", GroupName: "default", Split: 1,
	})
	if err == nil || !strings.Contains(err.Error(), "该渠道分类已添加过推送规则") {
		t.Fatalf("duplicate add: err = %v", err)
	}

	// 添加校验：越目录分类 / 分流越界 / 空分组
	bad := []struct {
		name string
		req  dto.SitePushRuleAddReq
		want string
	}{
		{"分类越目录", dto.SitePushRuleAddReq{ChannelType: "nope", GroupName: "default", Split: 1}, "渠道分类不存在或已停用"},
		{"分流越界", dto.SitePushRuleAddReq{ChannelType: "openai", GroupName: "default", Split: 0}, "分流须为 1 至 10 的整数"},
		{"空分组", dto.SitePushRuleAddReq{ChannelType: "openai", GroupName: " , ", Split: 1}, "请选择上游分组"},
	}
	for _, tc := range bad {
		if err := s.AddRule(ctx, view.Id, tc.req); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want containing %q", tc.name, err, tc.want)
		}
	}

	// 单行修改：字段全量落库，分类不动
	if err := s.UpdateRule(ctx, view.Id, got.Id, dto.SitePushRuleUpdateReq{
		GroupName: "enterprise", Split: 5,
		Models: []dto.SiteRuleModel{
			{Model: "gpt-5.2", Rate: 0.5, Enabled: true},
			{Model: "o3", Rate: 1, Enabled: false},
		},
	}); err != nil {
		t.Fatalf("update rule: %v", err)
	}
	rules, _ = s.ListRules(ctx, view.Id)
	got = rules[0]
	if got.GroupName != "enterprise" || got.Split != 5 || got.Enabled != false {
		t.Fatalf("updated rule = %+v", got)
	}
	if len(got.Models) != 2 || got.Models[0].Model != "gpt-5.2" || got.Models[0].Rate != 0.5 ||
		got.Models[1].Model != "o3" || got.Models[1].Enabled {
		t.Fatalf("updated models = %+v", got.Models)
	}
	// 修改不存在的规则
	err = s.UpdateRule(ctx, view.Id, 99999, dto.SitePushRuleUpdateReq{GroupName: "default", Split: 1})
	if err == nil || !strings.Contains(err.Error(), "推送规则不存在") {
		t.Fatalf("update missing: err = %v", err)
	}

	// 启停：翻开关（channelType 定位）；未添加的分类启停 → 不存在
	if err := s.SetRuleStatus(ctx, view.Id, "anthropic", true); err != nil {
		t.Fatalf("enable rule: %v", err)
	}
	rules, _ = s.ListRules(ctx, view.Id)
	if !rules[0].Enabled {
		t.Fatal("rule not enabled")
	}
	if err := s.SetRuleStatus(ctx, view.Id, "anthropic", false); err != nil {
		t.Fatalf("disable rule: %v", err)
	}
	if err := s.SetRuleStatus(ctx, view.Id, "openai", true); err == nil || !strings.Contains(err.Error(), "推送规则不存在") {
		t.Fatalf("status on un-added type: err = %v", err)
	}

	// 目录加新分类：不自动出现——添加了才显示
	ct := &models.ChannelType{Value: "deepseek", Name: "DeepSeek", Sort: 99, Enabled: true}
	if err := db.Create(ct).Error; err != nil {
		t.Fatalf("seed new type: %v", err)
	}
	rules, _ = s.ListRules(ctx, view.Id)
	for _, r := range rules {
		if r.ChannelType == "deepseek" {
			t.Fatal("un-added new type must not be listed")
		}
	}
	if err := s.AddRule(ctx, view.Id, dto.SitePushRuleAddReq{
		ChannelType: "deepseek", GroupName: "default", Split: 1,
	}); err != nil {
		t.Fatalf("add new type: %v", err)
	}
	rules, _ = s.ListRules(ctx, view.Id)
	if len(rules) != 2 || rules[1].ChannelType != "deepseek" {
		t.Fatalf("rules after add new type = %+v", rules)
	}
}

// 目录停用的分类：清单不显示，行留库；重新启用带原值回来。
func TestSiteRulesTypeDisabledRoundtrip(t *testing.T) {
	f := newFakeNewAPI(t, false)
	db := siteDB(t)
	s := siteSvc(db)
	ctx := context.Background()

	view, err := s.Create(ctx, dto.SiteControl{
		Name: "停用往返站", BaseUrl: f.URL, Platform: models.PlatformNewAPIToken, Token: "sk-1",
	}, 1, "a")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := s.AddRule(ctx, view.Id, dto.SitePushRuleAddReq{
		ChannelType: "anthropic", GroupName: "vip", Split: 4,
	}); err != nil {
		t.Fatalf("add: %v", err)
	}

	// 停用 anthropic 分类（管理页的启停等价操作）
	var ct models.ChannelType
	if err := db.First(&ct, "value = ?", "anthropic").Error; err != nil {
		t.Fatalf("get type: %v", err)
	}
	if err := db.Model(&models.ChannelType{}).Where("id = ?", ct.Id).Update("enabled", false).Error; err != nil {
		t.Fatalf("disable type: %v", err)
	}
	rules, err := s.ListRules(ctx, view.Id)
	if err != nil {
		t.Fatalf("list after disable: %v", err)
	}
	for _, r := range rules {
		if r.ChannelType == "anthropic" {
			t.Fatal("disabled type must not be listed")
		}
	}
	var stored models.SitePushRule
	if err := db.Where("site_id = ? AND channel_type = ?", view.Id, "anthropic").First(&stored).Error; err != nil {
		t.Fatalf("stored row must survive: %v", err)
	}

	// 重新启用：原值回来
	if err := db.Model(&models.ChannelType{}).Where("id = ?", ct.Id).Update("enabled", true).Error; err != nil {
		t.Fatalf("enable type: %v", err)
	}
	rules, _ = s.ListRules(ctx, view.Id)
	for _, r := range rules {
		if r.ChannelType == "anthropic" {
			if r.Id == 0 || r.GroupName != "vip" || r.Split != 4 {
				t.Fatalf("re-enabled row = %+v, want stored values", r)
			}
			return
		}
	}
	t.Fatal("anthropic row missing after re-enable")
}

// 模型明细：行落库回读（折扣 + 启停）；越界折扣 / 超长模型名 / 超 500 条
// 拒绝；不推模型黑名单由停用行接管。
func TestSiteRuleModels(t *testing.T) {
	f := newFakeNewAPI(t, false)
	db := siteDB(t)
	s := siteSvc(db)
	ctx := context.Background()

	view, err := s.Create(ctx, dto.SiteControl{
		Name: "模型明细站", BaseUrl: f.URL, Platform: models.PlatformNewAPIToken, Token: "sk-1",
	}, 1, "a")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := s.AddRule(ctx, view.Id, dto.SitePushRuleAddReq{
		ChannelType: "anthropic", GroupName: "default", Split: 1,
	}); err != nil {
		t.Fatalf("add: %v", err)
	}
	rules, err := s.ListRules(ctx, view.Id)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	target := rules[0]

	// 两行明细：0.1（一折）与 0（免结算），再加一行停用（不推送）
	if err := s.UpdateRule(ctx, view.Id, target.Id, dto.SitePushRuleUpdateReq{
		GroupName: "default", Split: 1,
		Models: []dto.SiteRuleModel{
			{Model: "claude-opus-4-5", Rate: 0.1, Enabled: true},
			{Model: "glm-4", Rate: 0, Enabled: true},
			{Model: "gpt-5.2", Rate: 1, Enabled: false},
		},
	}); err != nil {
		t.Fatalf("save models: %v", err)
	}
	after, _ := s.ListRules(ctx, view.Id)
	got := after[0]
	if len(got.Models) != 3 ||
		got.Models[0].Model != "claude-opus-4-5" || got.Models[0].Rate != 0.1 || !got.Models[0].Enabled ||
		got.Models[1].Model != "glm-4" || got.Models[1].Rate != 0 || !got.Models[1].Enabled ||
		got.Models[2].Model != "gpt-5.2" || got.Models[2].Enabled {
		t.Fatalf("models = %+v, want opus/haiku enabled + gpt disabled", got.Models)
	}

	// 边界拒绝：折扣越界 / 超长模型名 / 超 500 条
	over := make([]dto.SiteRuleModel, models.SiteRuleModelsMax+1)
	for i := range over {
		over[i] = dto.SiteRuleModel{Model: fmt.Sprintf("m%04d", i), Rate: 1, Enabled: true}
	}
	bad := []struct {
		name  string
		model []dto.SiteRuleModel
		want  string
	}{
		{"模型折扣越上界", []dto.SiteRuleModel{{Model: "x", Rate: 2.1, Enabled: true}}, "折扣须在 0 至 2 之间"},
		{"模型折扣越下界", []dto.SiteRuleModel{{Model: "x", Rate: -0.1, Enabled: true}}, "折扣须在 0 至 2 之间"},
		{"超长模型名", []dto.SiteRuleModel{{Model: strings.Repeat("m", 129), Rate: 1, Enabled: true}}, "模型明细的模型名最多 128 个字符"},
		{"超过 500 条", over, "模型明细最多 500 个"},
	}
	for _, tc := range bad {
		err = s.UpdateRule(ctx, view.Id, target.Id, dto.SitePushRuleUpdateReq{
			GroupName: "default", Split: 1, Models: tc.model,
		})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want containing %q", tc.name, err, tc.want)
		}
	}

	// 空明细清掉全部模型行
	if err := s.UpdateRule(ctx, view.Id, target.Id, dto.SitePushRuleUpdateReq{
		GroupName: "default", Split: 1,
	}); err != nil {
		t.Fatalf("clear models: %v", err)
	}
	after, _ = s.ListRules(ctx, view.Id)
	if len(after[0].Models) != 0 {
		t.Fatalf("models not cleared: %+v", after[0].Models)
	}
}

// 上游分组缓存：自动命中回缓存、未命中现场拉并回存；refresh=1 强制重
// 拉。调用计数是断言依据（前端不展示缓存态，这套自动性全在后端）。
func TestSiteGroupsCache(t *testing.T) {
	var groupCalls int
	mux := newSiteMuxWithGroups(t, &groupCalls)
	db := siteDB(t)
	s := siteSvc(db)
	ctx := context.Background()

	view, err := s.Create(ctx, dto.SiteControl{
		Name: "分组站", BaseUrl: mux.URL, Platform: models.PlatformNewAPIToken, Token: "sk-1",
	}, 1, "a")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	// Create 的探测只 Ping 渠道清单，不碰分组接口
	if groupCalls != 0 {
		t.Fatalf("group calls after create = %d, want 0", groupCalls)
	}

	// 首取：现场拉 + 回存
	first, err := s.Groups(ctx, view.Id, false)
	if err != nil {
		t.Fatalf("groups 1: %v", err)
	}
	if len(first.Groups) != 2 {
		t.Fatalf("groups 1 = %+v", first)
	}
	if groupCalls != 1 {
		t.Fatalf("group calls after first fetch = %d, want 1", groupCalls)
	}

	// 二取：缓存命中（自动，不再现场拉）
	second, err := s.Groups(ctx, view.Id, false)
	if err != nil {
		t.Fatalf("groups 2: %v", err)
	}
	if groupCalls != 1 || len(second.Groups) != 2 {
		t.Fatalf("cache miss: calls=%d view=%+v", groupCalls, second)
	}

	// refresh=1：强制重拉
	if _, err = s.Groups(ctx, view.Id, true); err != nil {
		t.Fatalf("groups refresh: %v", err)
	}
	if groupCalls != 2 {
		t.Fatalf("group calls after refresh = %d, want 2", groupCalls)
	}

	// 缓存已回存
	var row models.Site
	if err := db.First(&row, "id = ?", view.Id).Error; err != nil {
		t.Fatalf("get row: %v", err)
	}
	if row.GroupsJSON == "" || row.GroupsFetchedAt == 0 {
		t.Fatal("groups cache not persisted")
	}
}

// 实时折扣：结算按规则表当场值算，不落快照——编辑即时生效、折扣只在模型
// 明细里逐模型配置（不在明细按面值、停用行兜底面值）、无行面值 1、目录停
// 用不追溯存量渠道的账。
func TestSiteEffectiveRate(t *testing.T) {
	f := newFakeNewAPI(t, false)
	db := siteDB(t)
	s := siteSvc(db)
	ctx := context.Background()

	view, err := s.Create(ctx, dto.SiteControl{
		Name: "实时折扣站", BaseUrl: f.URL, Platform: models.PlatformNewAPIToken, Token: "sk-1",
	}, 1, "a")
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	// 无行（未添加过）= 面值 1
	rate, err := s.EffectiveRate(ctx, view.Id, "anthropic", "claude-opus-4-5")
	if err != nil || rate != 1 {
		t.Fatalf("un-added rate = %v err=%v, want 1/nil", rate, err)
	}

	// 行落了但明细为空：仍按面值——折扣只在模型明细里逐模型配置
	if err := s.AddRule(ctx, view.Id, dto.SitePushRuleAddReq{
		ChannelType: "anthropic", GroupName: "default", Split: 1,
	}); err != nil {
		t.Fatalf("add: %v", err)
	}
	if rate, _ := s.EffectiveRate(ctx, view.Id, "anthropic", "claude-opus-4-5"); rate != 1 {
		t.Fatalf("bare-row rate = %v, want 1（面值）", rate)
	}

	// 模型明细：opus 用 0.1，haiku 用 0（免结算，与「不在明细=面值」严格
	// 区分），gpt 停用（不推送，即便查到也按面值兜底），其余按面值 1
	if err := s.UpdateRule(ctx, view.Id, siteRuleId(t, db, view.Id, "anthropic"), dto.SitePushRuleUpdateReq{
		GroupName: "default", Split: 1,
		Models: []dto.SiteRuleModel{
			{Model: "claude-opus-4-5", Rate: 0.1, Enabled: true},
			{Model: "claude-haiku-4-5", Rate: 0, Enabled: true},
			{Model: "gpt-5.2", Rate: 0.2, Enabled: false},
		},
	}); err != nil {
		t.Fatalf("save models: %v", err)
	}
	cases := []struct {
		model string
		want  float64
	}{
		{"claude-opus-4-5", 0.1}, // 启用行
		{"claude-haiku-4-5", 0},  // 启用行配置 0 = 免结算
		{"gpt-5.2", 1},           // 停用行 = 不推送，兜底面值
		{"other-model", 1},       // 不在明细 → 面值
	}
	for _, tc := range cases {
		if rate, _ := s.EffectiveRate(ctx, view.Id, "anthropic", tc.model); rate != tc.want {
			t.Errorf("model %s rate = %v, want %v", tc.model, rate, tc.want)
		}
	}

	// 实时性：编辑折扣后当场按新值——下一次结算读到的就是新折扣
	if err := s.UpdateRule(ctx, view.Id, siteRuleId(t, db, view.Id, "anthropic"), dto.SitePushRuleUpdateReq{
		GroupName: "default", Split: 1,
		Models: []dto.SiteRuleModel{
			{Model: "claude-opus-4-5", Rate: 0.9, Enabled: true},
			{Model: "claude-haiku-4-5", Rate: 0, Enabled: true},
			{Model: "gpt-5.2", Rate: 0.2, Enabled: false},
		},
	}); err != nil {
		t.Fatalf("re-save: %v", err)
	}
	if rate, _ := s.EffectiveRate(ctx, view.Id, "anthropic", "claude-opus-4-5"); rate != 0.9 {
		t.Fatalf("rate after edit = %v, want 0.9（实时口径）", rate)
	}

	// 目录停用分类：行仍在库，折扣照常生效——停用只撤推送，不追溯存量渠道
	var ct models.ChannelType
	if err := db.First(&ct, "value = ?", "anthropic").Error; err != nil {
		t.Fatalf("get type: %v", err)
	}
	if err := db.Model(&models.ChannelType{}).Where("id = ?", ct.Id).Update("enabled", false).Error; err != nil {
		t.Fatalf("disable type: %v", err)
	}
	if rate, _ := s.EffectiveRate(ctx, view.Id, "anthropic", "claude-opus-4-5"); rate != 0.9 {
		t.Fatalf("rate after type disabled = %v, want 0.9（停用不追溯存量账）", rate)
	}

	// 未添加的分类：面值 1
	if rate, _ := s.EffectiveRate(ctx, view.Id, "vertexai_claude", "x"); rate != 1 {
		t.Fatalf("un-added type rate = %v, want 1", rate)
	}
}

// siteRuleId 取某站点某分类的规则行 id（测试内定位用）。
func siteRuleId(t *testing.T, db *gorm.DB, siteId int, channelType string) int {
	t.Helper()
	var row models.SitePushRule
	if err := db.Where("site_id = ? AND channel_type = ?", siteId, channelType).First(&row).Error; err != nil {
		t.Fatalf("get rule id %s: %v", channelType, err)
	}
	return row.Id
}

// newSiteMuxWithGroups 在 sites_test 的 fakeNewAPI 之外给一个只带分组端点
// 的最小站点：/api/user/self/groups（账号可用分组，Groups 主路）返回两个
// 分组并计数（Ping 也答成功，供建站探测）。
func newSiteMuxWithGroups(t *testing.T, calls *int) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	write := func(w http.ResponseWriter, body any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
	}
	mux.HandleFunc("/api/user/self/groups", func(w http.ResponseWriter, r *http.Request) {
		*calls++
		write(w, map[string]any{"success": true, "data": map[string]any{
			"vip":     map[string]any{"ratio": 2, "desc": "vip"},
			"default": map[string]any{"ratio": 1, "desc": "default"},
		}})
	})
	mux.HandleFunc("/api/channel/", func(w http.ResponseWriter, r *http.Request) {
		write(w, map[string]any{"success": true, "data": map[string]any{"items": []any{}}})
	})
	mux.HandleFunc("/api/user/models", func(w http.ResponseWriter, r *http.Request) {
		write(w, map[string]any{"success": true, "data": []string{"m-openai-b", "m-openai-a"}})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// 站点实时模型：站点侧有渠道模型用站点清单；站点侧为空（空站没渠道）
// 回退本地模型目录的启用名单（按分类过滤）。
func TestSiteModels(t *testing.T) {
	var groupCalls int
	mux := newSiteMuxWithGroups(t, &groupCalls)
	db := siteDB(t)
	// 本地目录兜底需要模型名单表
	if err := db.AutoMigrate(&models.ModelConfig{}); err != nil {
		t.Fatalf("migrate model config: %v", err)
	}
	s := siteSvc(db)
	ctx := context.Background()

	view, err := s.Create(ctx, dto.SiteControl{
		Name: "模型站", BaseUrl: mux.URL, Platform: models.PlatformNewAPIToken, Token: "sk-1",
	}, 1, "a")
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	// fake 站点 /api/user/models 返回两个模型：站点实时清单优先
	view1, err := s.SiteModels(ctx, view.Id, "")
	if err != nil {
		t.Fatalf("site models: %v", err)
	}
	if len(view1.Models) != 2 || !containsString(view1.Models, "m-openai-a") {
		t.Fatalf("models = %+v, want 2 from site", view1.Models)
	}

	// 本地目录：anthropic 类启用 1 个 + 停用 1 个（不进回退）
	dir := []models.ModelConfig{
		{ChannelType: "anthropic", Name: "local-a", Enabled: true},
		{ChannelType: "anthropic", Name: "local-b", Enabled: false},
		{ChannelType: "openai", Name: "local-c", Enabled: true},
	}
	for i := range dir {
		if err := db.Create(&dir[i]).Error; err != nil {
			t.Fatalf("seed dir: %v", err)
		}
	}
	// GORM 零值陷阱：Enabled=false 是零值会被 Create 跳过落列默认 true，
	// 停用行显式回写
	if err := db.Model(&models.ModelConfig{}).Where("model = ?", "local-b").Update("enabled", false).Error; err != nil {
		t.Fatalf("disable local-b: %v", err)
	}

	// 站点侧为空 + 带分类 → 回退本地目录启用名单（模型名升序）
	emptyMux := http.NewServeMux()
	emptyMux.HandleFunc("/api/channel/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": map[string]any{"items": []any{}}})
	})
	emptyMux.HandleFunc("/api/user/models", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": []string{}})
	})
	empty := httptest.NewServer(emptyMux)
	defer empty.Close()
	if err := db.Model(&models.Site{}).Where("id = ?", view.Id).Update("base_url", empty.URL).Error; err != nil {
		t.Fatalf("switch url: %v", err)
	}

	view2, err := s.SiteModels(ctx, view.Id, "anthropic")
	if err != nil {
		t.Fatalf("fallback models: %v", err)
	}
	if len(view2.Models) != 1 || view2.Models[0] != "local-a" {
		t.Fatalf("fallback = %+v, want [local-a]（启用+本分类）", view2.Models)
	}

	// 不带分类 → 回退全部启用
	view3, err := s.SiteModels(ctx, view.Id, "")
	if err != nil {
		t.Fatalf("fallback all: %v", err)
	}
	if len(view3.Models) != 2 || view3.Models[0] != "local-a" || view3.Models[1] != "local-c" {
		t.Fatalf("fallback all = %+v, want [local-a local-c]", view3.Models)
	}
}
