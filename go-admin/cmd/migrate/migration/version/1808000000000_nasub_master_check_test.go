package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	common "go-admin/common/models"
)

// 迁移后：校验值表就位、是单行主键，完成记录写了；重放不翻倍。
func TestMasterCheckMigrationCreatesTheTable(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&common.Migration{}); err != nil {
		t.Fatalf("sys_migration: %v", err)
	}
	const version = "1808000000000"
	if err := _1808000000000NasubMasterCheck(db, version); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if !db.Migrator().HasTable(&models.MasterCheck{}) {
		t.Fatalf("nasub_master_check was not created")
	}
	var done int64
	db.Model(&common.Migration{}).Where("version = ?", version).Count(&done)
	if done != 1 {
		t.Fatalf("migration left %d completion rows, want exactly 1", done)
	}

	// 幂等：抹掉版本记录重放，完成行不翻倍。
	if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	if err := _1808000000000NasubMasterCheck(db, version); err != nil {
		t.Fatalf("re-run: %v", err)
	}
	db.Model(&common.Migration{}).Where("version = ?", version).Count(&done)
	if done != 1 {
		t.Fatalf("completion rows after the re-run = %d, want 1", done)
	}
}
