package service

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/dto"
)

// 渠道分组：建/改/删全生命周期、号段与范围校验、启停回退（停用组视同未
// 分组：折扣回面价 1、模板可选模型落回类型白名单）。折扣链与账单冻结在
// bills_rates_test.go 已覆盖，模板绑定级联在 TestChannelGroupsTemplateBinding
// 已覆盖，这里管配置面本身。一个类型可挂多个分组。
func TestChannelGroupsLifecycle(t *testing.T) {
	db := familyDB(t)
	if err := db.AutoMigrate(&models.TypeModels{}); err != nil {
		t.Fatalf("migrate type models: %v", err)
	}
	s := channelGroupsSvc(db)
	ctx := context.Background()

	// 建组：绑定类型 1 + 折扣 + 模型范围（trim/去重后落库，组默认启用）
	if err := s.Create(ctx, dto.ChannelGroupSaveReq{Name: " 大厂 A ", ChannelType: 1, SettleRate: 0.8,
		Models: "gpt-4o, claude-opus-4 ,gpt-4o"}, 1, "ops"); err != nil {
		t.Fatalf("create: %v", err)
	}
	list, err := s.List(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %v, %v, want 1 group", list, err)
	}
	g := list[0]
	if g.Name != "大厂 A" || g.ChannelType != 1 || g.SettleRate != 0.8 || !g.Enabled || g.Models != "gpt-4o,claude-opus-4" {
		t.Fatalf("group = %+v, want trimmed name/type/models, rate .8, enabled", g)
	}

	// 同一类型再挂一组：多套口径并存是分组的本意，不再有占用互斥
	if err := s.Create(ctx, dto.ChannelGroupSaveReq{Name: "大厂 A 特惠", ChannelType: 1, SettleRate: 0.6, Models: "gpt-4o"}, 1, "ops"); err != nil {
		t.Fatalf("create same-type group: %v", err)
	}

	// 折扣解析（按模板绑定）：绑 A 的模板按 A 的费率；未绑定模板缺席 = 面价 1
	tpl := models.Template{Name: "tpl-cg", ChannelType: 1, GroupIds: strconv.Itoa(g.Id), PoolId: 1}
	if err := db.Create(&tpl).Error; err != nil {
		t.Fatalf("seed template: %v", err)
	}
	tplRates, err := channels.GroupRateByTemplate(ctx, db)
	if err != nil {
		t.Fatalf("group rate by template: %v", err)
	}
	if tplRates[int64(tpl.Id)] != 0.8 {
		t.Fatalf("tplRates = %v, want tpl %d → .8", tplRates, tpl.Id)
	}

	// 校验面：重名 / 号段外类型 / 折扣越界 / 模型名非法 / 模型范围必选
	reqs := []dto.ChannelGroupSaveReq{
		{Name: " 大厂 A ", ChannelType: 3, SettleRate: 1, Models: "gpt-4o"}, // 重名（trim 后与 A 撞）
		{Name: "X", ChannelType: 99, SettleRate: 1, Models: "gpt-4o"},     // 号段外
		{Name: "X", ChannelType: 3, SettleRate: 0, Models: "gpt-4o"},      // 折扣下界
		{Name: "X", ChannelType: 3, SettleRate: 1001, Models: "gpt-4o"},   // 折扣上界
		{Name: "X", ChannelType: 3, SettleRate: 1, Models: "has space"},   // 模型名非法
		{Name: "X", ChannelType: 3, SettleRate: 1},                        // 模型范围必选（空 = 拒）
	}
	for i, r := range reqs {
		if err := s.Create(ctx, r, 1, "ops"); err == nil || !isValidation(err) {
			t.Fatalf("req[%d] %+v: want ValidationError, got %v", i, r, err)
		}
	}

	// 建第二组拿走类型 3
	if err := s.Create(ctx, dto.ChannelGroupSaveReq{Name: "B", ChannelType: 3, SettleRate: 1, Models: "m-b"}, 1, "ops"); err != nil {
		t.Fatalf("create B: %v", err)
	}

	// 更新 A：重名排除自身放行；改折扣/换类型（1 → 14），绑定的模板快照由
	// 级联刷新（TestChannelGroupsTemplateBinding 专测）
	if err := s.Update(ctx, dto.ChannelGroupIdReq{Id: g.Id},
		dto.ChannelGroupSaveReq{Name: "大厂 A", ChannelType: 14, SettleRate: 0.5, Models: "gpt-4o,claude-opus-4"}, 2, "ops2"); err != nil {
		t.Fatalf("update A: %v", err)
	}
	tplRates, _ = channels.GroupRateByTemplate(ctx, db)
	if tplRates[int64(tpl.Id)] != 0.5 {
		t.Fatalf("tplRates[%d] = %v, want .5", tpl.Id, tplRates[int64(tpl.Id)])
	}

	// 模型范围（分组替代类型白名单）：范围外的模型在模板侧被拒，点名报错指路分组页
	var boundA models.ChannelGroup
	if err := db.First(&boundA, g.Id).Error; err != nil {
		t.Fatalf("load bound group: %v", err)
	}
	if err := checkTypeModels(db, []models.ChannelGroup{boundA}, "gpt-4o"); err != nil {
		t.Fatalf("in-scope model: %v", err)
	}
	err = checkTypeModels(db, []models.ChannelGroup{boundA}, "o3-mini")
	if err == nil || !isValidation(err) || !strings.Contains(err.Error(), "渠道分组") {
		t.Fatalf("out-of-scope model: want group-scope error naming the page, got %v", err)
	}

	// 停用 A：视同未分组——折扣缺席、模型校验落回类型白名单
	if err := s.SetEnabled(ctx, dto.ChannelGroupStatusReq{Id: g.Id, Enabled: false}, 1, "ops"); err != nil {
		t.Fatalf("disable: %v", err)
	}
	tplRates, _ = channels.GroupRateByTemplate(ctx, db)
	if _, ok := tplRates[int64(tpl.Id)]; ok {
		t.Fatalf("disabled group's template should fall back to face value, got %v", tplRates)
	}
	disabledBound := []models.ChannelGroup{{ChannelType: 14, Enabled: false}}
	if err := checkTypeModels(db, disabledBound, "gpt-4o"); err != nil { // 类型 14 无白名单 → 自由
		t.Fatalf("disabled group falls back to unrestricted: %v", err)
	}
	if err := db.Create(&models.TypeModels{ChannelType: 14, Models: "claude-opus-4"}).Error; err != nil {
		t.Fatalf("seed whitelist: %v", err)
	}
	err = checkTypeModels(db, disabledBound, "gpt-4o")
	if err == nil || !isValidation(err) || !strings.Contains(err.Error(), "可选模型") {
		t.Fatalf("disabled group should use type whitelist, got %v", err)
	}

	// 重新启用即恢复分组价
	if err := s.SetEnabled(ctx, dto.ChannelGroupStatusReq{Id: g.Id, Enabled: true}, 1, "ops"); err != nil {
		t.Fatalf("enable: %v", err)
	}
	if tplRates, _ = channels.GroupRateByTemplate(ctx, db); tplRates[int64(tpl.Id)] != 0.5 {
		t.Fatalf("tplRates after re-enable = %v, want .5", tplRates[int64(tpl.Id)])
	}

	// 删 B：硬删（不占唯一索引），名字与类型都可复用
	var b dto.ChannelGroupView
	for _, v := range mustList(t, s, ctx) {
		if v.Name == "B" {
			b = v
		}
	}
	if err := s.Remove(ctx, dto.ChannelGroupIdReq{Id: b.Id}, 1, "ops"); err != nil {
		t.Fatalf("remove B: %v", err)
	}
	var n int64
	if err := db.Unscoped().Model(&models.ChannelGroup{}).Where("name = ?", "B").Count(&n).Error; err != nil || n != 0 {
		t.Fatalf("B rows after remove = %d err %v, want hard-deleted", n, err)
	}
	if err := s.Create(ctx, dto.ChannelGroupSaveReq{Name: "B", ChannelType: 3, SettleRate: 1, Models: "m-b2"}, 1, "ops"); err != nil {
		t.Fatalf("recreate with freed name/type: %v", err)
	}
}

func channelGroupsSvc(db *gorm.DB) *ChannelGroups {
	return &ChannelGroups{Service: service.Service{Orm: db}}
}

// 分组保存与类型级停用名单对齐：范围含「可选模型」页停用中的模型即拒——
// 范围是口径数据（模板声明经此校验），入库不得把停用名带进来；存量分组不
// 回溯，下次保存即拦（rejectDisabledModels）。
func TestChannelGroupsRejectDisabledModels(t *testing.T) {
	db := familyDB(t)
	if err := db.AutoMigrate(&models.TypeModels{}); err != nil {
		t.Fatalf("migrate type models: %v", err)
	}
	if err := db.Create(&models.TypeModels{ChannelType: 1, Models: "gpt-4o,m-off", Disabled: "m-off"}).Error; err != nil {
		t.Fatalf("seed type models: %v", err)
	}
	s := channelGroupsSvc(db)
	ctx := context.Background()

	// 范围含停用名：拒绝且不落库
	err := s.Create(ctx, dto.ChannelGroupSaveReq{Name: "口径A", ChannelType: 1, SettleRate: 1, Models: "gpt-4o,m-off"}, 1, "ops")
	if err == nil || !strings.Contains(err.Error(), "m-off") {
		t.Fatalf("范围含停用模型应点名拒绝, 得 %v", err)
	}
	var n int64
	db.Model(&models.ChannelGroup{}).Count(&n)
	if n != 0 {
		t.Fatalf("被拒的分组不得落库, 得 %d 行", n)
	}

	// 未配置停用名单的类型不受影响；干净范围照常建组
	if err := s.Create(ctx, dto.ChannelGroupSaveReq{Name: "口径B", ChannelType: 1, SettleRate: 1, Models: "gpt-4o"}, 1, "ops"); err != nil {
		t.Fatalf("干净范围应通过: %v", err)
	}
}

// 分组与模板的绑定联动：分组换类型时，绑定模板的派生快照（channel_type）
// 级联刷新、未绑定模板不动；删组时该分组从绑定集合中摘除（摘空 = ""）、
// 快照类型保留（回「未分组」语义）。多绑定模板只摘除被删的那一个。
func TestChannelGroupsTemplateBinding(t *testing.T) {
	db := familyDB(t)
	s := channelGroupsSvc(db)
	ctx := context.Background()

	if err := s.Create(ctx, dto.ChannelGroupSaveReq{Name: "G", ChannelType: 1, SettleRate: 1, Models: "g-model"}, 1, "ops"); err != nil {
		t.Fatalf("create: %v", err)
	}
	var g models.ChannelGroup
	if err := db.First(&g, "name = ?", "G").Error; err != nil {
		t.Fatalf("load group: %v", err)
	}
	// 再建一组 H（同类型）：绑 G 的模板同时绑 H，验证删组只摘一个
	if err := s.Create(ctx, dto.ChannelGroupSaveReq{Name: "H", ChannelType: 1, SettleRate: 1, Models: "h-model"}, 1, "ops"); err != nil {
		t.Fatalf("create H: %v", err)
	}
	var h models.ChannelGroup
	if err := db.First(&h, "name = ?", "H").Error; err != nil {
		t.Fatalf("load group H: %v", err)
	}
	bound := models.Template{Name: "bound", GroupIds: strconv.Itoa(g.Id) + "," + strconv.Itoa(h.Id), ChannelType: 1, PoolId: 1}
	legacy := models.Template{Name: "legacy", GroupIds: "", ChannelType: 1, PoolId: 1}
	if err := db.Create(&bound).Error; err != nil {
		t.Fatalf("seed bound template: %v", err)
	}
	if err := db.Create(&legacy).Error; err != nil {
		t.Fatalf("seed legacy template: %v", err)
	}

	// 分组换类型（1 → 24）：绑定模板的快照跟随，未绑定行保持原值
	if err := s.Update(ctx, dto.ChannelGroupIdReq{Id: g.Id},
		dto.ChannelGroupSaveReq{Name: "G", ChannelType: 24, SettleRate: 1, Models: "g-model"}, 1, "ops"); err != nil {
		t.Fatalf("update type: %v", err)
	}
	var got models.Template
	if err := db.First(&got, "id = ?", bound.Id).Error; err != nil {
		t.Fatalf("reload bound: %v", err)
	}
	if got.ChannelType != 24 || got.GroupIds != strconv.Itoa(g.Id)+","+strconv.Itoa(h.Id) {
		t.Fatalf("bound template after type move = type %d groups %q, want type 24, groups %q", got.ChannelType, got.GroupIds, strconv.Itoa(g.Id)+","+strconv.Itoa(h.Id))
	}
	var legacyRow models.Template
	if err := db.First(&legacyRow, "id = ?", legacy.Id).Error; err != nil {
		t.Fatalf("reload legacy: %v", err)
	}
	if legacyRow.ChannelType != 1 || legacyRow.GroupIds != "" {
		t.Fatalf("legacy template must keep its snapshot: type %d groups %q, want type 1 groups \"\"", legacyRow.ChannelType, legacyRow.GroupIds)
	}

	// 删组：绑定模板摘除该分组（H 保留）但快照类型保留（折扣面价 1、模型
	// 按类型白名单）
	if err := s.Remove(ctx, dto.ChannelGroupIdReq{Id: g.Id}, 1, "ops"); err != nil {
		t.Fatalf("remove: %v", err)
	}
	var after models.Template
	if err := db.First(&after, "id = ?", bound.Id).Error; err != nil {
		t.Fatalf("reload after remove: %v", err)
	}
	if after.GroupIds != strconv.Itoa(h.Id) || after.ChannelType != 24 {
		t.Fatalf("after group remove = groups %q type %d, want only %q with snapshot type 24", after.GroupIds, after.ChannelType, strconv.Itoa(h.Id))
	}
}

func mustList(t *testing.T, s *ChannelGroups, ctx context.Context) []dto.ChannelGroupView {
	t.Helper()
	out, err := s.List(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	return out
}
