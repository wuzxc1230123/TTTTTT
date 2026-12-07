package version

import (
	"fmt"
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 渠道分组并入「配置与运维」：9538 从后台「渠道管理」9545 搬进
// 「配置与运维」9547，组内排在「模型配置」9528 正下方——模型侧的两个
// 配置页（模型配置 / 渠道分组）相邻可见。搬组手法与 1807000000000 同款，
// 页面所见与角色授权面不扩大：
//
//   - 页面与其按钮位（F）的 menu_id、menu_name、path、component、visible
//     全部原样，只改 parent_id / paths / sort——URL（/nasub/channel-groups）
//     与路由名（NaSubChannelGroups，keep-alive 键）都不受影响；
//   - 9547 组内 9528 之后的页面顺延一位，9545 余下页面不动；
//   - 持 9538 的角色补 9547 目录授权（NOT EXISTS 幂等）——生产库在
//     「角色管理」里手工收窄过的角色可能「只有渠道分组、没有配置与运维」，
//     不补目录则页面搬组后从其侧边栏消失；9545 不回收，余下页面仍需它。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1807100000000NasubChannelGroupsMenuMove)
}

func _1807100000000NasubChannelGroupsMenuMove(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// ---- 1. 搬组：只动 parent_id / paths / sort ----
		if err := tx.Model(&adminmodels.SysMenu{}).Where("menu_id = ?", nasubChannelGroupsMenu).
			Updates(map[string]interface{}{
				"parent_id": nasubAdminOpsDir,
				"paths":     fmt.Sprintf("/0/%d/%d", nasubAdminOpsDir, nasubChannelGroupsMenu),
				"sort":      2, // 模型配置（组内 sort 1）正下方
			}).Error; err != nil {
			return err
		}

		// ---- 2. 组内顺延：让出 2 号位之后的页面各后移一位 ----
		resorts := []struct {
			id, sort int
		}{
			{9501, 3}, // 站点（NewAPI 实例）
			{9540, 4}, // 代理池
			{9536, 5}, // 失联渠道
			{9543, 6}, // 同步异常
			{9531, 7}, // 操作日志
		}
		for _, r := range resorts {
			if err := tx.Model(&adminmodels.SysMenu{}).Where("menu_id = ?", r.id).
				Update("sort", r.sort).Error; err != nil {
				return err
			}
		}

		// ---- 3. 按钮位 paths 重写（父仍是页面）----
		if err := tx.Model(&adminmodels.SysMenu{}).Where("menu_id = ?", nasubChannelGroupsBtn).
			Update("paths", fmt.Sprintf("/0/%d/%d/%d", nasubAdminOpsDir, nasubChannelGroupsMenu, nasubChannelGroupsBtn)).Error; err != nil {
			return err
		}

		// ---- 4. 目录授权跟页面走：谁持渠道分组谁进「配置与运维」 ----
		if err := tx.Exec(
			"INSERT INTO sys_role_menu (role_id, menu_id) "+
				"SELECT DISTINCT rm.role_id, ? FROM sys_role_menu rm "+
				"WHERE rm.menu_id = ? "+
				"AND NOT EXISTS (SELECT 1 FROM sys_role_menu x WHERE x.role_id = rm.role_id AND x.menu_id = ?)",
			nasubAdminOpsDir, nasubChannelGroupsMenu, nasubAdminOpsDir).Error; err != nil {
			return err
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
