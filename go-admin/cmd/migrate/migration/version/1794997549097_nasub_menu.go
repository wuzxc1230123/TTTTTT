package version

import (
	"runtime"
	"strconv"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// nasub 的菜单与角色种子（设计文档 §4.9）：菜单树二分区——「上号管理」
// （后台）与「供应商工作台」，渠道/日志/看板为共享组件、两侧各挂一条
// 菜单（薄包装入口，见设计 §5.2）。三个角色模板只是配置起点：业务代码
// 零角色名引用，改名/删除/新建角色不影响任何逻辑，后台硬边界由
// SupplierGuard 保证而非角色配置。
//
// 本迁移先落「上号管理」目录与站点管理页（随 P1 的 pools 接口）；其余
// 菜单（用户/模板/渠道/日志/看板/结算/令牌/审计与工作台目录）随各自
// 接口阶段在后续迁移中补齐，避免菜单指向尚不存在的页面。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1794997549097NasubMenu)
}

const (
	nasubAdminDirId  = 9500 // 目录：上号管理（后台）
	nasubPoolsMenuId = 9501 // 菜单：站点管理
	nasubApiBaseId   = 9500 // sys_api 起始 id（9500-9599 为 nasub 段）

	// 三个初始角色模板。role_key 只出现在种子里，代码不引用。
	roleNasubSuper  = "nasub_super"  // 上号管理员·全部数据
	roleNasubAdmin  = "nasub_admin"  // 上号管理员·仅名下
	roleNasubPortal = "nasub_portal" // 供应商
)

func _1794997549097NasubMenu(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// ---- 1. 接口登记（P1：站点 CRUD 与测试连接）----
		apis := []adminmodels.SysApi{
			{Id: nasubApiBaseId + 1, Handle: "go-admin/app/nasub/apis.Pools.GetPage", Title: "站点列表", Path: "/api/v1/nasub/pools", Type: "SYS", Action: "GET"},
			{Id: nasubApiBaseId + 2, Handle: "go-admin/app/nasub/apis.Pools.Get", Title: "站点详情", Path: "/api/v1/nasub/pools/:id", Type: "SYS", Action: "GET"},
			{Id: nasubApiBaseId + 3, Handle: "go-admin/app/nasub/apis.Pools.Insert", Title: "新建站点", Path: "/api/v1/nasub/pools", Type: "SYS", Action: "POST"},
			{Id: nasubApiBaseId + 4, Handle: "go-admin/app/nasub/apis.Pools.Update", Title: "改站点", Path: "/api/v1/nasub/pools/:id", Type: "SYS", Action: "PUT"},
			{Id: nasubApiBaseId + 5, Handle: "go-admin/app/nasub/apis.Pools.Remove", Title: "删站点（级联清理投放与同步数据）", Path: "/api/v1/nasub/pools/:id", Type: "SYS", Action: "DELETE"},
			{Id: nasubApiBaseId + 6, Handle: "go-admin/app/nasub/apis.Pools.Test", Title: "测试站点连接（只试不存）", Path: "/api/v1/nasub/pools/test", Type: "SYS", Action: "POST"},
		}
		for i := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", apis[i].Id, &apis[i]); err != nil {
				return err
			}
		}

		// ---- 2. 菜单（二分区的后台侧）----
		dir := adminmodels.SysMenu{
			MenuId: nasubAdminDirId, MenuName: "NaSubAdmin", Title: "上号管理", Icon: "guide",
			Path: "/nasub", Paths: "/0/9500", MenuType: "M", ParentId: 0,
			// sort 上限 127（tinyint），demo 目录占 110，本目录排其后。
			Component: "Layout", Sort: 111, Visible: "0", IsFrame: "1",
		}
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", dir.MenuId, &dir); err != nil {
			return err
		}

		// menu_name 与前端组件 name 一致（keep-alive）
		page := adminmodels.SysMenu{
			MenuId: nasubPoolsMenuId, MenuName: "NaSubPools", Title: "站点管理", Icon: "international",
			Path: "/nasub/pools", Paths: "/0/9500/9501", MenuType: "C", ParentId: nasubAdminDirId,
			Component: "/nasub/pools/index", Sort: 1, Visible: "0", IsFrame: "1",
			SysApi: apis,
		}
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", page.MenuId, &page); err != nil {
			return err
		}

		buttons := []adminmodels.SysMenu{
			{MenuId: 9502, MenuName: "NaSubPoolsAdd", Title: "新增", MenuType: "F", ParentId: nasubPoolsMenuId, Permission: "nasub:pools:add", Sort: 1, Visible: "0", IsFrame: "1"},
			{MenuId: 9503, MenuName: "NaSubPoolsEdit", Title: "修改", MenuType: "F", ParentId: nasubPoolsMenuId, Permission: "nasub:pools:edit", Sort: 2, Visible: "0", IsFrame: "1"},
			{MenuId: 9504, MenuName: "NaSubPoolsDelete", Title: "删除", MenuType: "F", ParentId: nasubPoolsMenuId, Permission: "nasub:pools:delete", Sort: 3, Visible: "0", IsFrame: "1"},
			{MenuId: 9505, MenuName: "NaSubPoolsTest", Title: "测试连接", MenuType: "F", ParentId: nasubPoolsMenuId, Permission: "nasub:pools:test", Sort: 4, Visible: "0", IsFrame: "1"},
		}
		for i := range buttons {
			buttons[i].Paths = "/0/9500/9501/" + strconv.Itoa(buttons[i].MenuId)
			if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", buttons[i].MenuId, &buttons[i]); err != nil {
				return err
			}
		}

		// ---- 3. 三个角色模板 ----
		// 纯配置起点：改 data_scope / 换菜单即改变行为，代码不看名字。
		// 站点管理只授给「全部数据」模板；供应商模板此阶段无任何 nasub 菜单。
		roles := []adminmodels.SysRole{
			{RoleName: "上号管理员·全部数据", RoleKey: roleNasubSuper, DataScope: "1", Status: "2", RoleSort: 1, Remark: "nasub 初始模板：可见全部数据，管理站点/模板/设置"},
			{RoleName: "上号管理员·仅名下", RoleKey: roleNasubAdmin, DataScope: "5", Status: "2", RoleSort: 2, Remark: "nasub 初始模板：仅自己名下的用户与渠道"},
			{RoleName: "供应商", RoleKey: roleNasubPortal, DataScope: "5", Status: "2", RoleSort: 3, Remark: "nasub 初始模板：供应商工作台"},
		}
		roleIds := make(map[string]int, len(roles))
		for i := range roles {
			var existing adminmodels.SysRole
			err := tx.Where("role_key = ?", roles[i].RoleKey).First(&existing).Error
			if err == gorm.ErrRecordNotFound {
				if err := tx.Create(&roles[i]).Error; err != nil {
					return err
				}
				roleIds[roles[i].RoleKey] = roles[i].RoleId
				continue
			}
			if err != nil {
				return err
			}
			roleIds[existing.RoleKey] = existing.RoleId
		}

		// ---- 4. 授权与 Casbin（站点 → 全部数据模板）----
		superId := roleIds[roleNasubSuper]
		for _, id := range []int{nasubAdminDirId, nasubPoolsMenuId, 9502, 9503, 9504, 9505} {
			if err := tx.Exec(
				"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
				superId, id, superId, id,
			).Error; err != nil {
				return err
			}
		}
		for _, a := range apis {
			if err := tx.Exec(
				"INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) SELECT 'p', ?, ?, ?, '', '', '' WHERE NOT EXISTS (SELECT 1 FROM casbin_rule WHERE ptype='p' AND v0=? AND v1=? AND v2=?)",
				roleNasubSuper, a.Path, a.Action, roleNasubSuper, a.Path, a.Action,
			).Error; err != nil {
				return err
			}
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
