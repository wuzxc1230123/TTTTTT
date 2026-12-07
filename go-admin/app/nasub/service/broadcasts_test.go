package service

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/dto"
)

func broadcastDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:broadcast-%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Broadcast{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func broadcastSvc(db *gorm.DB) *Broadcasts {
	return &Broadcasts{Service: service.Service{Orm: db}}
}

// 播报：发布/修改/启停/删除全生命周期与前台取用口径。倒序是展示约定
// （id 倒序 = 最新在前），停用即从 active 撤下，删除不回（软删）。
func TestBroadcastLifecycle(t *testing.T) {
	db := broadcastDB(t)
	s := broadcastSvc(db)
	ctx := context.Background()

	// 发布两条：后发的在队首（id 倒序）
	first, err := s.Create(ctx, dto.BroadcastControl{Title: "claude-opus-4-5", Content: " 每个模型：TPM 200,000,000 ｜ RPM 20,000 "}, 1)
	if err != nil {
		t.Fatalf("create first: %v", err)
	}
	if first.Title != "claude-opus-4-5" || first.Content != "每个模型：TPM 200,000,000 ｜ RPM 20,000" {
		t.Fatalf("first = %+v, want trimmed fields", first)
	}
	if _, err = s.Create(ctx, dto.BroadcastControl{Title: "gpt-5.2", Content: "限时 8 折"}, 1); err != nil {
		t.Fatalf("create second: %v", err)
	}

	var all []dto.BroadcastView
	var count int64
	if err := s.List(ctx, dto.BroadcastGetPageReq{}, &all, &count); err != nil {
		t.Fatalf("list: %v", err)
	}
	if count != 2 || len(all) != 2 || all[0].Title != "gpt-5.2" || all[1].Title != "claude-opus-4-5" {
		t.Fatalf("list = %+v count %d, want newest first", all, count)
	}

	// 表单校验：空标题拒；超长拒。
	if _, err = s.Create(ctx, dto.BroadcastControl{Title: "  "}, 1); err == nil {
		t.Fatalf("empty title accepted")
	}
	if _, err = s.Create(ctx, dto.BroadcastControl{Title: strings.Repeat("长", 65)}, 1); err == nil {
		t.Fatalf("over-long title accepted")
	}

	// 停用：active 撤下，管理清单仍在。
	if err = s.SetStatus(ctx, first.Id, false, 1); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if active := s.ListActive(ctx); len(active) != 1 || active[0].Title != "gpt-5.2" {
		t.Fatalf("active = %+v, want only gpt-5.2", active)
	}
	if err := db.Model(&models.Broadcast{}).Where("id = ?", first.Id).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("disabled row missing: %v %d", err, count)
	}

	// 修改：标题正文落库；不存在的 id 拒。
	if err = s.Update(ctx, first.Id, dto.BroadcastControl{Title: "claude-opus-4-5 补充", Content: "已恢复"}, 2); err != nil {
		t.Fatalf("update: %v", err)
	}
	if err = s.Update(ctx, 999, dto.BroadcastControl{Title: "x"}, 2); err == nil {
		t.Fatalf("update missing accepted")
	}

	// 再启用：回到倒序原位（id 倒序的位置不变——它比 gpt-5.2 旧，仍在其后）。
	if err = s.SetStatus(ctx, first.Id, true, 1); err != nil {
		t.Fatalf("enable: %v", err)
	}
	active := s.ListActive(ctx)
	if len(active) != 2 || active[0].Title != "gpt-5.2" || active[1].Title != "claude-opus-4-5 补充" {
		t.Fatalf("active = %+v, want re-enabled row back in id-DESC position", active)
	}

	// 删除：软删，active 与管理清单都不再出现。
	if err = s.Remove(ctx, first.Id); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if err := db.Unscoped().Where("id = ?", first.Id).First(&models.Broadcast{}).Error; err != nil {
		t.Fatalf("soft-deleted row should stay: %v", err)
	}
	if active = s.ListActive(ctx); len(active) != 1 {
		t.Fatalf("active after remove = %+v, want 1", active)
	}
	if err = s.List(ctx, dto.BroadcastGetPageReq{}, &all, &count); err != nil || count != 1 {
		t.Fatalf("list after remove = %+v %d, want 1", all, count)
	}

	// active 截面前 50 条：播报条是给人轮播的，不是归档。
	for i := 0; i < 55; i++ {
		if _, err = s.Create(ctx, dto.BroadcastControl{Title: fmt.Sprintf("n-%02d", i)}, 1); err != nil {
			t.Fatalf("bulk create: %v", err)
		}
	}
	if active = s.ListActive(ctx); len(active) != 50 {
		t.Fatalf("active cap = %d, want 50", len(active))
	}
}
