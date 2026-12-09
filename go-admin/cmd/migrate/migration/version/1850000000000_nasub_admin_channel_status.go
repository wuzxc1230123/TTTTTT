package version

import (
	"runtime"
	"strconv"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 后台「渠道管理」行级启停上线，三件事：
//
//  1. sys_api 9667 登记（POST /nasub/admin/channels/status——9666 已被子
//     供应商占用，顺延一号）；
//  2. 菜单按钮「渠道管理 9593 → 渠道启停 9653」播种（9653 是 sys_menu 的
//     下一个空号：9593-9594 与 9600-9652 各归其主，9653 在任何 sys_menu
//     登记里都没用过——9653 出现在 sys_api 序列里是另一张表的事）；按
//     钮权限键 nasub:adminchannels:status 与既有 test 键同前缀；
//  3. sys_role_menu 授权 admin（admin 账号在 AuthCheckRole 里豁免 Enforce）。
//
// 语义：聚批渠道上有同伴密钥（未摘除的）时停用 = 摘钥（Excluded，对账轮
// 重写钥串，渠道与同伴不受牵连）、启用 = 接回；独占渠道走渠道级启停（对
// 账轮 SetStatus 到站点）。本地意图先行落库（WantStatus + StatusDirty），
// 站点同步进行中——与密钥级停启同一条对账链。无表结构变更。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1850000000000NasubAdminChannelStatus)
}

const (
	nasubAdminChannelsStatusMenu = 9653 // 渠道启停（按钮）
	nasubAdminChannelsStatusApi  = 9667 // sys_api id
)

func _1850000000000NasubAdminChannelStatus(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// ---- 1. 接口登记 ----
		api := adminmodels.SysApi{
			Id: nasubAdminChannelsStatusApi, Handle: "go-admin/app/nasub/apis.AdminSupplyKeys.ChannelStatus",
			Title: "渠道启停", Path: "/api/v1/nasub/admin/channels/status", Type: "SYS", Action: "POST",
		}
		if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", api.Id, &api); err != nil {
			return err
		}

		// ---- 2. 按钮：「渠道管理 9593 → 渠道启停 9653」----
		page := adminmodels.SysMenu{MenuId: nasubAdminChannelsStatusMenu, MenuName: "NaSubAdminChannelsStatus",
			Title: "渠道启停", MenuType: "F", ParentId: nasubAdminChannelsMenu,
			Permission: "nasub:adminchannels:status", Sort: 2, Visible: "0", IsFrame: "1"}
		page.Paths = "/0/" + strconv.Itoa(nasubAdminOpsDir) + "/" + strconv.Itoa(nasubAdminChannelsMenu) +
			"/" + strconv.Itoa(nasubAdminChannelsStatusMenu)
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", page.MenuId, &page); err != nil {
			return err
		}

		// ---- 3. 授权：按钮授 admin（admin 账号豁免 Enforce）----
		var admin adminmodels.SysRole
		if err := tx.Where("role_key = ?", "admin").First(&admin).Error; err != nil {
			return err // 基础种子必然建 admin 角色；缺角色说明库未初始化
		}
		if err := tx.Exec(
			"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
			admin.RoleId, page.MenuId, admin.RoleId, page.MenuId).Error; err != nil {
			return err
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
