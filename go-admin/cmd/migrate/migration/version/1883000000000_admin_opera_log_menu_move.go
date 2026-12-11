package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 「操作日志 216」移入「配置与运维 9547」目录（原挂「系统管理 2」下）。
// 只动 parent_id/paths/sort 三个定位列：menu_name（i18n 键控）与 title
// 永不改，sys_role_menu 的 admin 授权随 menu_id 走不受影响，sys_api 与
// 组件路径（/admin/sys-opera-log/index）都不变——页面本体零改动。
//
// sort=95 排在渠道预警（90）之后，是该目录当前的末位；配置与运维既有
// 子项 8-90 连续，插末尾不打扰既有顺序。幂等：条件 UPDATE，已在本目录
// 时同值重放为 no-op。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1883000000000AdminOperaLogMenuMove)
}

func _1883000000000AdminOperaLogMenuMove(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// 目录行是既有种子（9547 配置与运维）；缺行说明迁移链断裂
		var dir adminmodels.SysMenu
		if err := tx.Where("menu_id = ?", 9547).First(&dir).Error; err != nil {
			return err
		}
		if err := tx.Model(&adminmodels.SysMenu{}).Where("menu_id = ?", 216).Updates(map[string]interface{}{
			"parent_id": 9547,
			"paths":     dir.Paths + "/216",
			"sort":      95,
		}).Error; err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
