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

// 模型配置（渠道类型 → 可选模型目录）上线，四件事一次做全：
//
//  1. nasub_type_models 建表（AutoMigrate 幂等）——表名沿用清场前旧目录的
//     名字，旧库由 1809000000000 已 DROP，这里干净重建，数据从零开始；
//  2. sys_api 9596-9598 登记（清单/批量添加/批量启停三个端点）；
//  3. 菜单「配置与运维 9547 → 模型配置 9545 + 按钮位 9552/9553」播种
//     （9545/9552/9553 在清场迁移的删除清单里，链序在其后，号位已腾空）；
//  4. sys_role_menu 授权 admin（admin 账号在 AuthCheckRole 里豁免 Enforce）。
//
// 幂等：AutoMigrate、upsert、NOT EXISTS 授权。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1810000000000NasubModelConfigs)
}

const (
	nasubModelMenu    = 9545 // 模型配置（页面）
	nasubModelBtnBase = 9552 // 模型配置按钮位段
	nasubModelApiBase = 9596 // sys_api id 段
)

func _1810000000000NasubModelConfigs(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&models.ModelConfig{}); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		// ---- 1. 接口登记 ----
		apis := []adminmodels.SysApi{
			{Id: nasubModelApiBase, Handle: "go-admin/app/nasub/apis.ModelConfigs.List", Title: "模型清单", Path: "/api/v1/nasub/model-configs", Type: "SYS", Action: "GET"},
			{Id: nasubModelApiBase + 1, Handle: "go-admin/app/nasub/apis.ModelConfigs.BatchAdd", Title: "批量添加模型", Path: "/api/v1/nasub/model-configs", Type: "SYS", Action: "POST"},
			{Id: nasubModelApiBase + 2, Handle: "go-admin/app/nasub/apis.ModelConfigs.Status", Title: "模型批量启停", Path: "/api/v1/nasub/model-configs/status", Type: "SYS", Action: "POST"},
		}
		for i := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", apis[i].Id, &apis[i]); err != nil {
				return err
			}
		}

		// ---- 2. 菜单：「配置与运维 9547 → 模型配置 9545 + 按钮位」----
		menu := func(m adminmodels.SysMenu) error {
			return upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", m.MenuId, &m)
		}
		page := adminmodels.SysMenu{MenuId: nasubModelMenu, MenuName: "NaSubAdminModels",
			Title: "模型配置", Icon: "list", Path: "/nasub/admin/models",
			Paths:    "/0/" + strconv.Itoa(nasubAdminOpsDir) + "/" + strconv.Itoa(nasubModelMenu),
			MenuType: "C", ParentId: nasubAdminOpsDir, Component: "/nasub/admin/models/index",
			Sort: 9, Visible: "0", IsFrame: "1"}
		if err := menu(page); err != nil {
			return err
		}
		buttons := []adminmodels.SysMenu{
			{MenuId: nasubModelBtnBase, MenuName: "NaSubModelsAdd", Title: "添加", MenuType: "F", ParentId: nasubModelMenu, Permission: "nasub:models:add", Sort: 1, Visible: "0", IsFrame: "1"},
			{MenuId: nasubModelBtnBase + 1, MenuName: "NaSubModelsStatus", Title: "启停", MenuType: "F", ParentId: nasubModelMenu, Permission: "nasub:models:status", Sort: 2, Visible: "0", IsFrame: "1"},
		}
		for i := range buttons {
			buttons[i].Paths = page.Paths + "/" + strconv.Itoa(buttons[i].MenuId)
			if err := menu(buttons[i]); err != nil {
				return err
			}
		}

		// ---- 3. 授权：菜单与按钮位授 admin（admin 账号豁免 Enforce）----
		var admin adminmodels.SysRole
		if err := tx.Where("role_key = ?", "admin").First(&admin).Error; err != nil {
			return err // 基础种子必然建 admin 角色；缺角色说明库未初始化
		}
		menuIDs := []int{page.MenuId, buttons[0].MenuId, buttons[1].MenuId}
		for _, id := range menuIDs {
			if err := tx.Exec(
				"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
				admin.RoleId, id, admin.RoleId, id).Error; err != nil {
				return err
			}
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
