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

// 工作台「结算记录」页（渠道目录）上线——供应商与子代理登录后各自看自
// 己的日账单，四件事一次做全：
//
//  1. sys_api 9661/9662 登记（GET /api/v1/nasub/portal/settlements 清单
//     与 GET /api/v1/nasub/portal/settlements/:id/items 明细——9660 已被
//     结算修复迁移占用，顺延两号）；
//  2. casbin_rule 播种：「供应商」「子供应商」两角色 × 两个 GET 策略行
//     ——工作台路由不在 CasbinExclude，AuthCheckRole 对非 admin 账号按显
//     式策略行放行（口径与 1844000000000 / 1845000000000 相同）；
//  3. 菜单「渠道 9584 → 结算记录 9594」播种（9594 从未落过号、也不在清
//     场迁移的死号段里；sort 4 排在密钥管理 9600 之后）；
//  4. sys_role_menu 授权两个工作台角色。
//
// 可见口径写在服务端（PortalList/PortalItems 只认调用者）：供应商与子代
// 理各自一本账，明细只能看自己的账单。只读页，无按钮位。
//
// 幂等：upsert、NOT EXISTS 播策略与授权；角色未播种（迁移链未跑全）时
// 零行通过，角色管理页可后补。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1848000000000NasubPortalSettlements)
}

const (
	nasubPortalSettlementsMenu = 9594 // 结算记录（工作台页面）
	// 两个工作台端点的 sys_api 号位
	nasubPortalSettlementsListApi  = 9661
	nasubPortalSettlementsItemsApi = 9662
)

var nasubPortalSettlementsPaths = []string{
	"/api/v1/nasub/portal/settlements",
	"/api/v1/nasub/portal/settlements/:id/items",
}

func _1848000000000NasubPortalSettlements(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// ---- 1. 接口登记 ----
		apis := []adminmodels.SysApi{
			{Id: nasubPortalSettlementsListApi, Handle: "go-admin/app/nasub/apis.Settlements.PortalSettlements", Title: "我的结算账单", Path: nasubPortalSettlementsPaths[0], Type: "SYS", Action: "GET"},
			{Id: nasubPortalSettlementsItemsApi, Handle: "go-admin/app/nasub/apis.Settlements.PortalItems", Title: "我的账单明细", Path: nasubPortalSettlementsPaths[1], Type: "SYS", Action: "GET"},
		}
		for i := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", apis[i].Id, &apis[i]); err != nil {
				return err
			}
		}

		// ---- 2. casbin 策略：两工作台角色 × 两个 GET ----
		var roles []adminmodels.SysRole
		if err := tx.Where("role_key IN ?", []string{models.RoleKeyPortal, models.RoleKeyPortalSub}).
			Find(&roles).Error; err != nil {
			return err
		}
		for _, role := range roles {
			for _, path := range nasubPortalSettlementsPaths {
				if err := tx.Exec(
					"INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) SELECT 'p', ?, ?, 'GET', '', '', '' WHERE NOT EXISTS (SELECT 1 FROM casbin_rule WHERE ptype='p' AND v0=? AND v1=? AND v2='GET')",
					role.RoleKey, path, role.RoleKey, path).Error; err != nil {
					return err
				}
			}
		}

		// ---- 3. 菜单：「渠道 9584 → 结算记录 9594」----
		// 目录由 1831000000000 播种；缺行说明迁移链断裂
		var dir adminmodels.SysMenu
		if err := tx.Where("menu_id = ?", nasubChannelDir).First(&dir).Error; err != nil {
			return err
		}
		page := adminmodels.SysMenu{MenuId: nasubPortalSettlementsMenu, MenuName: "NaSubPortalSettlements",
			Title: "结算记录", Icon: "money", Path: "/nasub/portal/settlements",
			Paths:    dir.Paths + "/" + strconv.Itoa(nasubPortalSettlementsMenu),
			MenuType: "C", ParentId: nasubChannelDir, Component: "/nasub/portal/settlements/index",
			Sort: 4, Visible: "0", IsFrame: "1"}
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
