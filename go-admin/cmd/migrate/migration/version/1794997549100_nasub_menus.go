package version

import (
	"runtime"
	"strconv"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 渠道/供应商页面与「供应商工作台」目录的菜单、接口与权限种子（设计文档
// §4.9 的分阶段第二拨）：菜单二分区——渠道为共享组件、两侧各挂一条薄包装
// 入口（设计 §5.2）。日志/结算/审计的接口随 P3 实现，路径与权限在此一并
// 登记，工作台角色的 Casbin 从一开始就是完整白名单（D12）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1794997549100NasubMenus)
}

const (
	nasubAdminChannelsMenu = 9510 // 渠道管理（后台侧）
	nasubUsersMenu         = 9516 // 供应商管理
	workspaceDir           = 9600 // 供应商工作台目录
	nasubApiP2Base         = 9512 // sys_api id 段续（9511 已用）
)

type seedApi struct {
	id                  int
	handle, title, path string
	method              string
}

func _1794997549100NasubMenus(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		apis := []seedApi{
			// 渠道（共享）
			{nasubApiP2Base + 1, "go-admin/app/nasub/apis.Channels.GetChannelsList", "渠道列表", "/api/v1/nasub/channels", "GET"},
			{nasubApiP2Base + 2, "go-admin/app/nasub/apis.Channels.InsertChannel", "提交渠道", "/api/v1/nasub/channels", "POST"},
			{nasubApiP2Base + 3, "go-admin/app/nasub/apis.Channels.GetChannel", "渠道详情", "/api/v1/nasub/channels/:id", "GET"},
			{nasubApiP2Base + 4, "go-admin/app/nasub/apis.Channels.UpdateChannel", "修改渠道", "/api/v1/nasub/channels/:id", "PUT"},
			{nasubApiP2Base + 5, "go-admin/app/nasub/apis.Channels.TestChannel", "测试渠道", "/api/v1/nasub/channels/:id/test", "POST"},
			{nasubApiP2Base + 6, "go-admin/app/nasub/apis.Channels.SetChannelStatus", "渠道启停", "/api/v1/nasub/channels/:id/status", "POST"},
			{nasubApiP2Base + 7, "go-admin/app/nasub/apis.Channels.ChannelBalance", "刷新渠道余额", "/api/v1/nasub/channels/:id/balance", "POST"},
			{nasubApiP2Base + 8, "go-admin/app/nasub/apis.Channels.DeleteChannel", "删除渠道", "/api/v1/nasub/channels/:id", "DELETE"},
			{nasubApiP2Base + 9, "go-admin/app/nasub/apis.Channels.RestoreChannel", "恢复渠道", "/api/v1/nasub/channels/:id/restore", "POST"},
			{nasubApiP2Base + 10, "go-admin/app/nasub/apis.Channels.RetryPlacement", "重试投放", "/api/v1/nasub/channels/:id/placements/:pool_id/retry", "POST"},
			{nasubApiP2Base + 11, "go-admin/app/nasub/apis.Channels.CancelPlacement", "取消投放", "/api/v1/nasub/channels/:id/placements/:pool_id", "DELETE"},
			{nasubApiP2Base + 12, "go-admin/app/nasub/apis.Channels.ChannelTypes", "渠道类型", "/api/v1/nasub/channel-types", "GET"},
			{nasubApiP2Base + 13, "go-admin/app/nasub/apis.Channels.PoolNames", "号池名称", "/api/v1/nasub/pool-names", "GET"},
			// 供应商身份（后台）
			{nasubApiP2Base + 14, "go-admin/app/nasub/apis.Suppliers.ListSuppliers", "供应商列表", "/api/v1/nasub/users", "GET"},
			{nasubApiP2Base + 15, "go-admin/app/nasub/apis.Suppliers.MakeSupplier", "设为供应商", "/api/v1/nasub/users/:id/supplier", "POST"},
			{nasubApiP2Base + 16, "go-admin/app/nasub/apis.Suppliers.UnmakeSupplier", "取消供应商", "/api/v1/nasub/users/:id/supplier", "DELETE"},
			{nasubApiP2Base + 17, "go-admin/app/nasub/apis.Suppliers.RecordSettlement", "登记结账", "/api/v1/nasub/users/:id/settlements", "POST"},
			{nasubApiP2Base + 18, "go-admin/app/nasub/apis.Suppliers.ListSettlements", "结账记录", "/api/v1/nasub/users/:id/settlements", "GET"},
			// proof 签发（登录即可）
			{nasubApiP2Base + 19, "go-admin/app/nasub/apis.Security.Proof", "敏感操作验证", "/api/v1/nasub/security/proof", "POST"},
			// P3 预登：路由随读侧阶段实现
			{nasubApiP2Base + 20, "go-admin/app/nasub/apis.Logs（P3）", "使用日志", "/api/v1/nasub/logs", "GET"},
			{nasubApiP2Base + 22, "go-admin/app/nasub/apis.Settlements（P3）", "我的结账", "/api/v1/nasub/settlements", "GET"},
			{nasubApiP2Base + 26, "go-admin/app/nasub/apis.AuditLogs（P3）", "审计日志", "/api/v1/nasub/auditlogs", "GET"},
		}
		allowed := map[string]bool{} // "METHOD path"
		for _, a := range apis {
			row := adminmodels.SysApi{Id: a.id, Handle: a.handle, Title: a.title, Path: a.path, Type: "SYS", Action: a.method}
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", a.id, &row); err != nil {
				return err
			}
			allowed[a.method+" "+a.path] = true
		}

		menu := func(m adminmodels.SysMenu) error {
			return upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", m.MenuId, &m)
		}
		if err := menu(adminmodels.SysMenu{MenuId: nasubAdminChannelsMenu, MenuName: "NaSubAdminChannels",
			Title: "渠道管理", Icon: "component", Path: "/nasub/admin/channels", Paths: "/0/9500/9510",
			MenuType: "C", ParentId: nasubAdminDirId, Component: "/nasub/admin/channels/index", Sort: 2,
			Visible: "0", IsFrame: "1"}); err != nil {
			return err
		}
		for _, b := range []adminmodels.SysMenu{
			{MenuId: 9511, MenuName: "NaSubChannelsAdd", Title: "上号", MenuType: "F", ParentId: nasubAdminChannelsMenu, Permission: "nasub:channels:add", Sort: 1, Visible: "0", IsFrame: "1"},
			{MenuId: 9512, MenuName: "NaSubChannelsEdit", Title: "修改", MenuType: "F", ParentId: nasubAdminChannelsMenu, Permission: "nasub:channels:edit", Sort: 2, Visible: "0", IsFrame: "1"},
			{MenuId: 9513, MenuName: "NaSubChannelsStatus", Title: "启停", MenuType: "F", ParentId: nasubAdminChannelsMenu, Permission: "nasub:channels:status", Sort: 3, Visible: "0", IsFrame: "1"},
			{MenuId: 9514, MenuName: "NaSubChannelsTest", Title: "测试", MenuType: "F", ParentId: nasubAdminChannelsMenu, Permission: "nasub:channels:test", Sort: 4, Visible: "0", IsFrame: "1"},
			{MenuId: 9515, MenuName: "NaSubChannelsDelete", Title: "删除", MenuType: "F", ParentId: nasubAdminChannelsMenu, Permission: "nasub:channels:delete", Sort: 5, Visible: "0", IsFrame: "1"},
		} {
			b.Paths = "/0/9500/9510/" + strconv.Itoa(b.MenuId)
			if err := menu(b); err != nil {
				return err
			}
		}
		if err := menu(adminmodels.SysMenu{MenuId: nasubUsersMenu, MenuName: "NaSubUsers", Title: "供应商管理",
			Icon: "peoples", Path: "/nasub/users", Paths: "/0/9500/9516", MenuType: "C", ParentId: nasubAdminDirId,
			Component: "/nasub/users/index", Sort: 3, Visible: "0", IsFrame: "1"}); err != nil {
			return err
		}
		for _, b := range []adminmodels.SysMenu{
			{MenuId: 9517, MenuName: "NaSubUsersSupplier", Title: "设为/取消供应商", MenuType: "F", ParentId: nasubUsersMenu, Permission: "nasub:users:supplier", Sort: 1, Visible: "0", IsFrame: "1"},
			{MenuId: 9518, MenuName: "NaSubUsersSettle", Title: "登记结账", MenuType: "F", ParentId: nasubUsersMenu, Permission: "nasub:users:settle", Sort: 2, Visible: "0", IsFrame: "1"},
		} {
			b.Paths = "/0/9500/9516/" + strconv.Itoa(b.MenuId)
			if err := menu(b); err != nil {
				return err
			}
		}

		// 工作台目录与六页（MakeSupplier 的子树校验自此有树可查）
		if err := menu(adminmodels.SysMenu{MenuId: workspaceDir, MenuName: "NaSubPortal", Title: "供应商工作台",
			Icon: "shopping", Path: "/portal", Paths: "/0/9600", MenuType: "M", ParentId: 0,
			Component: "Layout", Sort: 112, Visible: "0", IsFrame: "1"}); err != nil {
			return err
		}
		for _, m := range []adminmodels.SysMenu{
			{MenuId: 9601, MenuName: "NaSubPortalChannels", Title: "我的渠道", Icon: "component", Path: "/portal/channels", Component: "/nasub/portal/channels/index", Sort: 1},
			{MenuId: 9602, MenuName: "NaSubPortalLogs", Title: "使用日志", Icon: "documentation", Path: "/portal/logs", Component: "/nasub/portal/logs/index", Sort: 2},
			{MenuId: 9605, MenuName: "NaSubSettlements", Title: "结账记录", Icon: "money", Path: "/portal/settlements", Component: "/nasub/settlements/index", Sort: 4},
			{MenuId: 9607, MenuName: "NaSubAuditLogs", Title: "操作记录", Icon: "log", Path: "/portal/audit-logs", Component: "/nasub/audit-logs/index", Sort: 6},
		} {
			m.ParentId, m.Visible, m.IsFrame, m.MenuType = workspaceDir, "0", "1", "C"
			m.Paths = "/0/9600/" + strconv.Itoa(m.MenuId)
			if err := menu(m); err != nil {
				return err
			}
		}
		// B4：日志面放开的按钮权限，默认不授任何角色
		if err := menu(adminmodels.SysMenu{MenuId: 9603, MenuName: "NaSubLogsScopeAll", Title: "查看全部渠道日志",
			MenuType: "F", ParentId: 9602, Permission: "nasub:logs:scopeAll", Sort: 1, Visible: "0", IsFrame: "1",
			Paths: "/0/9600/9602/9603"}); err != nil {
			return err
		}

		// ---- 授权：菜单给角色，casbin 按接口键集合 ----
		adminAPIs := map[string]bool{}
		for _, k := range []string{
			"GET /api/v1/nasub/channels", "POST /api/v1/nasub/channels", "GET /api/v1/nasub/channels/:id",
			"PUT /api/v1/nasub/channels/:id", "POST /api/v1/nasub/channels/:id/test", "POST /api/v1/nasub/channels/:id/status",
			"POST /api/v1/nasub/channels/:id/balance", "DELETE /api/v1/nasub/channels/:id", "POST /api/v1/nasub/channels/:id/restore",
			"POST /api/v1/nasub/channels/:id/placements/:pool_id/retry", "DELETE /api/v1/nasub/channels/:id/placements/:pool_id",
			"GET /api/v1/nasub/channel-types", "GET /api/v1/nasub/pool-names",
			"GET /api/v1/nasub/users", "POST /api/v1/nasub/users/:id/supplier", "DELETE /api/v1/nasub/users/:id/supplier",
			"POST /api/v1/nasub/users/:id/settlements", "GET /api/v1/nasub/users/:id/settlements",
			"POST /api/v1/nasub/security/proof",
		} {
			adminAPIs[k] = true
		}
		// 工作台白名单：渠道的提交与自查，不含 restore/投放管理/结账登记/用户管理
		portalAPIs := map[string]bool{}
		for _, k := range []string{
			"GET /api/v1/nasub/channels", "POST /api/v1/nasub/channels", "GET /api/v1/nasub/channels/:id",
			"PUT /api/v1/nasub/channels/:id", "POST /api/v1/nasub/channels/:id/test", "POST /api/v1/nasub/channels/:id/status",
			"POST /api/v1/nasub/channels/:id/balance", "DELETE /api/v1/nasub/channels/:id",
			"GET /api/v1/nasub/channel-types", "GET /api/v1/nasub/pool-names",
			"GET /api/v1/nasub/logs", "GET /api/v1/nasub/settlements",
			"GET /api/v1/nasub/auditlogs", "POST /api/v1/nasub/security/proof",
		} {
			portalAPIs[k] = true
		}

		roleID := func(key string) int {
			var r adminmodels.SysRole
			if err := tx.Where("role_key = ?", key).First(&r).Error; err != nil {
				return 0
			}
			return r.RoleId
		}
		policy := func(roleKey string, keys map[string]bool) error {
			for _, a := range apis {
				if !keys[a.method+" "+a.path] {
					continue
				}
				if err := tx.Exec(
					"INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) SELECT 'p', ?, ?, ?, '', '', '' WHERE NOT EXISTS (SELECT 1 FROM casbin_rule WHERE ptype='p' AND v0=? AND v1=? AND v2=?)",
					roleKey, a.path, a.method, roleKey, a.path, a.method).Error; err != nil {
					return err
				}
			}
			return nil
		}
		grantMenus := func(roleID int, menuIDs ...int) error {
			for _, id := range menuIDs {
				if err := tx.Exec(
					"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
					roleID, id, roleID, id).Error; err != nil {
					return err
				}
			}
			return nil
		}

		adminMenus := []int{nasubAdminChannelsMenu, 9511, 9512, 9513, 9514, 9515, nasubUsersMenu, 9517, 9518}
		portalMenus := []int{workspaceDir, 9601, 9602, 9605, 9607} // 9603 (scopeAll) 不授
		for _, role := range []struct {
			key string
			id  int
		}{
			{roleNasubSuper, roleID(roleNasubSuper)}, {roleNasubAdmin, roleID(roleNasubAdmin)},
		} {
			if role.id == 0 {
				continue
			}
			if err := grantMenus(role.id, adminMenus...); err != nil {
				return err
			}
			if err := policy(role.key, adminAPIs); err != nil {
				return err
			}
		}
		if id := roleID(roleNasubPortal); id > 0 {
			if err := grantMenus(id, portalMenus...); err != nil {
				return err
			}
			if err := policy(roleNasubPortal, portalAPIs); err != nil {
				return err
			}
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
