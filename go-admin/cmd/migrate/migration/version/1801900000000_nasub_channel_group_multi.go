package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 渠道分组放开「一个类型一个分组」的限制：一个渠道类型可挂多个分组
//（多套命名口径并存，模板绑分组即选口径——分组折扣/模型范围随绑定走，
// 折扣解析从按类型反查改为按模板绑定查）。本迁移只回收 channel_type 的
// 唯一索引（降为普通索引）；表与列由 1801600000000 建立。
//
// 幂等：HasIndex 守卫。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1801900000000NasubChannelGroupMulti)
}

func _1801900000000NasubChannelGroupMulti(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.AutoMigrate(&models.ChannelGroup{}); err != nil {
			return err
		}
		// gorm 对 uniqueIndex 标签的默认命名：idx_<表>_<列>
		const uniq = "idx_nasub_channel_group_channel_type"
		if tx.Migrator().HasIndex(&models.ChannelGroup{}, uniq) {
			if err := tx.Migrator().DropIndex(&models.ChannelGroup{}, uniq); err != nil {
				return err
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
