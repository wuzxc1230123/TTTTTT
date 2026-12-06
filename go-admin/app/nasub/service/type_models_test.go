package service

import (
	"context"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	sdkservice "github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/dto"
)

func newTypeModelsDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(sqliteTestDSN(t)), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.TypeModels{}, &models.ChannelGroup{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func typeModelsSvc(db *gorm.DB) *TypeModels {
	return &TypeModels{Service: sdkservice.Service{Orm: db}}
}

// Save 的号段与名称校验、trim/去重、upsert 生命周期，空清单拒绝，以及
// 停用名单的收敛（子集化）与「至少留一个启用」约束。
func TestTypeModelsSaveLifecycle(t *testing.T) {
	db := newTypeModelsDB(t)
	s := typeModelsSvc(db)
	ctx := context.Background()

	// 非白名单渠道类型（号段共用 models.AllowedChannelTypes）
	if err := s.Save(ctx, dtoSave(99, "gpt-4o", ""), 1, "ops"); err == nil || !isValidation(err) {
		t.Fatalf("type 99: want ValidationError, got %v", err)
	}
	// 模型名含空白
	if err := s.Save(ctx, dtoSave(14, "claude opus", ""), 1, "ops"); err == nil || !isValidation(err) {
		t.Fatalf("space in name: want ValidationError, got %v", err)
	}
	// 模型名过长
	if err := s.Save(ctx, dtoSave(14, strings.Repeat("a", 129), ""), 1, "ops"); err == nil || !isValidation(err) {
		t.Fatalf("long name: want ValidationError, got %v", err)
	}

	// trim + 去重 + 逗号切分
	if err := s.Save(ctx, dtoSave(14, "claude-opus-4, claude-sonnet-4 ,claude-opus-4", ""), 1, "ops"); err != nil {
		t.Fatalf("save: %v", err)
	}
	var row models.TypeModels
	if err := db.Where("channel_type = ?", 14).First(&row).Error; err != nil {
		t.Fatalf("load: %v", err)
	}
	if row.Models != "claude-opus-4,claude-sonnet-4" {
		t.Fatalf("stored %q, want trimmed deduped list", row.Models)
	}

	// 停用名单：trim/去重后子集化落库（不在清单里的名字忽略），按清单序保存
	if err := s.Save(ctx, dtoSave(14, "claude-opus-4,claude-sonnet-4", " claude-sonnet-4 , gpt-4o,claude-sonnet-4"), 2, "ops2"); err != nil {
		t.Fatalf("save with disabled: %v", err)
	}
	if err := db.Where("channel_type = ?", 14).First(&row).Error; err != nil {
		t.Fatalf("load: %v", err)
	}
	if row.Disabled != "claude-sonnet-4" {
		t.Fatalf("stored disabled %q, want subset in list order", row.Disabled)
	}
	if row.Models != "claude-opus-4,claude-sonnet-4" {
		t.Fatalf("stored %q, want full list unchanged", row.Models)
	}

	// List 回视图（含停用）
	list, err := s.List()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 1 || list[0].ChannelType != 14 || list[0].Models != "claude-opus-4,claude-sonnet-4" || list[0].Disabled != "claude-sonnet-4" {
		t.Fatalf("list = %+v, want the one row with disabled", list)
	}

	// 全部停用被拒：至少留一个启用中的模型（清单不删除，停用是唯一「移出」手段）
	if err := s.Save(ctx, dtoSave(14, "claude-opus-4,claude-sonnet-4", "claude-opus-4,claude-sonnet-4"), 1, "ops"); err == nil || !isValidation(err) {
		t.Fatalf("disable-all: want ValidationError, got %v", err)
	}
	// 停用名单里的名字不合法同样被拒（与清单同一条校验）
	if err := s.Save(ctx, dtoSave(14, "claude-opus-4,claude-sonnet-4", "claude opus"), 1, "ops"); err == nil || !isValidation(err) {
		t.Fatalf("invalid disabled name: want ValidationError, got %v", err)
	}

	// 再存 = 更新（不叠行）：启用回来即停用集清空
	if err := s.Save(ctx, dtoSave(14, "claude-haiku", ""), 2, "ops2"); err != nil {
		t.Fatalf("update: %v", err)
	}
	var count int64
	if err := db.Model(&models.TypeModels{}).Where("channel_type = ?", 14).Count(&count).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 1 {
		t.Fatalf("rows for type 14: %d, want 1", count)
	}
	if err := db.Where("channel_type = ?", 14).First(&row).Error; err != nil {
		t.Fatalf("load: %v", err)
	}
	if row.Models != "claude-haiku" || row.Disabled != "" {
		t.Fatalf("row not updated in place: models=%q disabled=%q", row.Models, row.Disabled)
	}

	// 空清单被拒：「解除限制」已下线，已配置的类型必须保留可选模型
	if err := s.Save(ctx, dtoSave(14, "  ", ""), 1, "ops"); err == nil || !isValidation(err) {
		t.Fatalf("empty save: want ValidationError, got %v", err)
	}
	// 拒绝不清行：原配置原样保留
	var kept models.TypeModels
	if err := db.Where("channel_type = ?", 14).First(&kept).Error; err != nil {
		t.Fatalf("row vanished after empty save: %v", err)
	}
	if kept.Models != "claude-haiku" {
		t.Fatalf("kept %q, want the prior list", kept.Models)
	}
}

// 超过上限的清单被拒（一条就够造出 201 个名字）。
func TestTypeModelsSaveCap(t *testing.T) {
	db := newTypeModelsDB(t)
	s := typeModelsSvc(db)
	names := make([]string, 201)
	for i := range names {
		names[i] = "m" + itoa(i)
	}
	if err := s.Save(context.Background(), dtoSave(1, strings.Join(names, ","), ""), 1, "ops"); err == nil || !isValidation(err) {
		t.Fatalf("201 models: want ValidationError, got %v", err)
	}
}

// checkTypeModels 三态（停用组/未绑定回落类型白名单）：未配置放行、子集放行、
// 越界拒绝（点名第一个越界者）；两条口径都先把类型级停用模型摘出去。
// bound 一律传停用组——验证白名单回落路径。
func TestCheckTypeModels(t *testing.T) {
	db := newTypeModelsDB(t)
	disabledGroup := func(channelType int) models.ChannelGroup {
		return models.ChannelGroup{ChannelType: channelType, Enabled: false}
	}

	// 未配置：自由
	if err := checkTypeModels(db, []models.ChannelGroup{disabledGroup(1)}, "anything,at-all"); err != nil {
		t.Fatalf("unrestricted: %v", err)
	}
	// 空清单行 = 不限
	if err := db.Create(&models.TypeModels{ChannelType: 1, Models: ""}).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	if err := checkTypeModels(db, []models.ChannelGroup{disabledGroup(1)}, "anything"); err != nil {
		t.Fatalf("empty whitelist: %v", err)
	}
	// 有配置：子集放行（claude-sonnet-4 停用，其余启用）
	if err := db.Create(&models.TypeModels{ChannelType: 14, Models: "claude-opus-4,claude-sonnet-4", Disabled: "claude-sonnet-4"}).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	if err := checkTypeModels(db, []models.ChannelGroup{disabledGroup(14)}, "claude-opus-4"); err != nil {
		t.Fatalf("subset: %v", err)
	}
	// 停用的模型：白名单口径下拒（点名 + 指路「可选模型」页）
	err := checkTypeModels(db, []models.ChannelGroup{disabledGroup(14)}, "claude-opus-4,claude-sonnet-4")
	if err == nil || !isValidation(err) {
		t.Fatalf("disabled model: want ValidationError, got %v", err)
	}
	if !strings.Contains(err.Error(), "claude-sonnet-4") || !strings.Contains(err.Error(), "停用") {
		t.Fatalf("error should name the disabled model, got %v", err)
	}
	// 越界：拒
	err = checkTypeModels(db, []models.ChannelGroup{disabledGroup(14)}, "claude-opus-4,gpt-4o")
	if err == nil || !isValidation(err) {
		t.Fatalf("outside: want ValidationError, got %v", err)
	}
	if !strings.Contains(err.Error(), "gpt-4o") {
		t.Fatalf("error should name the offending model, got %v", err)
	}

	// 启用分组：分组范围替代类型白名单，但类型级停用仍然拦截
	if err := db.Create(&models.ChannelGroup{Name: "g-check", ChannelType: 14, SettleRate: 1, Models: "claude-opus-4,claude-sonnet-4", Enabled: true}).Error; err != nil {
		t.Fatalf("seed group: %v", err)
	}
	var bound models.ChannelGroup
	if err := db.Where("name = ?", "g-check").First(&bound).Error; err != nil {
		t.Fatalf("load bound: %v", err)
	}
	if err := checkTypeModels(db, []models.ChannelGroup{bound}, "claude-opus-4"); err != nil {
		t.Fatalf("in group scope: %v", err)
	}
	// 模型在分组范围内、但被类型级停用：拒，指路「可选模型」页
	err = checkTypeModels(db, []models.ChannelGroup{bound}, "claude-sonnet-4")
	if err == nil || !isValidation(err) || !strings.Contains(err.Error(), "可选模型") {
		t.Fatalf("type-disabled in group scope: want disabled error, got %v", err)
	}
	err = checkTypeModels(db, []models.ChannelGroup{bound}, "gpt-4o")
	if err == nil || !isValidation(err) || !strings.Contains(err.Error(), "渠道分组") {
		t.Fatalf("out of group scope: want group-scope error, got %v", err)
	}
	// 停用同名语义的另一个组：落回白名单（claude-opus-4 未停用 → 放行）
	if err := checkTypeModels(db, []models.ChannelGroup{{ChannelType: 14, Enabled: false}}, "claude-opus-4"); err != nil {
		t.Fatalf("disabled bound falls back to whitelist: %v", err)
	}
}

func dtoSave(channelType int, models, disabled string) dto.TypeModelsSaveReq {
	return dto.TypeModelsSaveReq{ChannelType: channelType, Models: models, Disabled: disabled}
}

func isValidation(err error) bool {
	_, ok := err.(ValidationError)
	return ok
}
