package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 「号池」统一改称「站点」：只改展示文案（菜单/接口标题、角色备注），
// 路由、表名、权限串等标识符不动。1794997549097/9098/9100/9110 的种子
// 已同步改写，本迁移负责把按旧种子迁移过的存量库刷成新标题——按固定
// id 无条件 UPDATE，新库旧库跑到这里结果一致，天然幂等。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1796000000000NasubRenamePoolTitles)
}

func _1796000000000NasubRenamePoolTitles(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// 菜单：号池管理 → 站点管理（menu_id 9501）
		if err := tx.Exec(
			"UPDATE sys_menu SET title = '站点管理' WHERE menu_id = 9501").Error; err != nil {
			return err
		}
		// 接口标题（sys_api，id 见各代种子）
		apiTitles := map[int]string{
			9501: "站点列表",
			9502: "站点详情",
			9503: "新建站点",
			9504: "改站点",
			9505: "删站点（级联清理投放与同步数据）",
			9506: "测试站点连接（只试不存）",
			9507: "站点同步状态",
			9508: "设置站点同步",
			9510: "站点同步冲突",
			9525: "站点名称",
			9560: "站点远端分组列表",
		}
		for id, title := range apiTitles {
			if err := tx.Exec("UPDATE sys_api SET title = ? WHERE id = ?", title, id).Error; err != nil {
				return err
			}
		}
		// 角色模板备注里的旧称（nasub_super）
		if err := tx.Exec(
			"UPDATE sys_role SET remark = 'nasub 初始模板：可见全部数据，管理站点/模板/设置' WHERE role_key = 'nasub_super'").Error; err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
