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

func modelConfigDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:model-config-%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.ModelConfig{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// BatchAdd 校验启用目录：装上分类目录并播种既有 8 类
	seedChannelTypes(t, db)
	return db
}

func modelConfigSvc(db *gorm.DB) *ModelConfigs {
	// 带 logger：失败路径打的是真实 DB 错误，而不是 nil Helper 的 panic
	// （panic 会把诊断信息整个吞掉）。
	return &ModelConfigs{Service: service.Service{Orm: db, Log: logger.NewHelper(logger.DefaultLogger)}}
}

// 模型配置：批量添加（去空/去重/跳过已存在，回执带计数）、列表过滤
// （类型/关键词/状态/升序/分页）、批量启停（行内 = ids 一个）。目录不做
// 删除——停用即撤出默认名单，行还在。
func TestModelConfigLifecycle(t *testing.T) {
	db := modelConfigDB(t)
	s := modelConfigSvc(db)
	ctx := context.Background()

	// 批量添加：去空行、请求内去重；已存在的跳过并计数。
	first, err := s.BatchAdd(ctx, dto.ModelConfigBatchAddReq{
		ChannelType: "anthropic",
		Names:       []string{" claude-opus-4-5 ", "", "claude-haiku-4-5", "claude-opus-4-5"},
	}, 1)
	if err != nil {
		t.Fatalf("batch add first: %v", err)
	}
	if first.Added != 2 || first.Skipped != 0 {
		t.Fatalf("first = %+v, want added 2 skipped 0", first)
	}
	again, err := s.BatchAdd(ctx, dto.ModelConfigBatchAddReq{
		ChannelType: "anthropic",
		Names:       []string{"claude-opus-4-5", "claude-sonnet-4-5"},
	}, 1)
	if err != nil {
		t.Fatalf("batch add again: %v", err)
	}
	if again.Added != 1 || again.Skipped != 1 {
		t.Fatalf("again = %+v, want added 1 skipped 1", again)
	}

	// 表单校验：类型必填且在白名单内；空名单拒；单名超长拒；一批超量拒。
	if _, err = s.BatchAdd(ctx, dto.ModelConfigBatchAddReq{Names: []string{"m"}}, 1); err == nil {
		t.Fatalf("empty channel type accepted")
	}
	if _, err = s.BatchAdd(ctx, dto.ModelConfigBatchAddReq{ChannelType: "openrouter", Names: []string{"m"}}, 1); err == nil {
		t.Fatalf("off-whitelist channel type accepted")
	}
	if _, err = s.BatchAdd(ctx, dto.ModelConfigBatchAddReq{ChannelType: "anthropic"}, 1); err == nil {
		t.Fatalf("empty names accepted")
	}
	if _, err = s.BatchAdd(ctx, dto.ModelConfigBatchAddReq{
		ChannelType: "anthropic", Names: []string{strings.Repeat("长", modelNameMax+1)},
	}, 1); err == nil {
		t.Fatalf("over-long model name accepted")
	}
	over := make([]string, modelBatchMax+1)
	for i := range over {
		over[i] = fmt.Sprintf("m-%03d", i)
	}
	if _, err = s.BatchAdd(ctx, dto.ModelConfigBatchAddReq{ChannelType: "anthropic", Names: over}, 1); err == nil {
		t.Fatalf("over-batch accepted")
	}

	// 列表：模型名升序；keyword 模糊；状态过滤；类型互不串。
	if _, err = s.BatchAdd(ctx, dto.ModelConfigBatchAddReq{
		ChannelType: "vertexai_claude", Names: []string{"claude-opus-4-5", "claude-3-7-sonnet"},
	}, 1); err != nil {
		t.Fatalf("batch add other type: %v", err)
	}
	var list []dto.ModelConfigView
	var count int64
	if err = s.List(ctx, dto.ModelConfigGetPageReq{ChannelType: "anthropic"}, &list, &count); err != nil {
		t.Fatalf("list anthropic: %v", err)
	}
	if count != 3 || list[0].Model != "claude-haiku-4-5" || list[2].Model != "claude-sonnet-4-5" {
		t.Fatalf("list = %+v count %d, want 3 in name order", list, count)
	}
	if err = s.List(ctx, dto.ModelConfigGetPageReq{ChannelType: "anthropic", Keyword: "opus"}, &list, &count); err != nil {
		t.Fatalf("list keyword: %v", err)
	}
	if count != 1 || list[0].Model != "claude-opus-4-5" {
		t.Fatalf("keyword list = %+v count %d, want only opus", list, count)
	}

	// 启停：停用撤出 enabled 名单；单条启停走同一入口；全量口径下停用行仍在。
	if err = s.List(ctx, dto.ModelConfigGetPageReq{ChannelType: "anthropic"}, &list, &count); err != nil {
		t.Fatalf("list for ids: %v", err)
	}
	ids := []int{list[0].Id, list[1].Id, list[2].Id}
	if err = s.SetStatus(ctx, ids[:2], false, 2); err != nil {
		t.Fatalf("disable two: %v", err)
	}
	if err = s.List(ctx, dto.ModelConfigGetPageReq{ChannelType: "anthropic", Status: "enabled"}, &list, &count); err != nil {
		t.Fatalf("list enabled: %v", err)
	}
	if count != 1 || list[0].Model != "claude-sonnet-4-5" {
		t.Fatalf("enabled list = %+v count %d, want only sonnet", list, count)
	}
	if err = s.List(ctx, dto.ModelConfigGetPageReq{ChannelType: "anthropic", Status: "disabled"}, &list, &count); err != nil {
		t.Fatalf("list disabled: %v", err)
	}
	if count != 2 {
		t.Fatalf("disabled list count = %d, want 2", count)
	}
	if err = s.SetStatus(ctx, ids[:1], true, 2); err != nil {
		t.Fatalf("enable one: %v", err)
	}
	if err = s.List(ctx, dto.ModelConfigGetPageReq{ChannelType: "anthropic"}, &list, &count); err != nil || count != 3 {
		t.Fatalf("all list = %+v count %d, want 3 (no delete)", list, count)
	}

	// 启停的拒绝面：空 ids 拒；不存在的 id 全不命中拒。
	if err = s.SetStatus(ctx, nil, true, 2); err == nil {
		t.Fatalf("empty ids accepted")
	}
	if err = s.SetStatus(ctx, []int{999}, true, 2); err == nil {
		t.Fatalf("missing id accepted")
	}

	// 分页：一页装不下的目录按名升序翻页。
	names := make([]string, 0, 25)
	for i := 0; i < 25; i++ {
		names = append(names, fmt.Sprintf("gpt-%02d", i))
	}
	if _, err = s.BatchAdd(ctx, dto.ModelConfigBatchAddReq{ChannelType: "openai", Names: names}, 1); err != nil {
		t.Fatalf("batch add openai: %v", err)
	}
	req := dto.ModelConfigGetPageReq{ChannelType: "openai"}
	req.PageIndex, req.PageSize = 2, 10
	if err = s.List(ctx, req, &list, &count); err != nil {
		t.Fatalf("list page: %v", err)
	}
	if count != 25 || len(list) != 10 || list[0].Model != "gpt-10" {
		t.Fatalf("page 2 = %+v count %d, want gpt-10..gpt-19", list, count)
	}
}
