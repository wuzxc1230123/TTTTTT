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

// 播报：管理员发布的全站公告（「配置与运维 · 播报管理」页维护，导航栏
// 下方的播报条对登录用户倒序轮播，30 秒切一条）。四件事：
//
//  1. nasub_broadcast 建表（AutoMigrate 补齐即幂等）；
//  2. sys_api 9590-9595：管理面五条（列表/发布/修改/启停/删除）+ 取用面
//     一条（active，登录即可——管理员与工作台供应商都看播报条）；
//  3. 菜单 9544「播报管理」（配置与运维 9547 组内 Sort 8，接在操作日志
//     9531 之后）+ 按钮位 9548-9551；图标 message 与既有 M/C 菜单不重复
//     （1807200000000 起的去重口径）；
//  4. 授权：菜单与按钮位授 admin 角色（1800700000000 起 admin 的可见面
//     全靠 sys_role_menu，漏授的教训见 1803200000000；admin 账号豁免
//     Enforce，无需 casbin 行）；active GET 进工作台三角色的 casbin
//     （NOT EXISTS，角色被删时跳过）。
//
// 幂等：AutoMigrate、upsert、授权与策略 NOT EXISTS。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1807300000000NasubBroadcast)
}

const (
	nasubBroadcastMenu    = 9544 // 播报管理（9543 之后、9545 目录段之前的首个空闲号）
	nasubBroadcastBtnBase = 9548 // 按钮位段（9547 目录段之后的空闲段）
	nasubBroadcastApiBase = 9590 // sys_api id 段（9589 之后）
)

func _1807300000000NasubBroadcast(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&models.Broadcast{}); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		// ---- 1. 接口登记 ----
		apis := []adminmodels.SysApi{
			{Id: nasubBroadcastApiBase, Handle: "go-admin/app/nasub/apis.Broadcasts.List", Title: "播报列表", Path: "/api/v1/nasub/broadcasts", Type: "SYS", Action: "GET"},
			{Id: nasubBroadcastApiBase + 1, Handle: "go-admin/app/nasub/apis.Broadcasts.Create", Title: "发布播报", Path: "/api/v1/nasub/broadcasts", Type: "SYS", Action: "POST"},
			{Id: nasubBroadcastApiBase + 2, Handle: "go-admin/app/nasub/apis.Broadcasts.Update", Title: "修改播报", Path: "/api/v1/nasub/broadcasts/:id", Type: "SYS", Action: "PUT"},
			{Id: nasubBroadcastApiBase + 3, Handle: "go-admin/app/nasub/apis.Broadcasts.Status", Title: "播报启停", Path: "/api/v1/nasub/broadcasts/:id/status", Type: "SYS", Action: "POST"},
			{Id: nasubBroadcastApiBase + 4, Handle: "go-admin/app/nasub/apis.Broadcasts.Remove", Title: "删除播报", Path: "/api/v1/nasub/broadcasts/:id", Type: "SYS", Action: "DELETE"},
			{Id: nasubBroadcastApiBase + 5, Handle: "go-admin/app/nasub/apis.Broadcasts.Active", Title: "生效播报（播报条）", Path: "/api/v1/nasub/broadcasts/active", Type: "SYS", Action: "GET"},
		}
		for i := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", apis[i].Id, &apis[i]); err != nil {
				return err
			}
		}

		// ---- 2. 菜单：9544 页 + 9548-9551 按钮位 ----
		menu := func(m adminmodels.SysMenu) error {
			return upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", m.MenuId, &m)
		}
		page := adminmodels.SysMenu{MenuId: nasubBroadcastMenu, MenuName: "NaSubAdminBroadcasts",
			Title: "播报管理", Icon: "message", Path: "/nasub/admin/broadcasts",
			Paths:    "/0/" + strconv.Itoa(nasubAdminOpsDir) + "/" + strconv.Itoa(nasubBroadcastMenu),
			MenuType: "C", ParentId: nasubAdminOpsDir, Component: "/nasub/admin/broadcasts/index",
			Sort: 8, Visible: "0", IsFrame: "1"}
		if err := menu(page); err != nil {
			return err
		}
		buttons := []adminmodels.SysMenu{
			{MenuId: nasubBroadcastBtnBase, MenuName: "NaSubBroadcastsAdd", Title: "发布", MenuType: "F", ParentId: nasubBroadcastMenu, Permission: "nasub:broadcasts:add", Sort: 1, Visible: "0", IsFrame: "1"},
			{MenuId: nasubBroadcastBtnBase + 1, MenuName: "NaSubBroadcastsEdit", Title: "修改", MenuType: "F", ParentId: nasubBroadcastMenu, Permission: "nasub:broadcasts:edit", Sort: 2, Visible: "0", IsFrame: "1"},
			{MenuId: nasubBroadcastBtnBase + 2, MenuName: "NaSubBroadcastsStatus", Title: "启停", MenuType: "F", ParentId: nasubBroadcastMenu, Permission: "nasub:broadcasts:status", Sort: 3, Visible: "0", IsFrame: "1"},
			{MenuId: nasubBroadcastBtnBase + 3, MenuName: "NaSubBroadcastsRemove", Title: "删除", MenuType: "F", ParentId: nasubBroadcastMenu, Permission: "nasub:broadcasts:remove", Sort: 4, Visible: "0", IsFrame: "1"},
		}
		for i := range buttons {
			buttons[i].Paths = page.Paths + "/" + strconv.Itoa(buttons[i].MenuId)
			if err := menu(buttons[i]); err != nil {
				return err
			}
		}

		// ---- 3. 授权：菜单与按钮位授 admin 角色；active GET 授工作台三角色 ----
		var admin adminmodels.SysRole
		if err := tx.Where("role_key = ?", "admin").First(&admin).Error; err != nil {
			return err // 基础种子必然建 admin 角色；缺角色说明库未初始化
		}
		menuIDs := []int{page.MenuId}
		for i := range buttons {
			menuIDs = append(menuIDs, buttons[i].MenuId)
		}
		for _, id := range menuIDs {
			if err := tx.Exec(
				"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
				admin.RoleId, id, admin.RoleId, id).Error; err != nil {
				return err
			}
		}

		activePath := apis[5].Path
		for _, key := range []string{roleNasubPortal, roleNasubPortalMaster, roleNasubPortalSub} {
			if err := tx.Exec(
				"INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) SELECT 'p', ?, ?, 'GET', '', '', '' WHERE NOT EXISTS (SELECT 1 FROM casbin_rule WHERE ptype='p' AND v0=? AND v1=? AND v2='GET')",
				key, activePath, key, activePath).Error; err != nil {
				return err
			}
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
