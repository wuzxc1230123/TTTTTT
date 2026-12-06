package version

import (
	"runtime"
	"strconv"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 「结账日志」页面：跨供应商查看所有人的结账流水。接口登记，菜单挂
// 「供货管理」目录；工作台角色不授（供应商看自己的流水走已有的
// /settlements）。后台可见面走 admin 的 sys_role_menu 固化口径
// （1800700000000，AuthCheckRole 豁免 Enforce），不再单独授角色模板。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1794997549116NasubSettlementLog)
}

func _1794997549116NasubSettlementLog(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		row := adminmodels.SysApi{Id: nasubApiP2Base + 28, Handle: "go-admin/app/nasub/apis.ReadSide.AllSettlements",
			Title: "结账日志", Path: "/api/v1/nasub/settlements/all", Type: "SYS", Action: "GET"}
		if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", row.Id, &row); err != nil {
			return err
		}
		menu := adminmodels.SysMenu{MenuId: 9520, MenuName: "NaSubSettlementLog", Title: "结账日志",
			Icon: "money", Path: "/nasub/settlement-log", MenuType: "C", ParentId: nasubAdminDirId,
			Component: "/nasub/settlement-log/index", Sort: 5, Visible: "0", IsFrame: "1"}
		menu.Paths = "/0/" + strconv.Itoa(nasubAdminDirId) + "/9520"
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", menu.MenuId, &menu); err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
