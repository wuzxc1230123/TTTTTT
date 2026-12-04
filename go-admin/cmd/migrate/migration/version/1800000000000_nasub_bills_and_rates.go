package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 结算体系重构的种子：渠道折扣下沉 + 每日账单。五件事：
// 1) 新表 nasub_settle_bill（每日结算记录，未结算/已结算状态机）与
//    nasub_rate_apply（特殊折扣申请：按模板申请，管理员审批）；
// 2) 删除 nasub_channel.settle_rate 列——渠道不再保存折扣，生效价 =
//    最新通过的 (owner, template) 特殊折扣 > 模板价 > 1；
// 3) 后台菜单 9532「折扣审批」+ 按钮位 9533（nasub:rates:review），
//    授予两个管理员角色；
// 4) 工作台菜单 9613「折扣申请」+ 按钮位 9614（nasub:rates:apply），
//    授予 nasub_portal 与 nasub_portal_master 两个角色（子供应商也在
//    工作台里，同样可以为自己的模板申请折扣）；
// 5) sys_api 9572-9575 登记 portal 与 admin 各两条 + casbin 策略。
//
// 幂等：AutoMigrate 建表、HasColumn 守卫删列、菜单/接口 upsert、
// 授权与策略 NOT EXISTS。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1800000000000NasubBillsAndRates)
}

const (
	nasubRateReviewMenu = 9532 // 折扣审批（后台，9531 之后）
	nasubRateReviewBtn  = 9533 // 审批按钮位
	nasubRateApplyMenu  = 9613 // 折扣申请（工作台，9612 之后）
	nasubRateApplyBtn   = 9614 // 发起申请按钮位
	nasubRatesApiBase   = 9572 // sys_api id 段（9571 之后）
)

func _1800000000000NasubBillsAndRates(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// 1) 新表
		if err := tx.AutoMigrate(&models.SettleBill{}, &models.RateApply{}); err != nil {
			return err
		}
		// 2) 渠道折扣列下线（gorm Migrator 跨方言安全；老库删列、新链补建后删）
		if tx.Migrator().HasColumn(&models.Channel{}, "settle_rate") {
			if err := tx.Migrator().DropColumn(&models.Channel{}, "settle_rate"); err != nil {
				return err
			}
		}

		// 3) 菜单：后台「折扣审批」+ 按钮位
		page := adminmodels.SysMenu{MenuId: nasubRateReviewMenu, MenuName: "NaSubRateApplies", Title: "折扣审批",
			Icon: "money", Path: "/nasub/admin/rate-applies", Component: "/nasub/admin/rate-applies/index",
			Sort: 4, Visible: "0", IsFrame: "1"}
		page.ParentId, page.MenuType, page.Paths = nasubAdminDirId, "C", "/0/9500/9532"
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", page.MenuId, &page); err != nil {
			return err
		}
		button := adminmodels.SysMenu{MenuId: nasubRateReviewBtn, MenuName: "NaSubRateAppliesReview", Title: "通过/驳回",
			MenuType: "F", ParentId: nasubRateReviewMenu, Permission: "nasub:rates:review", Sort: 1,
			Visible: "0", IsFrame: "1", Paths: "/0/9500/9532/9533"}
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", button.MenuId, &button); err != nil {
			return err
		}
		// 4) 工作台「折扣申请」+ 按钮位
		portalPage := adminmodels.SysMenu{MenuId: nasubRateApplyMenu, MenuName: "NaSubPortalRateApplies", Title: "折扣申请",
			Icon: "money", Path: "/portal/rate-applies", Component: "/nasub/portal/rate-applies/index",
			Sort: 5, Visible: "0", IsFrame: "1"}
		portalPage.ParentId, portalPage.MenuType, portalPage.Paths = workspaceDir, "C", "/0/9600/9613"
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", portalPage.MenuId, &portalPage); err != nil {
			return err
		}
		portalBtn := adminmodels.SysMenu{MenuId: nasubRateApplyBtn, MenuName: "NaSubPortalRateApply", Title: "发起申请",
			MenuType: "F", ParentId: nasubRateApplyMenu, Permission: "nasub:rates:apply", Sort: 1,
			Visible: "0", IsFrame: "1", Paths: "/0/9600/9613/9614"}
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", portalBtn.MenuId, &portalBtn); err != nil {
			return err
		}

		// 5) sys_api + casbin
		type seedApi struct {
			id                  int
			handle, title, path string
			method              string
		}
		apis := []seedApi{
			{nasubRatesApiBase, "go-admin/app/nasub/apis.RateApplies.ListRateApplies", "折扣申请列表", "/api/v1/nasub/rate-applies", "GET"},
			{nasubRatesApiBase + 1, "go-admin/app/nasub/apis.RateApplies.ReviewRateApply", "审批折扣申请", "/api/v1/nasub/rate-applies/:id/review", "POST"},
			{nasubRatesApiBase + 2, "go-admin/app/nasub/apis.RateApplies.ListOwnRateApplies", "我的折扣申请", "/api/v1/nasub/portal/rate-applies", "GET"},
			{nasubRatesApiBase + 3, "go-admin/app/nasub/apis.RateApplies.CreateRateApply", "发起折扣申请", "/api/v1/nasub/portal/rate-applies", "POST"},
		}
		for _, a := range apis {
			row := adminmodels.SysApi{Id: a.id, Handle: a.handle, Title: a.title, Path: a.path, Type: "SYS", Action: a.method}
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", a.id, &row); err != nil {
				return err
			}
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
		roleID := func(key string) int {
			var r adminmodels.SysRole
			if err := tx.Where("role_key = ?", key).First(&r).Error; err != nil {
				return 0
			}
			return r.RoleId
		}

		// 后台两角色：审批页 + 全部四条接口（列表含跨供应商视角）
		adminAPIs := map[string]bool{
			"GET /api/v1/nasub/rate-applies":             true,
			"POST /api/v1/nasub/rate-applies/:id/review": true,
		}
		for _, key := range []string{roleNasubSuper, roleNasubAdmin} {
			if id := roleID(key); id > 0 {
				if err := grantMenus(id, nasubRateReviewMenu, nasubRateReviewBtn); err != nil {
					return err
				}
				if err := policy(key, adminAPIs); err != nil {
					return err
				}
			}
		}
		// 工作台两角色：申请页 + portal 两条接口（所有供应商都能申请）
		portalAPIs := map[string]bool{
			"GET /api/v1/nasub/portal/rate-applies":  true,
			"POST /api/v1/nasub/portal/rate-applies": true,
		}
		for _, key := range []string{roleNasubPortal, roleNasubPortalMaster} {
			if id := roleID(key); id > 0 {
				if err := grantMenus(id, nasubRateApplyMenu, nasubRateApplyBtn); err != nil {
					return err
				}
				if err := policy(key, portalAPIs); err != nil {
					return err
				}
			}
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
