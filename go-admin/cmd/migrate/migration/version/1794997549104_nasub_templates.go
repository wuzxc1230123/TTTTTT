package version

import (
	"runtime"
	"strconv"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 模板管理页面与接口种子（设计 §4.3 templates 族；P1 注释说的分阶段补齐
// 到此补上——上号依赖模板）。授权：菜单给两个管理员模板，casbin 同步。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1794997549104NasubTemplates)
}

const nasubTemplatesMenu = 9522

func _1794997549104NasubTemplates(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		apis := []adminmodels.SysApi{
			{Id: nasubApiP2Base + 33, Handle: "go-admin/app/nasub/apis.Templates.GetPage", Title: "模板列表", Path: "/api/v1/nasub/templates", Type: "SYS", Action: "GET"},
			{Id: nasubApiP2Base + 34, Handle: "go-admin/app/nasub/apis.Templates.Get", Title: "模板详情", Path: "/api/v1/nasub/templates/:id", Type: "SYS", Action: "GET"},
			{Id: nasubApiP2Base + 35, Handle: "go-admin/app/nasub/apis.Templates.Insert", Title: "新建模板", Path: "/api/v1/nasub/templates", Type: "SYS", Action: "POST"},
			{Id: nasubApiP2Base + 36, Handle: "go-admin/app/nasub/apis.Templates.Update", Title: "修改模板", Path: "/api/v1/nasub/templates/:id", Type: "SYS", Action: "PUT"},
			{Id: nasubApiP2Base + 37, Handle: "go-admin/app/nasub/apis.Templates.Remove", Title: "删除模板", Path: "/api/v1/nasub/templates/:id", Type: "SYS", Action: "DELETE"},
		}
		for i := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", apis[i].Id, &apis[i]); err != nil {
				return err
			}
		}
		menu := func(m adminmodels.SysMenu) error {
			return upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", m.MenuId, &m)
		}
		if err := menu(adminmodels.SysMenu{MenuId: nasubTemplatesMenu, MenuName: "NaSubTemplates",
			Title: "渠道模板", Icon: "list", Path: "/nasub/templates", Paths: "/0/9500/" + strconv.Itoa(nasubTemplatesMenu),
			MenuType: "C", ParentId: nasubAdminDirId, Component: "/nasub/templates/index", Sort: 3,
			Visible: "0", IsFrame: "1"}); err != nil {
			return err
		}
		for _, b := range []adminmodels.SysMenu{
			{MenuId: 9523, MenuName: "NaSubTemplatesAdd", Title: "新增", MenuType: "F", ParentId: nasubTemplatesMenu, Permission: "nasub:templates:add", Sort: 1, Visible: "0", IsFrame: "1"},
			{MenuId: 9524, MenuName: "NaSubTemplatesEdit", Title: "修改", MenuType: "F", ParentId: nasubTemplatesMenu, Permission: "nasub:templates:edit", Sort: 2, Visible: "0", IsFrame: "1"},
			{MenuId: 9525, MenuName: "NaSubTemplatesDelete", Title: "删除", MenuType: "F", ParentId: nasubTemplatesMenu, Permission: "nasub:templates:delete", Sort: 3, Visible: "0", IsFrame: "1"},
		} {
			b.Paths = "/0/9500/" + strconv.Itoa(nasubTemplatesMenu) + "/" + strconv.Itoa(b.MenuId)
			if err := menu(b); err != nil {
				return err
			}
		}
		roleID := func(key string) int {
			var r adminmodels.SysRole
			if err := tx.Where("role_key = ?", key).First(&r).Error; err != nil {
				return 0
			}
			return r.RoleId
		}
		for _, key := range []string{roleNasubSuper} {
			id := roleID(key)
			if id == 0 {
				continue
			}
			for _, menuID := range []int{nasubTemplatesMenu, 9523, 9524, 9525} {
				if err := tx.Exec(
					"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
					id, menuID, id, menuID).Error; err != nil {
					return err
				}
			}
			for _, a := range apis {
				if err := tx.Exec(
					"INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) SELECT 'p', ?, ?, ?, '', '', '' WHERE NOT EXISTS (SELECT 1 FROM casbin_rule WHERE ptype='p' AND v0=? AND v1=? AND v2=?)",
					key, a.Path, a.Action, key, a.Path, a.Action).Error; err != nil {
					return err
				}
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
