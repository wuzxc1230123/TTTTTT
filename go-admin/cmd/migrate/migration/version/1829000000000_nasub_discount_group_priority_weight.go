package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 折扣分组补备注性数值列（「配置与运维 · 折扣分组」页）：nasub_discount_group
// 补 priority / weight 两列（AutoMigrate 幂等）——运营侧手工标注的优先级与
// 权重，仅登记展示，不参与排序与选用；端点、菜单、授权都不动（字段随既有
// 的清单/新建/改名端点进出）。
//
// 幂等：AutoMigrate。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1829000000000NasubDiscountGroupPriorityWeight)
}

func _1829000000000NasubDiscountGroupPriorityWeight(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&models.DiscountGroup{}); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
