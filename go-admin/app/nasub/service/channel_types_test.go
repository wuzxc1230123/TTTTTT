package service

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/go-admin-team/go-admin-core/v2/logger"
	"github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/dto"
)

// seedChannelTypes 给测试库装上分类目录表并播种既有 9 类——生产里由迁移
// （1826000000000 + 1826100000000）完成，测试里各 DB 助手按需调用。
// value/name 与迁移播种清单逐字一致。
func seedChannelTypes(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := db.AutoMigrate(&models.ChannelType{}); err != nil {
		t.Fatalf("migrate channel types: %v", err)
	}
	seed := []models.ChannelType{
		{Value: "anthropic", Name: "Anthropic", Sort: 1, Enabled: true},
		{Value: "openai", Name: "OpenAI", Sort: 2, Enabled: true},
		{Value: "ai_studio", Name: "Google AI Studio", Sort: 3, Enabled: true},
		{Value: "awsb", Name: "AWS Bedrock", Sort: 4, Enabled: true},
		{Value: "azure", Name: "Azure OpenAI", Sort: 5, Enabled: true},
		{Value: "azure_claude", Name: "Azure Claude", Sort: 6, Enabled: true},
		{Value: "vertexai", Name: "Vertex AI Gemini", Sort: 7, Enabled: true},
		{Value: "vertexai_claude", Name: "Vertex AI Claude", Sort: 8, Enabled: true},
		{Value: "awsb_proxy", Name: "Claude 代理 (api.aws) · 新版", Sort: 9, Enabled: true},
	}
	for i := range seed {
		if err := db.Create(&seed[i]).Error; err != nil {
			t.Fatalf("seed channel type %s: %v", seed[i].Value, err)
		}
	}
}

func channelTypeSvc(db *gorm.DB) *ChannelTypes {
	return &ChannelTypes{Service: service.Service{Orm: db, Log: logger.NewHelper(logger.DefaultLogger)}}
}

func channelTypeDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:channel-type-%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.ChannelType{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// 渠道分类目录：清单全量按 sort 排序、新建（value 格式/唯一/排序追加）、
// 改名与类型码（value 锁定）、启停。
func TestChannelTypeLifecycle(t *testing.T) {
	db := channelTypeDB(t)
	seedChannelTypes(t, db)
	s := channelTypeSvc(db)
	ctx := context.Background()

	// 清单：全量（含未来会停用的），按 sort,id
	var list []dto.ChannelTypeView
	if err := s.List(ctx, &list); err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 9 || list[0].Value != "anthropic" || list[8].Value != "awsb_proxy" {
		t.Fatalf("list = %d rows, first=%s last=%s", len(list), list[0].Value, list[len(list)-1].Value)
	}

	// 新建：sort 排到末尾；value 归一 trim
	view, err := s.Add(ctx, dto.ChannelTypeControl{Value: " deepseek ", Name: "DeepSeek"}, 9)
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	if view.Value != "deepseek" || view.Sort != 10 || !view.Enabled {
		t.Fatalf("added = %+v, want value=deepseek sort=10 enabled", view)
	}

	// 新建拒绝：空标识 / 格式 / 重复 / 空显示名 / 超长显示名
	bad := []struct {
		name string
		req  dto.ChannelTypeControl
		want string
	}{
		{"空标识", dto.ChannelTypeControl{Value: "  ", Name: "X"}, "请填写分类标识"},
		{"大写标识", dto.ChannelTypeControl{Value: "DeepSeek", Name: "X"}, "分类标识须为小写字母开头"},
		{"数字开头", dto.ChannelTypeControl{Value: "9type", Name: "X"}, "分类标识须为小写字母开头"},
		{"非法字符", dto.ChannelTypeControl{Value: "a-b", Name: "X"}, "分类标识须为小写字母开头"},
		{"标识超长", dto.ChannelTypeControl{Value: strings.Repeat("a", 33), Name: "X"}, "分类标识须为小写字母开头"},
		{"标识重复", dto.ChannelTypeControl{Value: "openai", Name: "X"}, "分类标识已存在"},
		{"空显示名", dto.ChannelTypeControl{Value: "zhipu", Name: "  "}, "请填写显示名"},
		{"显示名超长", dto.ChannelTypeControl{Value: "zhipu", Name: strings.Repeat("名", 65)}, "请填写显示名"},
	}
	for _, tc := range bad {
		_, err := s.Add(ctx, tc.req, 1)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want containing %q", tc.name, err, tc.want)
		}
	}

	// 修改：只动显示名，value 不变
	if err := s.Update(ctx, view.Id, dto.ChannelTypeControl{Value: "changed", Name: " DeepSeek 官方 "}, 2); err != nil {
		t.Fatalf("update: %v", err)
	}
	var row models.ChannelType
	if err := db.First(&row, "id = ?", view.Id).Error; err != nil {
		t.Fatalf("get row: %v", err)
	}
	if row.Value != "deepseek" || row.Name != "DeepSeek 官方" || row.UpdateBy != 2 {
		t.Fatalf("row after update = %+v", row)
	}

	// 修改拒绝：空名 / 不存在的行
	if err := s.Update(ctx, view.Id, dto.ChannelTypeControl{Name: ""}, 2); err == nil || !strings.Contains(err.Error(), "请填写显示名") {
		t.Fatalf("empty name update: %v", err)
	}
	if err := s.Update(ctx, 99999, dto.ChannelTypeControl{Name: "x"}, 2); err == nil || !strings.Contains(err.Error(), "渠道分类不存在或已删除") {
		t.Fatalf("update missing: %v", err)
	}

	// 启停：停用后 EnabledValues 不含它，AllValues 仍含；启用恢复
	if err := s.SetStatus(ctx, view.Id, false, 3); err != nil {
		t.Fatalf("disable: %v", err)
	}
	enabled, _ := EnabledValues(ctx, db)
	all, _ := AllValues(ctx, db)
	if containsString(enabled, "deepseek") || !containsString(all, "deepseek") {
		t.Fatalf("after disable: enabled=%v all=%v", enabled, all)
	}
	if err := s.SetStatus(ctx, view.Id, true, 3); err != nil {
		t.Fatalf("enable: %v", err)
	}
	enabled, _ = EnabledValues(ctx, db)
	if !containsString(enabled, "deepseek") {
		t.Fatalf("after enable: enabled=%v", enabled)
	}
	if err := s.SetStatus(ctx, 99999, false, 3); err == nil || !strings.Contains(err.Error(), "渠道分类不存在或已删除") {
		t.Fatalf("status missing: %v", err)
	}
}

// 类型码：新建可带、修改可补；负数拒绝；view 回带。
func TestChannelTypeCode(t *testing.T) {
	db := channelTypeDB(t)
	s := channelTypeSvc(db)
	ctx := context.Background()

	view, err := s.Add(ctx, dto.ChannelTypeControl{Value: "moonshot", Name: "Moonshot", TypeCode: 99}, 3)
	if err != nil {
		t.Fatalf("add with code: %v", err)
	}
	if view.TypeCode != 99 {
		t.Fatalf("view code = %d, want 99", view.TypeCode)
	}
	if err := s.Update(ctx, view.Id, dto.ChannelTypeControl{Name: "月之暗面", TypeCode: 0}, 3); err != nil {
		t.Fatalf("update clears code: %v", err)
	}
	var row models.ChannelType
	if err := db.Where("id = ?", view.Id).First(&row).Error; err != nil {
		t.Fatalf("load row: %v", err)
	}
	if row.TypeCode != 0 {
		t.Fatalf("cleared code = %d, want 0（0 = 未配置是合法态）", row.TypeCode)
	}
	if err := s.Update(ctx, view.Id, dto.ChannelTypeControl{Name: "月之暗面", TypeCode: -1}, 3); err == nil ||
		!strings.Contains(err.Error(), "类型码须为 0 或正整数") {
		t.Fatalf("negative code: err = %v", err)
	}
}

func containsString(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}
