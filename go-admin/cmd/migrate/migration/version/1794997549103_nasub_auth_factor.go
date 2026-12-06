package version

import (
	"runtime"
	"time"

	"gorm.io/gorm"

	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// authFactor is the table shape the migration created, inlined now that the
// model is gone — historical migrations must keep compiling without dragging
// the deleted model back in (same shape as 1794997549099's authFlow). The
// service that would have written the table never shipped; 1804300000000
// drops the table.
type authFactor struct {
	Id         int    `gorm:"primaryKey;autoIncrement"`
	UserId     int    `gorm:"size:11;index"`
	Kind       string `gorm:"size:16"`
	Lookup     []byte
	Secret     []byte
	LastStep   int64 `gorm:"size:11"`
	LastUsedAt int64 `gorm:"size:11"`
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

func (*authFactor) TableName() string { return "nasub_auth_factor" }

// nasub_auth_factor：两步验证因子表（设计 §4.2 auth_factor 行，P2 语义，
// 随 nasub-import 一起落地：导入旧系统因子需要它存在）。因子服务从未上线，
// 表由 1804300000000 回收；本迁移保留为历史（已应用的库有账可查）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1794997549103NasubAuthFactor)
}

func _1794997549103NasubAuthFactor(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.AutoMigrate(&authFactor{}); err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
