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

// 「代理池」重新上线（/nasub/admin/proxy-pool，菜单 id 9540）：出口代理的
// 集中管理页（批量入库/删除，列表见心跳状态），后台 worker 按 proxyevery
// 节奏探测保状态。上一版代理池（菜单 9536/9537、接口 +50~+53、表
// nasub_proxy_pool）随 9a0d145 下线，老库残留已被 1801400000000 清掉，
// 9536 已被「失联渠道」复用——本号全部用新号：菜单 9540、接口 9569~9571
// （9566 已弃用、9567 被旧镜像残留占用、9568 是审计日志）。本期只做池子
// 管理与心跳，不接业务分配。幂等：upsert + NOT EXISTS。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1802500000000NasubProxyPoolMenu)
}

func _1802500000000NasubProxyPoolMenu(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.AutoMigrate(&models.ProxyPoolItem{}); err != nil {
			return err
		}
		page := adminmodels.SysMenu{MenuId: 9540, MenuName: "NaSubAdminProxyPool", Title: "代理池",
			Icon: "guide", Path: "/nasub/admin/proxy-pool", MenuType: "C", ParentId: nasubAdminDirId,
			Component: "/nasub/admin/proxy-pool/index", Sort: 10, Visible: "0", IsFrame: "1"}
		page.Paths = "/0/" + strconv.Itoa(page.ParentId) + "/" + strconv.Itoa(page.MenuId)
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", page.MenuId, &page); err != nil {
			return err
		}

		apis := []adminmodels.SysApi{
			{Id: nasubApiP2Base + 57, Handle: "go-admin/app/nasub/apis.ProxyPool.List", Title: "代理池列表", Path: "/api/v1/nasub/proxy-pool", Type: "SYS", Action: "GET"},
			{Id: nasubApiP2Base + 58, Handle: "go-admin/app/nasub/apis.ProxyPool.Create", Title: "代理池入库", Path: "/api/v1/nasub/proxy-pool", Type: "SYS", Action: "POST"},
			{Id: nasubApiP2Base + 59, Handle: "go-admin/app/nasub/apis.ProxyPool.Remove", Title: "代理池删除", Path: "/api/v1/nasub/proxy-pool/:id", Type: "SYS", Action: "DELETE"},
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
		paths := []struct{ path, method string }{
			{"/api/v1/nasub/proxy-pool", "GET"},
			{"/api/v1/nasub/proxy-pool", "POST"},
			{"/api/v1/nasub/proxy-pool/:id", "DELETE"},
		}
		for _, role := range []struct {
			key string
			id  int
		}{
			{roleNasubSuper, roleID(roleNasubSuper)}, {roleNasubAdmin, roleID(roleNasubAdmin)},
		} {
			if role.id == 0 {
				continue
			}
			if err := tx.Exec(
				"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
				role.id, page.MenuId, role.id, page.MenuId).Error; err != nil {
				return err
			}
			for _, p := range paths {
				if err := tx.Exec(
					"INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) SELECT 'p', ?, ?, ?, '', '', '' WHERE NOT EXISTS (SELECT 1 FROM casbin_rule WHERE ptype='p' AND v0=? AND v1=? AND v2=?)",
					role.key, p.path, p.method, role.key, p.path, p.method).Error; err != nil {
					return err
				}
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
