package version

import (
	"fmt"
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 「供应商工作台 · 请求日志」：与后台「供货管理 · 请求日志」同一份数据的
// portal 读侧——主表 + 明细两条 GET 接口（/nasub/portal/request-logs…），
// 归属由服务端写死为调用者本人（apis.RequestLogOwn，不接受 user_id 参数）。
//
// 数据：菜单 9615（供应商工作台目录下）、接口 9587/9588（P2 段续）。
// casbin 与菜单授 nasub_portal / nasub_portal_master 两个工作台角色
// （后台角色不给：后台已有自己的全可见集页面；平台 admin 账号在
// AuthCheckRole 里豁免 Enforce，路由本身可达，菜单不给）。幂等：upsert
// + NOT EXISTS。版本号 1803700000000：1803600000000 已被
// nasub_settle_bill_channels 占用——同版本号的后注册者会静默覆盖先注册
// 者，见 AGENTS.md 的迁移清单。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1803700000000NasubPortalRequestLog)
}

func _1803700000000NasubPortalRequestLog(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		page := adminmodels.SysMenu{MenuId: 9615, MenuName: "NaSubPortalRequestLogs", Title: "请求日志",
			Icon: "chart", Path: "/portal/request-logs", MenuType: "C", ParentId: workspaceDir,
			Component: "/nasub/portal/request-logs/index", Sort: 8, Visible: "0", IsFrame: "1"}
		page.Paths = "/0/" + fmt.Sprint(page.ParentId) + "/" + fmt.Sprint(page.MenuId)
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", page.MenuId, &page); err != nil {
			return err
		}

		apis := []adminmodels.SysApi{
			{Id: nasubApiP2Base + 75, Handle: "go-admin/app/nasub/apis.RequestLogOwn.OwnSupplies", Title: "我的请求日志主表",
				Path: "/api/v1/nasub/portal/request-logs/supplies", Type: "SYS", Action: "GET"},
			{Id: nasubApiP2Base + 76, Handle: "go-admin/app/nasub/apis.RequestLogOwn.OwnList", Title: "我的请求日志明细",
				Path: "/api/v1/nasub/portal/request-logs", Type: "SYS", Action: "GET"},
		}
		for _, a := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", a.Id, &a); err != nil {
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
		for _, key := range []string{roleNasubPortal, roleNasubPortalMaster} {
			id := roleID(key)
			if id == 0 {
				continue // 角色模板被删：授予跳过，代码不依赖角色
			}
			if err := tx.Exec(
				"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
				id, page.MenuId, id, page.MenuId).Error; err != nil {
				return err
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
