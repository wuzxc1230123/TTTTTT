package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 渠道模板入口收敛到站点管理：菜单改为隐藏（visible=1），侧边栏不再单列
// 一项；路由保留，页面由站点管理行内「渠道模板」按钮带 pool 参数直达。
// 按钮/接口/角色授权（9523-9525、模板族 API）全部不动——页面照常可用。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1797500000000NasubHideTemplatesMenu)
}

const nasubTemplatesMenuID = 9522

func _1797500000000NasubHideTemplatesMenu(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&adminmodels.SysMenu{}).
			Where("menu_id = ?", nasubTemplatesMenuID).
			Update("visible", "1").Error; err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
