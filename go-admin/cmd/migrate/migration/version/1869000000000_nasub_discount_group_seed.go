package version

import (
	"runtime"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
	"gorm.io/gorm"
)

// 折扣分组基础种子：nasub_discount_group 自 1820 建表起没有目录行，推送
// 按组取折扣前得先有一个组可选。这里播一枚「基础分组」（启用、优先级 500、
// 权重 500——取值中段的备忘档，与既有部署在页面上改定的口径一致），只当
// 组用、不带任何折扣明细（逐模型折扣由管理员在明细页按需配）。
//
// 幂等：按名称（全局唯一列）判断，已有同名组一根手指都不碰——管理员改过
// 的启停/优先级/权重不许被种子翻回去；表缺席（迁移链未跑全）零行插入通过。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1869000000000NasubDiscountGroupSeed)
}

// nasubDiscountGroupName 基础分组的名字（一名分组全局唯一）。
const nasubDiscountGroupName = "基础分组"

func _1869000000000NasubDiscountGroupSeed(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var count int64
		if err := tx.Model(&models.DiscountGroup{}).
			Where("name = ?", nasubDiscountGroupName).Count(&count).Error; err != nil {
			return err
		}
		if count == 0 {
			row := models.DiscountGroup{
				Name: nasubDiscountGroupName, Enabled: true, Priority: 500, Weight: 500,
			}
			if err := tx.Create(&row).Error; err != nil {
				return err
			}
		}
		return tx.Where(common.Migration{Version: version}).FirstOrCreate(&common.Migration{Version: version}).Error
	})
}
