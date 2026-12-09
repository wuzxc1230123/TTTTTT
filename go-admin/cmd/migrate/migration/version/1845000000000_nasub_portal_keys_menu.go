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

// 工作台「密钥管理」页（渠道目录）上线 + 提交人筛选的家底，三件事一次
// 做全：
//
//  1. sys_api 9657 登记新端点 GET /api/v1/nasub/portal/family——家族成员
//     清单，「请求日志」「密钥管理」两页的提交人筛选项由它供给（两页的
//     数据端点 /nasub/keys 与 /nasub/portal/logs 已登记，提交人过滤参数
//     由本批服务端扩展，无需新行）；
//  2. casbin_rule 播种：「供应商」「子供应商」两角色 × GET 策略行
//     （family 端点；keys 清单的策略行 1832000000000 早已播过）；
//  3. 菜单「渠道 9584 → 密钥管理 9600」播种并授两个工作台角色。
//
// 可见口径与「请求日志」页同一族：供应商（Level 1）= 自己 + 名下子供应
// 商（sys_user.create_by 链），子供应商（Level 3）= 仅自己（ownerScope 写
// 死）。提交人筛选项对子供应商只有自己一人，页面按家族长度隐藏。9600
// 在清场迁移的删除号段里早已腾空，链序在其后。
//
// 幂等：upsert、NOT EXISTS 播策略与授权；角色未播种（迁移链未跑全）时
// 零行通过，角色管理页可后补。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1845000000000NasubPortalKeysMenu)
}

const (
	nasubPortalKeysMenu    = 9600 // 密钥管理（工作台页面）
	nasubPortalFamilyApiId = 9657 // sys_api id：家族成员端点
)

func _1845000000000NasubPortalKeysMenu(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// ---- 1. 接口登记：family 端点 ----
		api := adminmodels.SysApi{
			Id: nasubPortalFamilyApiId, Handle: "go-admin/app/nasub/apis.SupplyKeys.Family",
			Title: "我的家族成员（提交人筛选项）", Path: "/api/v1/nasub/portal/family",
			Type: "SYS", Action: "GET",
		}
		if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", api.Id, &api); err != nil {
			return err
		}

		// ---- 2. casbin 策略：两工作台角色 × GET ----
		var roles []adminmodels.SysRole
		if err := tx.Where("role_key IN ?", []string{models.RoleKeyPortal, models.RoleKeyPortalSub}).
			Find(&roles).Error; err != nil {
			return err
		}
		for _, role := range roles {
			if err := tx.Exec(
				"INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) SELECT 'p', ?, ?, 'GET', '', '', '' WHERE NOT EXISTS (SELECT 1 FROM casbin_rule WHERE ptype='p' AND v0=? AND v1=? AND v2='GET')",
				role.RoleKey, api.Path, role.RoleKey, api.Path).Error; err != nil {
				return err
			}
		}

		// ---- 3. 菜单：「渠道 9584 → 密钥管理 9600」----
		// 目录由 1831000000000 播种；缺行说明迁移链断裂
		var dir adminmodels.SysMenu
		if err := tx.Where("menu_id = ?", nasubChannelDir).First(&dir).Error; err != nil {
			return err
		}
		page := adminmodels.SysMenu{MenuId: nasubPortalKeysMenu, MenuName: "NaSubPortalKeys",
			Title: "密钥管理", Icon: "component", Path: "/nasub/portal/keys",
			Paths:    dir.Paths + "/" + strconv.Itoa(nasubPortalKeysMenu),
			MenuType: "C", ParentId: nasubChannelDir, Component: "/nasub/portal/keys/index",
			Sort: 3, Visible: "0", IsFrame: "1"}
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", page.MenuId, &page); err != nil {
			return err
		}

		// ---- 4. 授权：菜单授两个工作台角色 ----
		for _, role := range roles {
			if err := tx.Exec(
				"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
				role.RoleId, page.MenuId, role.RoleId, page.MenuId).Error; err != nil {
				return err
			}
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
