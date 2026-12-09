package service

import (
	"context"
	"fmt"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/go-admin-team/go-admin-core/v2/logger"
	"github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/dto"
)

func discountDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:discount-%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.DiscountGroup{}, &models.DiscountGroupItem{}, &models.ModelConfig{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// 明细的行序与折扣项校验都以分类目录为准
	seedChannelTypes(t, db)
	return db
}

func discountSvc(db *gorm.DB) *DiscountGroup {
	return &DiscountGroup{Service: service.Service{Orm: db, Log: logger.NewHelper(logger.DefaultLogger)}}
}

func mustCreateGroup(t *testing.T, s *DiscountGroup, name string) *dto.DiscountGroupView {
	t.Helper()
	view, err := s.Create(context.Background(), dto.DiscountGroupControl{Name: name}, 1, "tester")
	if err != nil {
		t.Fatalf("create group %q: %v", name, err)
	}
	return view
}

func ratePtr(v float64) *float64 { return &v }

// TestDiscountGroupCreateAndUpdate 建组收名字与备注性数值（优先级/权重）且
// 重名拒绝；改名与改数值走 Update，撞别人名字同样拒绝，改回自己现名放行，
// 越界数值拒绝。
func TestDiscountGroupCreateAndUpdate(t *testing.T) {
	s := discountSvc(discountDB(t))
	ctx := context.Background()

	mustCreateGroup(t, s, "低价组")
	if _, err := s.Create(ctx, dto.DiscountGroupControl{Name: "低价组"}, 1, "tester"); err == nil {
		t.Fatal("duplicate name should be rejected")
	}
	if _, err := s.Create(ctx, dto.DiscountGroupControl{Name: "  "}, 1, "tester"); err == nil {
		t.Fatal("blank name should be rejected")
	}
	if _, err := s.Create(ctx, dto.DiscountGroupControl{Name: string(make([]rune, 65))}, 1, "tester"); err == nil {
		t.Fatal("65-rune name should be rejected")
	}
	for _, bad := range []dto.DiscountGroupControl{
		{Name: "越界组", Priority: -1},
		{Name: "越界组", Priority: models.DiscountGroupNumberMax + 1},
		{Name: "越界组", Weight: -1},
		{Name: "越界组", Weight: models.DiscountGroupNumberMax + 1},
	} {
		if _, err := s.Create(ctx, bad, 1, "tester"); err == nil {
			t.Fatalf("out-of-range numbers %+v should be rejected", bad)
		}
	}

	g, err := s.Create(ctx, dto.DiscountGroupControl{Name: "华东组", Priority: 10, Weight: 30}, 1, "tester")
	if err != nil {
		t.Fatalf("create group: %v", err)
	}
	if g.Priority != 10 || g.Weight != 30 {
		t.Fatalf("create view numbers = (%d, %d), want (10, 30)", g.Priority, g.Weight)
	}
	if err := s.Update(ctx, g.Id, dto.DiscountGroupControl{Name: "低价组"}, 1, "tester"); err == nil {
		t.Fatal("rename onto an existing name should be rejected")
	}
	// 改回自己现名、同时改数值：现名放行，数值跟着落库
	if err := s.Update(ctx, g.Id, dto.DiscountGroupControl{Name: "华东组", Priority: 20, Weight: 40}, 1, "tester"); err != nil {
		t.Fatalf("rename to the same name should pass: %v", err)
	}
	var after models.DiscountGroup
	if err := s.Orm.WithContext(ctx).First(&after, "id = ?", g.Id).Error; err != nil {
		t.Fatalf("reload group: %v", err)
	}
	if after.Priority != 20 || after.Weight != 40 {
		t.Fatalf("stored numbers = (%d, %d), want (20, 40)", after.Priority, after.Weight)
	}
	if err := s.Update(ctx, g.Id, dto.DiscountGroupControl{Name: "孤组", Priority: -1}, 1, "tester"); err == nil {
		t.Fatal("update with out-of-range numbers should be rejected")
	}
	if err := s.Update(ctx, 999, dto.DiscountGroupControl{Name: "孤组"}, 1, "tester"); err == nil {
		t.Fatal("update a missing group should be rejected")
	}
}

// TestDiscountGroupListFilters 名称模糊与状态过滤，id 正序分页。
func TestDiscountGroupListFilters(t *testing.T) {
	s := discountSvc(discountDB(t))
	ctx := context.Background()
	mustCreateGroup(t, s, "低价组")
	mustCreateGroup(t, s, "华东一组")
	off := mustCreateGroup(t, s, "停用组")
	if err := s.SetStatus(ctx, off.Id, false, 1, "tester"); err != nil {
		t.Fatalf("disable: %v", err)
	}

	var list []dto.DiscountGroupView
	var count int64
	if err := s.List(ctx, dto.DiscountGroupGetPageReq{}, &list, &count); err != nil {
		t.Fatalf("list all: %v", err)
	}
	if count != 3 || len(list) != 3 {
		t.Fatalf("list all = %d/%d, want 3/3", len(list), count)
	}
	if list[0].Id > list[1].Id {
		t.Fatalf("list not id-ascending: %d then %d", list[0].Id, list[1].Id)
	}

	list, count = nil, 0
	if err := s.List(ctx, dto.DiscountGroupGetPageReq{Name: "华东"}, &list, &count); err != nil {
		t.Fatalf("list by name: %v", err)
	}
	if count != 1 || list[0].Name != "华东一组" {
		t.Fatalf("name filter = %v (%d), want 华东一组", list, count)
	}

	list, count = nil, 0
	if err := s.List(ctx, dto.DiscountGroupGetPageReq{Status: "disabled"}, &list, &count); err != nil {
		t.Fatalf("list disabled: %v", err)
	}
	if count != 1 || list[0].Name != "停用组" {
		t.Fatalf("disabled filter = %v (%d), want 停用组", list, count)
	}
}

// TestDiscountGroupDetailsUnion 明细是并集：组内已设折扣的项在前（带值），
// 目录启用模型补后（rate = null）；目录里停用的模型不出现在无折扣段，但
// 组内设过折扣的停用模型仍要出现。
func TestDiscountGroupDetailsUnion(t *testing.T) {
	db := discountDB(t)
	s := discountSvc(db)
	ctx := context.Background()

	dir := []models.ModelConfig{
		{ChannelType: "anthropic", Name: "claude-opus-4-5", Enabled: true},
		{ChannelType: "anthropic", Name: "claude-sonnet-4", Enabled: true},
		{ChannelType: "anthropic", Name: "claude-haiku-3", Enabled: false}, // 停用目录项
		{ChannelType: "openai", Name: "gpt-5.2", Enabled: true},
	}
	for i := range dir {
		dir[i].CreateBy = 1
		if err := db.Create(&dir[i]).Error; err != nil {
			t.Fatalf("seed dir: %v", err)
		}
	}

	g := mustCreateGroup(t, s, "低价组")
	items := []dto.DiscountGroupDetailsSaveItem{
		{ChannelType: "openai", Model: "gpt-5.2", Rate: 0.8},
		{ChannelType: "anthropic", Model: "claude-haiku-3", Rate: 1}, // 目录停用但组内设折扣
	}
	if err := s.SaveDetails(ctx, g.Id, items, 1, "tester"); err != nil {
		t.Fatalf("save details: %v", err)
	}

	view, err := s.Details(ctx, g.Id)
	if err != nil {
		t.Fatalf("details: %v", err)
	}
	type line struct {
		ct, model string
		rate      *float64
	}
	var got []line
	for _, it := range view.Items {
		got = append(got, line{it.ChannelType, it.Model, it.Rate})
	}
	want := []line{
		// anthropic：已设折扣在前（含目录停用的），启用目录项补后
		{"anthropic", "claude-haiku-3", ratePtr(1)},
		{"anthropic", "claude-opus-4-5", nil},
		{"anthropic", "claude-sonnet-4", nil},
		// openai：目录里唯一模型已设折扣，无补后段
		{"openai", "gpt-5.2", ratePtr(0.8)},
	}
	if len(got) != len(want) {
		t.Fatalf("details lines = %d, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		g := got[i]
		if g.ct != w.ct || g.model != w.model {
			t.Fatalf("line %d = %s/%s, want %s/%s", i, g.ct, g.model, w.ct, w.model)
		}
		if (g.rate == nil) != (w.rate == nil) || (g.rate != nil && *g.rate != *w.rate) {
			t.Fatalf("line %d (%s/%s) rate = %v, want %v", i, g.ct, g.model, g.rate, w.rate)
		}
	}
}

// TestDiscountGroupSaveDetailsReplace 整批替换：后保存者为准——第二次保存
// 覆盖第一次的集合，清空（空集）删光整组；空集保存不算错。
func TestDiscountGroupSaveDetailsReplace(t *testing.T) {
	s := discountSvc(discountDB(t))
	ctx := context.Background()
	g := mustCreateGroup(t, s, "低价组")

	first := []dto.DiscountGroupDetailsSaveItem{
		{ChannelType: "openai", Model: "gpt-5.2", Rate: 1},
		{ChannelType: "openai", Model: "gpt-5.2-mini", Rate: 0.5},
	}
	if err := s.SaveDetails(ctx, g.Id, first, 1, "tester"); err != nil {
		t.Fatalf("save first: %v", err)
	}
	second := []dto.DiscountGroupDetailsSaveItem{
		{ChannelType: "openai", Model: "gpt-5.2", Rate: 0.8},
	}
	if err := s.SaveDetails(ctx, g.Id, second, 1, "tester"); err != nil {
		t.Fatalf("save second: %v", err)
	}
	view, err := s.Details(ctx, g.Id)
	if err != nil {
		t.Fatalf("details: %v", err)
	}
	var setLines int
	for _, it := range view.Items {
		if it.Rate != nil {
			setLines++
			if it.Model != "gpt-5.2" || *it.Rate != 0.8 {
				t.Fatalf("stale line after replace: %s = %v", it.Model, *it.Rate)
			}
		}
	}
	if setLines != 1 {
		t.Fatalf("set lines after replace = %d, want 1", setLines)
	}

	if err := s.SaveDetails(ctx, g.Id, nil, 1, "tester"); err != nil {
		t.Fatalf("save empty: %v", err)
	}
	view, err = s.Details(ctx, g.Id)
	if err != nil {
		t.Fatalf("details after clear: %v", err)
	}
	for _, it := range view.Items {
		if it.Rate != nil {
			t.Fatalf("line %s survived a clear", it.Model)
		}
	}
}

// TestDiscountGroupSaveDetailsValidation 整批校验：一项不合法整批不动——
// 类型白名单、模型名限长、折扣 0~99，重复项请求内去重。
func TestDiscountGroupSaveDetailsValidation(t *testing.T) {
	s := discountSvc(discountDB(t))
	ctx := context.Background()
	g := mustCreateGroup(t, s, "低价组")

	bad := [][]dto.DiscountGroupDetailsSaveItem{
		{{ChannelType: "nope", Model: "m", Rate: 1}},
		{{ChannelType: "openai", Model: "", Rate: 1}},
		{{ChannelType: "openai", Model: string(make([]rune, 129)), Rate: 1}},
		{{ChannelType: "openai", Model: "m", Rate: -0.1}},
		{{ChannelType: "openai", Model: "m", Rate: 99.1}},
	}
	for i, items := range bad {
		if err := s.SaveDetails(ctx, g.Id, items, 1, "tester"); err == nil {
			t.Fatalf("bad batch %d should be rejected", i)
		}
	}
	// 上限本身合法：99（一折的 990 倍）落库成功，旧上限 2 之上的值也能存
	if err := s.SaveDetails(ctx, g.Id, []dto.DiscountGroupDetailsSaveItem{
		{ChannelType: "openai", Model: "m", Rate: 99},
	}, 1, "tester"); err != nil {
		t.Fatalf("rate at the 99 cap should pass: %v", err)
	}
	if err := s.SaveDetails(ctx, g.Id, []dto.DiscountGroupDetailsSaveItem{
		{ChannelType: "openai", Model: "m", Rate: 0.5},
		{ChannelType: "openai", Model: " m ", Rate: 0.9}, // 去空白后同名 → 去重
	}, 1, "tester"); err != nil {
		t.Fatalf("dedupe save should pass: %v", err)
	}
	view, err := s.Details(ctx, g.Id)
	if err != nil {
		t.Fatalf("details: %v", err)
	}
	set := 0
	for _, it := range view.Items {
		if it.Rate != nil {
			set++
			if *it.Rate != 0.5 {
				t.Fatalf("duplicate kept the later value %v, want first 0.5", *it.Rate)
			}
		}
	}
	if set != 1 {
		t.Fatalf("set lines = %d, want 1 (deduped)", set)
	}
}

// TestDiscountGroupStatus 启停：0 行受影响即分组不存在；停用后折扣项原样
// 保留。
func TestDiscountGroupStatus(t *testing.T) {
	s := discountSvc(discountDB(t))
	ctx := context.Background()
	g := mustCreateGroup(t, s, "低价组")
	if err := s.SaveDetails(ctx, g.Id, []dto.DiscountGroupDetailsSaveItem{
		{ChannelType: "openai", Model: "gpt-5.2", Rate: 0.8},
	}, 1, "tester"); err != nil {
		t.Fatalf("save details: %v", err)
	}
	if err := s.SetStatus(ctx, g.Id, false, 1, "tester"); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if err := s.SetStatus(ctx, 999, true, 1, "tester"); err == nil {
		t.Fatal("status of a missing group should be rejected")
	}
	view, err := s.Details(ctx, g.Id)
	if err != nil {
		t.Fatalf("details: %v", err)
	}
	if view.Enabled {
		t.Fatal("group should stay disabled")
	}
	// 停用只是整组退出选用范围：折扣项原样保留，恢复启用内容不打折
	sawRate := false
	for _, it := range view.Items {
		if it.Model == "gpt-5.2" && it.Rate != nil && *it.Rate == 0.8 {
			sawRate = true
		}
	}
	if !sawRate {
		t.Fatal("disabled group lost its rate on gpt-5.2")
	}
}
