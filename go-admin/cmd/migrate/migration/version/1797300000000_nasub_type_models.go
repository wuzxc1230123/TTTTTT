package version

import (
	"runtime"
	"strconv"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 「可选模型」：nasub_type_models 建表 + 配置页与接口种子。按供应商类型
// （渠道类型）配置模板可选的模型清单——模板表单的模型字段由自由填写变为
// 白名单多选（未配置的类型不受限，存量模板兼容）。页面为母子表：左类型
// 右模型。授权同模板族：后台可见面走 admin 的 sys_role_menu 固化口径
// （1800700000000，AuthCheckRole 豁免 Enforce）——配置影响全部模板。
// 菜单 id 9528（9526 为数据预警）、按钮 9529、接口 id 9564-9565（9563 之后）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1797300000000NasubTypeModels)
}

const nasubTypeModelsMenu = 9528

func _1797300000000NasubTypeModels(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.AutoMigrate(&models.TypeModels{}); err != nil {
			return err
		}
		apis := []adminmodels.SysApi{
			{Id: 9564, Handle: "go-admin/app/nasub/apis.TypeModels.List", Title: "可选模型清单", Path: "/api/v1/nasub/type-models", Type: "SYS", Action: "GET"},
			{Id: 9565, Handle: "go-admin/app/nasub/apis.TypeModels.Save", Title: "保存可选模型", Path: "/api/v1/nasub/type-models/:channel_type", Type: "SYS", Action: "PUT"},
		}
		for i := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", apis[i].Id, &apis[i]); err != nil {
				return err
			}
		}
		menu := func(m adminmodels.SysMenu) error {
			return upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", m.MenuId, &m)
		}
		if err := menu(adminmodels.SysMenu{MenuId: nasubTypeModelsMenu, MenuName: "NaSubTypeModels",
			Title: "可选模型", Icon: "skill", Path: "/nasub/type-models", Paths: "/0/9500/" + strconv.Itoa(nasubTypeModelsMenu),
			MenuType: "C", ParentId: nasubAdminDirId, Component: "/nasub/type-models/index", Sort: 4,
			Visible: "0", IsFrame: "1"}); err != nil {
			return err
		}
		for _, b := range []adminmodels.SysMenu{
			{MenuId: 9529, MenuName: "NaSubTypeModelsEdit", Title: "保存", MenuType: "F", ParentId: nasubTypeModelsMenu, Permission: "nasub:type-models:edit", Sort: 1, Visible: "0", IsFrame: "1"},
		} {
			b.Paths = "/0/9500/" + strconv.Itoa(nasubTypeModelsMenu) + "/" + strconv.Itoa(b.MenuId)
			if err := menu(b); err != nil {
				return err
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
