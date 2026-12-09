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

// 工作台「子供应商」页（渠道目录）上线——供应商自服务发展名下子账号，
// 五件事一次做全：
//
//  1. sys_api 9663-9666 登记（/nasub/portal/sub-suppliers 的清单/创建/
//     编辑/启停四个端点，9662 已被门户结算占用，顺延四号）；
//  2. casbin_rule 播种：「供应商」角色 × 四个策略行——子供应商角色不授
//     （子账号不再往下发展子账号）；管理端角色不授（创建的唯一入口在工
//     作台，服务层还有「有档案且非子供应商」的第二道）；
//  3. 菜单「渠道 9584 → 子供应商 9652」播种（9652 在清场死号段里，早已
//     腾空；sort 5 排在结算记录 9594 之后）；
//  4. sys_role_menu 授权「供应商」角色；
//  5. 存量子账号补档：挂 nasub_portal_sub 角色但缺 nasub_portal_profile
//     行的账号补一行（Level 3）——档案是工作台通行证（WorkbenchGuard 按
//     档案行放行），此前管理端建号不落档，子账号登录后被挡在所有工作台
//     路由外；新号由服务层随账号同事务落档。
//
// 幂等：upsert、NOT EXISTS 播策略/授权/补档；角色未播种（迁移链未跑全）
// 时零行通过，角色管理页可后补。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1849000000000NasubPortalSubSuppliers)
}

const (
	nasubPortalSubSuppliersMenu = 9652 // 子供应商（工作台页面）
	nasubPortalSubApiBase       = 9663 // sys_api id 段
)

// nasubPortalSubPolicies 是「供应商」角色要播的四条 (路径, 方法) 策略。
var nasubPortalSubPolicies = []struct {
	path   string
	method string
}{
	{"/api/v1/nasub/portal/sub-suppliers", "GET"},
	{"/api/v1/nasub/portal/sub-suppliers", "POST"},
	{"/api/v1/nasub/portal/sub-suppliers/:id", "PUT"},
	{"/api/v1/nasub/portal/sub-suppliers/:id/status", "POST"},
}

func _1849000000000NasubPortalSubSuppliers(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// ---- 1. 接口登记 ----
		apis := []adminmodels.SysApi{
			{Id: nasubPortalSubApiBase, Handle: "go-admin/app/nasub/apis.SubSuppliers.List", Title: "我的子供应商清单", Path: "/api/v1/nasub/portal/sub-suppliers", Type: "SYS", Action: "GET"},
			{Id: nasubPortalSubApiBase + 1, Handle: "go-admin/app/nasub/apis.SubSuppliers.Create", Title: "创建子供应商", Path: "/api/v1/nasub/portal/sub-suppliers", Type: "SYS", Action: "POST"},
			{Id: nasubPortalSubApiBase + 2, Handle: "go-admin/app/nasub/apis.SubSuppliers.Update", Title: "编辑子供应商", Path: "/api/v1/nasub/portal/sub-suppliers/:id", Type: "SYS", Action: "PUT"},
			{Id: nasubPortalSubApiBase + 3, Handle: "go-admin/app/nasub/apis.SubSuppliers.Status", Title: "子供应商启停", Path: "/api/v1/nasub/portal/sub-suppliers/:id/status", Type: "SYS", Action: "POST"},
		}
		for i := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", apis[i].Id, &apis[i]); err != nil {
				return err
			}
		}

		// ---- 2. casbin 策略：「供应商」角色 × 四条 ----
		var roles []adminmodels.SysRole
		if err := tx.Where("role_key IN ?", []string{models.RoleKeyPortal}).
			Find(&roles).Error; err != nil {
			return err
		}
		for _, role := range roles {
			for _, p := range nasubPortalSubPolicies {
				if err := tx.Exec(
					"INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) SELECT 'p', ?, ?, ?, '', '', '' WHERE NOT EXISTS (SELECT 1 FROM casbin_rule WHERE ptype='p' AND v0=? AND v1=? AND v2=?)",
					role.RoleKey, p.path, p.method, role.RoleKey, p.path, p.method).Error; err != nil {
					return err
				}
			}
		}

		// ---- 3. 菜单：「渠道 9584 → 子供应商 9652」----
		// 目录由 1831000000000 播种；缺行说明迁移链断裂
		var dir adminmodels.SysMenu
		if err := tx.Where("menu_id = ?", nasubChannelDir).First(&dir).Error; err != nil {
			return err
		}
		page := adminmodels.SysMenu{MenuId: nasubPortalSubSuppliersMenu, MenuName: "NaSubPortalSubSuppliers",
			Title: "子供应商", Icon: "peoples", Path: "/nasub/portal/sub-suppliers",
			Paths:    dir.Paths + "/" + strconv.Itoa(nasubPortalSubSuppliersMenu),
			MenuType: "C", ParentId: nasubChannelDir, Component: "/nasub/portal/sub-suppliers/index",
			Sort: 5, Visible: "0", IsFrame: "1"}
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", page.MenuId, &page); err != nil {
			return err
		}

		// ---- 4. 授权：页面授「供应商」角色 ----
		for _, role := range roles {
			if err := tx.Exec(
				"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
				role.RoleId, page.MenuId, role.RoleId, page.MenuId).Error; err != nil {
				return err
			}
		}

		// ---- 5. 存量子账号补档：nasub_portal_sub 角色 + 缺 profile 行 ----
		// 的账号补一行 Level 3（折扣分组 0 = 未绑定，沿用未绑定口径；新号
		// 由服务层继承创建者的绑定）
		if err := tx.Exec(
			"INSERT INTO nasub_portal_profile (user_id, level, discount_group_id) "+
				"SELECT u.user_id, ?, 0 FROM sys_user u "+
				"JOIN sys_role r ON r.role_id = u.role_id "+
				"WHERE r.role_key = ? AND NOT EXISTS (SELECT 1 FROM nasub_portal_profile p WHERE p.user_id = u.user_id)",
			models.LevelSub, models.RoleKeyPortalSub).Error; err != nil {
			return err
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
