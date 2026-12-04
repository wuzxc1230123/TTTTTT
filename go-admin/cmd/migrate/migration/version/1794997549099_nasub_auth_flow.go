package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// authFlow is the table shape the migration created, inlined now that the
// proof feature (its only writer) is gone — historical migrations must keep
// compiling without dragging the deleted model back in. The table itself
// stays on already-migrated databases (harmless, no longer written).
type authFlow struct {
	TokenHash string `gorm:"primaryKey;size:64"`
	Kind      string `gorm:"size:32"`
	AccountID int    ``
	Purpose   string `gorm:"size:64"`
	Data      []byte
	ExpiresAt int64 ``
	CreatedAt int64 ``
}

func (*authFlow) TableName() string { return "nasub_auth_flow" }

// nasub_auth_flow：敏感操作 proof（P1 密码版）的短命状态表。proof 已下线，
// 迁移保留为历史（已应用的库有账可查），表不再有写入方。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1794997549099NasubAuthFlow)
}

func _1794997549099NasubAuthFlow(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.AutoMigrate(&authFlow{}); err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}