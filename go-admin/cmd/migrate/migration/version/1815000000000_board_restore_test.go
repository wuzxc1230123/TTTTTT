package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	common "go-admin/common/models"
)

func openBoardEnv(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(
		&adminmodels.SysApi{}, &common.Migration{},
	); err != nil {
		t.Fatalf("migrate base: %v", err)
	}
	return db
}

// 看板恢复迁移：缓存表重建 + 读端点登记，重放无害。
func TestNasubBoardRestoreMigration(t *testing.T) {
	db := openBoardEnv(t)
	const version = "1815000000000"
	run := func(stage string) {
		t.Helper()
		if err := _1815000000000BoardRestore(db, version); err != nil {
			t.Fatalf("%s: migrate: %v", stage, err)
		}
	}
	run("first")

	// ---- 缓存表建齐，单行语义可用 ----
	if !db.Migrator().HasTable(&models.BoardCache{}) {
		t.Fatal("nasub_board_cache missing")
	}
	row := &models.BoardCache{GeneratedAt: 1765000000, Payload: []byte(`{"generated_at":1765000000}`)}
	row.Id = 1
	if err := db.Create(row).Error; err != nil {
		t.Fatalf("insert cache row: %v", err)
	}

	// ---- sys_api 登记 ----
	var n int64
	if err := db.Model(&adminmodels.SysApi{}).Where("id = ? AND path = ?", 9615, "/api/v1/nasub/board").Count(&n).Error; err != nil || n != 1 {
		t.Fatalf("sys_api rows = %d (%v), want 1", n, err)
	}

	// ---- 重放：记录被拿走后再跑一遍，结果不变 ----
	if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	run("replay")
	var apiCount, cacheCount int64
	if err := db.Model(&adminmodels.SysApi{}).Where("id = ?", 9615).Count(&apiCount).Error; err != nil || apiCount != 1 {
		t.Fatalf("replay sys_api = %d (%v), want 1", apiCount, err)
	}
	if err := db.Model(&models.BoardCache{}).Where("id = ?", 1).Count(&cacheCount).Error; err != nil || cacheCount != 1 {
		t.Fatalf("replay cache rows = %d (%v), want 1（业务行不动）", cacheCount, err)
	}
}
