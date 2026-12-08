package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	common "go-admin/common/models"
)

// 迁移自己写完成记录——运行器不替它记（每个迁移在自己的事务里落
// sys_migration 行，schema 变更与「已应用」同生共死）。这五个迁移曾经漏写：
// 幂等的 AutoMigrate 每次启动都重跑一遍，migrate status 永远报它们未应用。
// 这里只放不依赖其它表的迁移；要 sys_api 的（1807800000000、1807900000000）
// 在各自的测试里断言完成行（TestDisableCascadeMigrationSeedsEverything、
// TestLostActionsMigrationRegistersWithoutGranting）。
func TestNasubMigrationsRecordTheirCompletion(t *testing.T) {
	for version, fn := range map[string]func(*gorm.DB, string) error{
		"1804600000000": _1804600000000NasubAttribution,
		"1804700000000": _1804700000000NasubChannelCachedPublication,
		"1805100000000": _1805100000000NasubWorkerLease,
		"1805200000000": _1805200000000NasubPlacementStateHash,
		"1805800000000": _1805800000000NasubChannelModels,
		"1807700000000": _1807700000000NasubPlacementKeyStale,
		"1808000000000": _1808000000000NasubMasterCheck,
		"1808100000000": _1808100000000NasubKeyStaleStop,
	} {
		db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
		if err != nil {
			t.Fatalf("%s: open: %v", version, err)
		}
		if err := db.AutoMigrate(&common.Migration{}); err != nil {
			t.Fatalf("%s: sys_migration: %v", version, err)
		}
		if err := fn(db, version); err != nil {
			t.Fatalf("%s: run: %v", version, err)
		}
		var n int64
		if err := db.Model(&common.Migration{}).Where("version = ?", version).Count(&n).Error; err != nil {
			t.Fatalf("%s: count: %v", version, err)
		}
		if n != 1 {
			t.Errorf("migration %s left %d completion rows, want exactly 1", version, n)
		}
	}
}
