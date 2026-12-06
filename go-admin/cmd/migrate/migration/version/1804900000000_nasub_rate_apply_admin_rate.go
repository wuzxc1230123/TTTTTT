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

// 折扣直调：管理员在「供应商管理」页按用户查看/设定折扣（不再只能等
// 供应商申请）。四件事：
// 1) nasub_rate_apply 加 source（1 供应商申请 / 2 管理员直调，直调行落库
//    即已通过，解析链「最新通过的行生效」对两者一视同仁）与 review_note
//    （驳回理由/分组调价作废/管理员撤销的备注列）；
// 2) 供应商管理页按钮位 9542（nasub:users:rates「折扣」）；
// 3) sys_api 9591-9593 登记 GET/PUT/DELETE /nasub/users/:id/rates 三条；
// 4) 后台可见面走 admin 的 sys_role_menu 固化口径（1800700000000，
//    AuthCheckRole 豁免 Enforce；改分组折扣自动作废该组全部特殊折扣走
//    既有 PUT /nasub/channel-groups/:id，无需新接口）。
//
// 幂等：AutoMigrate 加列、菜单/接口 upsert。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1804900000000NasubRateApplyAdminRate)
}

const (
	// 9516（供应商管理）的按钮位 9517-9519 已占，9542 是首个未占用 id。
	nasubUsersRatesMenu = 9542
	nasubUserRatesApiID = 9591 // sys_api 段 9591-9593（9590 之后）
	nasubUserRatesPath  = "/api/v1/nasub/users/:id/rates"
)

func _1804900000000NasubRateApplyAdminRate(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// 1) 加列（AutoMigrate 对存量库 ADD COLUMN，默认值随列生效）
		if err := tx.AutoMigrate(&models.RateApply{}); err != nil {
			return err
		}
		// 防御性回填：个别方言 ADD COLUMN 不回填默认值时兜底为「供应商申请」。
		if err := tx.Exec(`UPDATE nasub_rate_apply SET source = 1 WHERE source IS NULL OR source = 0`).Error; err != nil {
			return err
		}

		// 2) 供应商管理页「折扣」按钮位
		button := adminmodels.SysMenu{MenuId: nasubUsersRatesMenu, MenuName: "NaSubUsersRates",
			Title: "折扣", MenuType: "F", ParentId: nasubUsersMenu, Permission: "nasub:users:rates",
			Sort: 4, Visible: "0", IsFrame: "1", Paths: "/0/9500/9516/" + strconv.Itoa(nasubUsersRatesMenu)}
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", button.MenuId, &button); err != nil {
			return err
		}

		// 3) sys_api：查看 / 设定 / 恢复分组价
		type seedApi struct {
			id                  int
			handle, title, path string
			method              string
		}
		apis := []seedApi{
			{nasubUserRatesApiID, "go-admin/app/nasub/apis.UserRates.GetUserRates", "用户折扣视图", nasubUserRatesPath, "GET"},
			{nasubUserRatesApiID + 1, "go-admin/app/nasub/apis.UserRates.SetUserRate", "设定用户折扣", nasubUserRatesPath, "PUT"},
			{nasubUserRatesApiID + 2, "go-admin/app/nasub/apis.UserRates.ResetUserRate", "恢复用户分组价", nasubUserRatesPath + "/:groupId", "DELETE"},
		}
		for _, a := range apis {
			row := adminmodels.SysApi{Id: a.id, Handle: a.handle, Title: a.title, Path: a.path, Type: "SYS", Action: a.method}
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", a.id, &row); err != nil {
				return err
			}
		}

		// 4) 按钮位 9542 与接口策略不再授角色模板：admin 的可见面走
		// sys_role_menu 固化口径（1800700000000），账号豁免 Enforce。
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
