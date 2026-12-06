package version

import (
	"runtime"
	"strconv"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 供应商管理页（/nasub/users）补「修改」操作（此前整页只有
// 创建/设为供应商/取消/结账，账号建错只能重建）：按钮位 9519
// （nasub:users:update）与接口 PUT /api/v1/nasub/users/:id（sys_api 9577，
// 9576 已被折扣模板段占用）。后台可见面走 admin 的 sys_role_menu 固化
// 口径（1800700000000，AuthCheckRole 豁免 Enforce），不再单独授角色模板。
// 9519 曾是已下线的「使用日志」页（1796100000000 删除），此处复用为按钮位。
//
// 幂等：菜单/接口 upsert、授权与策略 NOT EXISTS。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1800500000000NasubUserUpdate)
}

const (
	nasubUsersUpdateMenu  = 9519 // 供应商管理页的「修改」按钮位（9518 之后）
	nasubUserUpdateApiId  = 9577 // sys_api id 段（9576 之后）
	nasubUserUpdatePath   = "/api/v1/nasub/users/:id"
	nasubUserUpdateMethod = "PUT"
)

func _1800500000000NasubUserUpdate(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		button := adminmodels.SysMenu{MenuId: nasubUsersUpdateMenu, MenuName: "NaSubUsersUpdate",
			Title: "修改", MenuType: "F", ParentId: nasubUsersMenu, Permission: "nasub:users:update",
			Sort: 3, Visible: "0", IsFrame: "1", Paths: "/0/9500/9516/" + strconv.Itoa(nasubUsersUpdateMenu)}
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", button.MenuId, &button); err != nil {
			return err
		}
		api := adminmodels.SysApi{Id: nasubUserUpdateApiId,
			Handle: "go-admin/app/nasub/apis.Suppliers.UpdateSupplier", Title: "修改供应商",
			Path: nasubUserUpdatePath, Type: "SYS", Action: nasubUserUpdateMethod}
		if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", api.Id, &api); err != nil {
			return err
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
