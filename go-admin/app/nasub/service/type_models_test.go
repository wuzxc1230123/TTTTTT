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

// Save 的号段与名称校验、trim/去重、upsert 生命周期，以及空清单拒绝。
func TestTypeModelsSaveLifecycle(t *testing.T) {
	db := newTypeModelsDB(t)
	s := typeModelsSvc(db)
	ctx := context.Background()

	// 非白名单渠道类型（号段共用 models.AllowedChannelTypes）
	if err := s.Save(ctx, dtoSave(99, "gpt-4o"), 1, "ops"); err == nil || !isValidation(err) {
		t.Fatalf("type 99: want ValidationError, got %v", err)
	}
	// 模型名含空白
	if err := s.Save(ctx, dtoSave(14, "claude opus"), 1, "ops"); err == nil || !isValidation(err) {
		t.Fatalf("space in name: want ValidationError, got %v", err)
	}
	// 模型名过长
	if err := s.Save(ctx, dtoSave(14, strings.Repeat("a", 129)), 1, "ops"); err == nil || !isValidation(err) {
		t.Fatalf("long name: want ValidationError, got %v", err)
	}

	// trim + 去重 + 逗号切分
	if err := s.Save(ctx, dtoSave(14, "claude-opus-4, claude-sonnet-4 ,claude-opus-4"), 1, "ops"); err != nil {
		t.Fatalf("save: %v", err)
	}
	var row models.TypeModels
	if err := db.Where("channel_type = ?", 14).First(&row).Error; err != nil {
		t.Fatalf("load: %v", err)
	}
	if row.Models != "claude-opus-4,claude-sonnet-4" {
		t.Fatalf("stored %q, want trimmed deduped list", row.Models)
	}

	// 再存 = 更新（不叠行）
	if err := s.Save(ctx, dtoSave(14, "claude-haiku"), 2, "ops2"); err != nil {
		t.Fatalf("update: %v", err)
	}
	var count int64
	if err := db.Model(&models.TypeModels{}).Where("channel_type = ?", 14).Count(&count).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 1 {
		t.Fatalf("rows for type 14: %d, want 1", count)
	}
	if row.Models == "claude-haiku" {
		t.Fatal("row was not updated in place")
	}

	// List 回视图
	list, err := s.List()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 1 || list[0].ChannelType != 14 || list[0].Models != "claude-haiku" {
		t.Fatalf("list = %+v, want the one updated row", list)
	}

	// 空清单被拒：「解除限制」已下线，已配置的类型必须保留可选模型
	if err := s.Save(ctx, dtoSave(14, "  "), 1, "ops"); err == nil || !isValidation(err) {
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
	if err := s.Save(context.Background(), dtoSave(1, strings.Join(names, ",")), 1, "ops"); err == nil || !isValidation(err) {
		t.Fatalf("201 models: want ValidationError, got %v", err)
	}
}

// checkTypeModels 三态（停用组/未绑定回落类型白名单）：未配置放行、子集放行、
// 越界拒绝（点名第一个越界者）。bound 一律传停用组——验证白名单回落路径。
func TestCheckTypeModels(t *testing.T) {
	db := newTypeModelsDB(t)
	disabled := func(channelType int) models.ChannelGroup {
		return models.ChannelGroup{ChannelType: channelType, Enabled: false}
	}

	// 未配置：自由
	if err := checkTypeModels(db, disabled(1), "anything,at-all"); err != nil {
		t.Fatalf("unrestricted: %v", err)
	}
	// 空清单行 = 不限
	if err := db.Create(&models.TypeModels{ChannelType: 1, Models: ""}).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	if err := checkTypeModels(db, disabled(1), "anything"); err != nil {
		t.Fatalf("empty whitelist: %v", err)
	}
	// 有配置：子集放行
	if err := db.Create(&models.TypeModels{ChannelType: 14, Models: "claude-opus-4,claude-sonnet-4"}).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	if err := checkTypeModels(db, disabled(14), "claude-sonnet-4,claude-opus-4,claude-sonnet-4"); err != nil {
		t.Fatalf("subset: %v", err)
	}
	// 越界：拒
	err := checkTypeModels(db, disabled(14), "claude-opus-4,gpt-4o")
	if err == nil || !isValidation(err) {
		t.Fatalf("outside: want ValidationError, got %v", err)
	}
	if !strings.Contains(err.Error(), "gpt-4o") {
		t.Fatalf("error should name the offending model, got %v", err)
	}

	// 启用分组：分组范围替代类型白名单
	if err := db.Create(&models.ChannelGroup{Name: "g-check", ChannelType: 14, SettleRate: 1, Models: "claude-opus-4", Enabled: true}).Error; err != nil {
		t.Fatalf("seed group: %v", err)
	}
	var bound models.ChannelGroup
	if err := db.Where("name = ?", "g-check").First(&bound).Error; err != nil {
		t.Fatalf("load bound: %v", err)
	}
	if err := checkTypeModels(db, bound, "claude-opus-4"); err != nil {
		t.Fatalf("in group scope: %v", err)
	}
	err = checkTypeModels(db, bound, "gpt-4o")
	if err == nil || !isValidation(err) || !strings.Contains(err.Error(), "渠道分组") {
		t.Fatalf("out of group scope: want group-scope error, got %v", err)
	}
	// 停用同名语义的另一个组：落回白名单（claude 在白名单内 → 放行）
	if err := checkTypeModels(db, models.ChannelGroup{ChannelType: 14, Enabled: false}, "claude-opus-4"); err != nil {
		t.Fatalf("disabled bound falls back to whitelist: %v", err)
	}
}

func dtoSave(channelType int, models string) dto.TypeModelsSaveReq {
	return dto.TypeModelsSaveReq{ChannelType: channelType, Models: models}
}

func isValidation(err error) bool {
	_, ok := err.(ValidationError)
	return ok
}
