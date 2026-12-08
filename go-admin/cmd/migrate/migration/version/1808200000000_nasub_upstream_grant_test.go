package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	common "go-admin/common/models"
)

// 迁移后：特批表就位、sys_api 9549-9551 三条登记、完成记录写了；重放幂等。
func TestUpstreamGrantMigrationCreatesEverything(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&adminmodels.SysApi{}, &common.Migration{}); err != nil {
		t.Fatalf("premigrate: %v", err)
	}
	const version = "1808200000000"
	if err := _1808200000000NasubUpstreamGrant(db, version); err != nil {
		t.Fatalf("run: %v", err)
	}
	if !db.Migrator().HasTable(&models.UpstreamGrant{}) {
		t.Fatalf("nasub_upstream_grant was not created")
	}
	var n int64
	db.Model(&adminmodels.SysApi{}).Where("id BETWEEN 9549 AND 9551").Count(&n)
	if n != 3 {
		t.Fatalf("%d sys_api rows, want 3 (9549-9551)", n)
	}
	var done int64
	db.Model(&common.Migration{}).Where("version = ?", version).Count(&done)
	if done != 1 {
		t.Fatalf("migration left %d completion rows, want exactly 1", done)
	}

	// 幂等：sys_api 行漂移后重放修复；完成行不翻倍。
	if err := db.Model(&adminmodels.SysApi{}).Where("id = ?", 9549).Update("title", "漂了").Error; err != nil {
		t.Fatalf("drift: %v", err)
	}
	if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget: %v", err)
	}
	if err := _1808200000000NasubUpstreamGrant(db, version); err != nil {
		t.Fatalf("re-run: %v", err)
	}
	var row adminmodels.SysApi
	if err := db.First(&row, "id = ?", 9549).Error; err != nil || row.Title != "特批上游域名清单" {
		t.Fatalf("the re-run did not repair the drifted row: %v, %+v", err, row)
	}
	db.Model(&common.Migration{}).Where("version = ?", version).Count(&done)
	if done != 1 {
		t.Fatalf("completion rows after the re-run = %d, want 1", done)
	}
}
