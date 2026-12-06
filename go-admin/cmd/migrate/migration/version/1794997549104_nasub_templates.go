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
// 到此补上——上号依赖模板）。授权：后台菜单统一走 admin 的 sys_role_menu
// 固化口径（1800700000000），不再单独授角色模板。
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
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
