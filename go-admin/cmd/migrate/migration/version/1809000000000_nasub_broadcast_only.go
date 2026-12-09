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

// nasub 收缩为「只有播报」：整个迁移链上的 nasub 业务迁移（渠道/站点/模板/
// 结算/费率/日志/看板…）已从注册表移除，本迁移是唯一幸存的 nasub 迁移，
// 四件事一次做全（对新库是干净安装，对旧库是清场）：
//
//  1. nasub 业务表全部 DROP（播报/审计/门户档案三张除外——旧库里的渠道、
//     结算、凭据数据随表删除，这是「只保留播报」的既定口径）；
//  2. nasub 菜单/按钮位、sys_api、casbin、工作台三角色及其授权全清，只留
//     「配置与运维 9547 → 播报管理 9544」一条线；
//  3. nasub_broadcast / nasub_audit_log / nasub_portal_profile 建表
//     （AutoMigrate 补齐即幂等；后两张原本由已删除的 1794997549096 建）；
//  4. sys_api 9590-9595 与播报菜单播种（口径与原 1807300000000 相同）。
//
// 幂等：AutoMigrate、upsert、NOT EXISTS 授权、DROP IF EXISTS、删除按范围
// 不存在即零行。播报不需要主密钥：此后部署不再要求 NASUB_MASTER_KEY。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1809000000000NasubBroadcastOnly)
}

const (
	nasubBroadcastMenu    = 9544 // 播报管理
	nasubBroadcastBtnBase = 9548 // 播报按钮位段
	nasubBroadcastApiBase = 9590 // sys_api id 段
	nasubAdminOpsDir      = 9547 // 配置与运维目录（9544 的父菜单）
)

// nasubRemovedMenuIds 是本次清场要删的菜单 id 全集（页面/目录/按钮位一并）：
// nasub 菜单段 9500-9546 与门户工作台段 9600-9631 的全部号位。按范围枚举
// 而非逐条点名——基址+偏移生成的按钮位查不胜查；多出的号位在本表里没有
// 行，删除即零行，无害。保留段 9544/9547/9548-9551 除外（9590-9595 是
// sys_api 段，sys_menu 里本无行，删之亦零行）。
var nasubRemovedMenuIds = []int{
	9500, 9501, 9502, 9503, 9504, 9505, 9506, 9507, 9508, 9509, 9510, 9511,
	9512, 9513, 9514, 9515, 9516, 9517, 9518, 9519, 9520, 9521, 9522, 9523,
	9524, 9525, 9526, 9527, 9528, 9529, 9530, 9531, 9532, 9533, 9534, 9535,
	9536, 9537, 9538, 9539, 9540, 9541, 9542, 9543, 9545, 9546, 9552, 9553,
	9554, 9555, 9556, 9557, 9558, 9559, 9560, 9561, 9562, 9563, 9564, 9565,
	9566, 9567, 9568, 9569, 9570, 9571, 9572, 9573, 9574, 9575, 9576, 9577,
	9578, 9579, 9580, 9581, 9582, 9583, 9584, 9585, 9586, 9587, 9588, 9589,
	9590, 9591, 9592, 9593, 9594, 9595, 9596, 9597, 9598, 9599, 9600, 9601,
	9602, 9603, 9604, 9605, 9606, 9607, 9608, 9609, 9610, 9611, 9612, 9613,
	9614, 9615, 9616, 9617, 9618, 9619, 9620, 9621, 9622, 9623, 9624, 9625,
	9626, 9627, 9628, 9629, 9630, 9631, 9632, 9633, 9634, 9635, 9636, 9637,
	9638, 9639, 9640, 9641, 9642, 9643, 9644, 9645, 9646, 9647, 9648, 9649,
	9650,
}

// nasubRemovedRoleKeys 是随门户一起退场的工作台角色。
var nasubRemovedRoleKeys = []string{"nasub_portal", "nasub_portal_master", "nasub_portal_sub"}

// nasubDroppedTables 是不再有代码引用的 nasub 业务表（保留
// nasub_broadcast / nasub_audit_log / nasub_portal_profile 三张）。
var nasubDroppedTables = []string{
	"nasub_api_token",
	"nasub_bill_check",
	"nasub_board_cache",
	"nasub_channel",
	"nasub_channel_anomaly",
	"nasub_channel_group",
	"nasub_channel_placement",
	"nasub_master_check",
	"nasub_pool",
	"nasub_proxy_pool",
	"nasub_rate_apply",
	"nasub_request_log",
	"nasub_request_log_cursor",
	"nasub_resync_job",
	"nasub_settle_bill",
	"nasub_settle_bill_channel",
	"nasub_settle_run",
	"nasub_settlement",
	"nasub_settlement_item",
	"nasub_supply",
	"nasub_template",
	"nasub_type_models",
	"nasub_type_rates",
	"nasub_upstream_grant",
	"nasub_worker_lease",
}

func _1809000000000NasubBroadcastOnly(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&models.Broadcast{}, &models.AuditLog{}, &models.PortalProfile{}); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		// ---- 1. 清场：菜单-接口规则子行先行（FK 指向 sys_menu 与 sys_api）----
		tx.Exec("DELETE FROM sys_menu_api_rule WHERE sys_menu_menu_id IN (?)", nasubRemovedMenuIds)
		tx.Exec("DELETE FROM sys_menu_api_rule WHERE sys_api_id IN (SELECT id FROM sys_api WHERE path LIKE ?)", "/api/v1/nasub/%")
		// ---- 2. 清场：sys_api（9500 段全部，播报六条除外）与它们的 casbin ----
		tx.Exec("DELETE FROM sys_api WHERE id >= ? AND id NOT IN (?, ?, ?, ?, ?, ?)",
			9500, nasubBroadcastApiBase, nasubBroadcastApiBase+1, nasubBroadcastApiBase+2,
			nasubBroadcastApiBase+3, nasubBroadcastApiBase+4, nasubBroadcastApiBase+5)
		tx.Exec("DELETE FROM sys_api WHERE path LIKE ? AND path NOT LIKE ?", "/api/v1/nasub/%", "%broadcasts%")
		tx.Exec("DELETE FROM casbin_rule WHERE v1 LIKE ? AND v1 NOT LIKE ?", "/api/v1/nasub/%", "%broadcasts%")
		// ---- 3. 清场：工作台三角色及其全部授权 ----
		tx.Exec("DELETE FROM sys_user_role WHERE role_id IN (SELECT role_id FROM sys_role WHERE role_key IN (?, ?, ?))",
			nasubRemovedRoleKeys[0], nasubRemovedRoleKeys[1], nasubRemovedRoleKeys[2])
		tx.Exec("DELETE FROM sys_role_menu WHERE role_id IN (SELECT role_id FROM sys_role WHERE role_key IN (?, ?, ?))",
			nasubRemovedRoleKeys[0], nasubRemovedRoleKeys[1], nasubRemovedRoleKeys[2])
		tx.Exec("DELETE FROM casbin_rule WHERE v0 IN (?, ?, ?)",
			nasubRemovedRoleKeys[0], nasubRemovedRoleKeys[1], nasubRemovedRoleKeys[2])
		tx.Exec("DELETE FROM sys_role WHERE role_key IN (?, ?, ?)",
			nasubRemovedRoleKeys[0], nasubRemovedRoleKeys[1], nasubRemovedRoleKeys[2])
		// ---- 4. 清场：菜单与角色-菜单授权（播报线之外全部）----
		tx.Exec("DELETE FROM sys_role_menu WHERE menu_id IN (?)", nasubRemovedMenuIds)
		tx.Exec("DELETE FROM sys_menu WHERE menu_id IN (?)", nasubRemovedMenuIds)
		// ---- 5. 清场：业务表（旧库里的渠道/结算/凭据数据随之删除——既定口径）----
		for _, t := range nasubDroppedTables {
			if err := tx.Exec("DROP TABLE IF EXISTS " + t).Error; err != nil {
				return err
			}
		}

		// ---- 6. 播报播种：接口登记（与原 1807300000000 同口径）----
		apis := []adminmodels.SysApi{
			{Id: nasubBroadcastApiBase, Handle: "go-admin/app/nasub/apis.Broadcasts.List", Title: "播报列表", Path: "/api/v1/nasub/broadcasts", Type: "SYS", Action: "GET"},
			{Id: nasubBroadcastApiBase + 1, Handle: "go-admin/app/nasub/apis.Broadcasts.Create", Title: "发布播报", Path: "/api/v1/nasub/broadcasts", Type: "SYS", Action: "POST"},
			{Id: nasubBroadcastApiBase + 2, Handle: "go-admin/app/nasub/apis.Broadcasts.Update", Title: "修改播报", Path: "/api/v1/nasub/broadcasts/:id", Type: "SYS", Action: "PUT"},
			{Id: nasubBroadcastApiBase + 3, Handle: "go-admin/app/nasub/apis.Broadcasts.Status", Title: "播报启停", Path: "/api/v1/nasub/broadcasts/:id/status", Type: "SYS", Action: "POST"},
			{Id: nasubBroadcastApiBase + 4, Handle: "go-admin/app/nasub/apis.Broadcasts.Remove", Title: "删除播报", Path: "/api/v1/nasub/broadcasts/:id", Type: "SYS", Action: "DELETE"},
			{Id: nasubBroadcastApiBase + 5, Handle: "go-admin/app/nasub/apis.Broadcasts.Active", Title: "生效播报（播报条）", Path: "/api/v1/nasub/broadcasts/active", Type: "SYS", Action: "GET"},
		}
		for i := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", apis[i].Id, &apis[i]); err != nil {
				return err
			}
		}

		// ---- 7. 播报播种：菜单「配置与运维 9547 → 播报管理 9544 + 按钮位」----
		menu := func(m adminmodels.SysMenu) error {
			return upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", m.MenuId, &m)
		}
		dir := adminmodels.SysMenu{MenuId: nasubAdminOpsDir, MenuName: "NaSubAdminOpsDir",
			Title: "配置与运维", Icon: "tool", Path: "/nasub-ops", Paths: "/0/" + strconv.Itoa(nasubAdminOpsDir),
			MenuType: "M", ParentId: 0, Component: "Layout", Sort: 115, Visible: "0", IsFrame: "1"}
		if err := menu(dir); err != nil {
			return err
		}
		page := adminmodels.SysMenu{MenuId: nasubBroadcastMenu, MenuName: "NaSubAdminBroadcasts",
			Title: "播报管理", Icon: "message", Path: "/nasub/admin/broadcasts",
			Paths:    dir.Paths + "/" + strconv.Itoa(nasubBroadcastMenu),
			MenuType: "C", ParentId: nasubAdminOpsDir, Component: "/nasub/admin/broadcasts/index",
			Sort: 8, Visible: "0", IsFrame: "1"}
		if err := menu(page); err != nil {
			return err
		}
		buttons := []adminmodels.SysMenu{
			{MenuId: nasubBroadcastBtnBase, MenuName: "NaSubBroadcastsAdd", Title: "发布", MenuType: "F", ParentId: nasubBroadcastMenu, Permission: "nasub:broadcasts:add", Sort: 1, Visible: "0", IsFrame: "1"},
			{MenuId: nasubBroadcastBtnBase + 1, MenuName: "NaSubBroadcastsEdit", Title: "修改", MenuType: "F", ParentId: nasubBroadcastMenu, Permission: "nasub:broadcasts:edit", Sort: 2, Visible: "0", IsFrame: "1"},
			{MenuId: nasubBroadcastBtnBase + 2, MenuName: "NaSubBroadcastsStatus", Title: "启停", MenuType: "F", ParentId: nasubBroadcastMenu, Permission: "nasub:broadcasts:status", Sort: 3, Visible: "0", IsFrame: "1"},
			{MenuId: nasubBroadcastBtnBase + 3, MenuName: "NaSubBroadcastsRemove", Title: "删除", MenuType: "F", ParentId: nasubBroadcastMenu, Permission: "nasub:broadcasts:remove", Sort: 4, Visible: "0", IsFrame: "1"},
		}
		for i := range buttons {
			buttons[i].Paths = page.Paths + "/" + strconv.Itoa(buttons[i].MenuId)
			if err := menu(buttons[i]); err != nil {
				return err
			}
		}

		// ---- 8. 授权：菜单与按钮位授 admin（admin 账号豁免 Enforce，
		//         active GET 无需 casbin 行；门户工作台角色已随清场退场）----
		var admin adminmodels.SysRole
		if err := tx.Where("role_key = ?", "admin").First(&admin).Error; err != nil {
			return err // 基础种子必然建 admin 角色；缺角色说明库未初始化
		}
		menuIDs := []int{dir.MenuId, page.MenuId}
		for i := range buttons {
			menuIDs = append(menuIDs, buttons[i].MenuId)
		}
		for _, id := range menuIDs {
			if err := tx.Exec(
				"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
				admin.RoleId, id, admin.RoleId, id).Error; err != nil {
				return err
			}
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
