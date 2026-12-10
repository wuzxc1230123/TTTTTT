package version

import (
	"fmt"
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 后台「请求日志」菜单改名（1842000000000 落的是「请求日志管理」）：只改
// title 这一个字——menu_name 是 i18n 的键（en-US/menu.ts 的 NaSubAdminLogs）
// 与 casbin/角色绑定的锚点，一律不动，动了键控就断。配置与运维目录里挂的
// 别家页面都叫「密钥管理」「渠道管理」这类四字名，「请求日志管理」多出的
// 「管理」尾巴与邻居不齐；砍掉后与门户侧「请求日志」（9587）同名——两边
// 目录不同（配置与运维 9547 vs 渠道 9584）、menu_name 不同，同名不冲突。
// title 在 manifest 词汇表里是 rename 操作：只影响 zh 直显与清单比对，
// en 侧走 menu_name 键控、值不变。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1865000000000NasubAdminLogsMenuTitle)
}

func _1865000000000NasubAdminLogsMenuTitle(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// 菜单行由 1842000000000 播种；缺行说明迁移链断裂，静默零行更新
		// 会把改名吞掉，响亮失败。
		var menuCount int64
		if err := tx.Model(&adminmodels.SysMenu{}).
			Where("menu_id = ?", nasubAdminLogsMenu).Count(&menuCount).Error; err != nil {
			return err
		}
		if menuCount != 1 {
			return fmt.Errorf("nasub admin logs menu title: want menu row 9595 (seeded by 1842000000000), have %d", menuCount)
		}

		if err := tx.Model(&adminmodels.SysMenu{}).
			Where("menu_id = ?", nasubAdminLogsMenu).
			Update("title", "请求日志").Error; err != nil {
			return err
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
