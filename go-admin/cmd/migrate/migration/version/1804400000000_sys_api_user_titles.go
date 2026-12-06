package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 补齐三条接口登记的标题与类型——上游模板的种子里它们就是空的：
//   - PUT /api/v1/role-status        SysRole.Update2Status
//   - PUT /api/v1/user/pwd/reset     SysUser.ResetPwd
//   - PUT /api/v1/user/status        SysUser.UpdateStatus
//
// 「接口管理」列表里这三行显示成“暂无”，给菜单挑接口时也无从辨认。按
// path 匹配而非固定 id（执行过 server -a 重新注册接口的库，id 与种子不同），
// 且只填空值——使用者自己改过标题的行不动。幂等。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1804400000000SysApiUserTitles)
}

func _1804400000000SysApiUserTitles(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		for path, title := range map[string]string{
			"/api/v1/role-status":    "角色状态变更",
			"/api/v1/user/pwd/reset": "用户密码重置",
			"/api/v1/user/status":    "用户状态变更",
		} {
			if err := tx.Model(&adminmodels.SysApi{}).
				Where("path = ? AND action = ? AND (title IS NULL OR title = '')", path, "PUT").
				Updates(map[string]interface{}{"title": title, "type": "BUS"}).Error; err != nil {
				return err
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
