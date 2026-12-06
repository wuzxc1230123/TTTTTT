package version

import (
	"runtime"
	"strconv"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 「失联渠道」独立页（/nasub/admin/lost-channels，菜单 id 9536）：批次
// （主表）status、渠道 want_status 与远端实际（快照）未收敛的渠道对账页。
// 同批登记三条新 API（sys_api 9512+49/50/51）——GET /nasub/supplies 上一批
// （1800900000000 前后）已上线但漏了 casbin 登记，这里一并补上。后台可见
// 面走 admin 的 sys_role_menu 固化口径（1800700000000 起在「角色管理」里
// 配，AuthCheckRole 豁免 Enforce），不再单独授角色模板。幂等：upsert。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1802400000000NasubLostChannelsMenu)
}

func _1802400000000NasubLostChannelsMenu(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		page := adminmodels.SysMenu{MenuId: 9536, MenuName: "NaSubAdminLostChannels", Title: "失联渠道",
			Icon: "link", Path: "/nasub/admin/lost-channels", MenuType: "C", ParentId: nasubAdminDirId,
			Component: "/nasub/admin/lost-channels/index", Sort: 9, Visible: "0", IsFrame: "1"}
		page.Paths = "/0/" + strconv.Itoa(page.ParentId) + "/" + strconv.Itoa(page.MenuId)
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", page.MenuId, &page); err != nil {
			return err
		}

		apis := []adminmodels.SysApi{
			{Id: nasubApiP2Base + 49, Handle: "go-admin/app/nasub/apis.Channels.Supplies", Title: "批次列表", Path: "/api/v1/nasub/supplies", Type: "SYS", Action: "GET"},
			{Id: nasubApiP2Base + 50, Handle: "go-admin/app/nasub/apis.Channels.SetSupplyStatus", Title: "批次启停", Path: "/api/v1/nasub/supplies/:id/status", Type: "SYS", Action: "POST"},
			{Id: nasubApiP2Base + 51, Handle: "go-admin/app/nasub/apis.Channels.LostSync", Title: "失联渠道", Path: "/api/v1/nasub/channels/lost-sync", Type: "SYS", Action: "GET"},
		}
		for _, a := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", a.Id, &a); err != nil {
				return err
			}
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
