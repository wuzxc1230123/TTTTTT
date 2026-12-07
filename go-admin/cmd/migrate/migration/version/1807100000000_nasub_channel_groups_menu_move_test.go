package version

import (
	"fmt"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	common "go-admin/common/models"
)

// 种子形状照抄存量库（1807000000000 之后的实况）：9538「渠道分组」在后台
// 「渠道管理」9545 组内 sort 3，「配置与运维」9547 组内模型配置 9528 领衔、
// 五页顺延；9539 是 9538 的按钮位。admin 经重同步固化持全部后台 M/C（不含
// 按钮位）；另造一个手工收窄过的角色 ops_min——只持渠道分组及其按钮位，
// 正是搬组后需要补 9547 目录的那类角色。
func seedChannelGroupsMenuMove(t *testing.T, db *gorm.DB) {
	t.Helper()
	roles := []adminmodels.SysRole{
		{RoleName: "系统管理员", RoleKey: "admin", RoleSort: 1},
		{RoleName: "仅渠道分组", RoleKey: "nasub_ops_min", RoleSort: 2},
	}
	if err := db.Create(&roles).Error; err != nil {
		t.Fatalf("seed roles: %v", err)
	}

	const (
		m = "M"
		c = "C"
		f = "F"
	)
	rows := []adminmodels.SysMenu{
		// 渠道管理 9545：渠道、上号、渠道分组、隐藏的渠道模板
		{MenuId: nasubAdminChannelDir, MenuName: "NaSubAdminChannelDir", Title: "渠道管理", Icon: "component", Path: "/nasub-channels", Paths: "/0/9545", MenuType: m, ParentId: 0, Component: "Layout", Sort: 113, Visible: "0", IsFrame: "1"},
		{MenuId: 9510, MenuName: "NaSubAdminChannels", Title: "渠道管理", Path: "/nasub/admin/channels", Paths: "/0/9545/9510", MenuType: c, ParentId: nasubAdminChannelDir, Component: "/nasub/admin/channels/index", Sort: 1, Visible: "0", IsFrame: "1"},
		{MenuId: 9534, MenuName: "NaSubAdminUpload", Title: "上号", Path: "/nasub/admin/upload", Paths: "/0/9545/9534", MenuType: c, ParentId: nasubAdminChannelDir, Component: "/nasub/admin/upload/index", Sort: 2, Visible: "0", IsFrame: "1"},
		{MenuId: nasubChannelGroupsMenu, MenuName: "NaSubChannelGroups", Title: "渠道分组", Path: "/nasub/channel-groups", Paths: "/0/9545/9538", MenuType: c, ParentId: nasubAdminChannelDir, Component: "/nasub/channel-groups/index", Sort: 3, Visible: "0", IsFrame: "1"},
		{MenuId: 9522, MenuName: "NaSubTemplates", Title: "渠道模板", Path: "/nasub/templates", Paths: "/0/9545/9522", MenuType: c, ParentId: nasubAdminChannelDir, Component: "/nasub/templates/index", Sort: 4, Visible: "1", IsFrame: "1"},
		// 配置与运维 9547：模型配置、站点、代理池、失联渠道、同步异常、操作日志
		{MenuId: nasubAdminOpsDir, MenuName: "NaSubAdminOpsDir", Title: "配置与运维", Icon: "tool", Path: "/nasub-ops", Paths: "/0/9547", MenuType: m, ParentId: 0, Component: "Layout", Sort: 115, Visible: "0", IsFrame: "1"},
		{MenuId: 9528, MenuName: "NaSubTypeModels", Title: "模型配置", Path: "/nasub/type-models", Paths: "/0/9547/9528", MenuType: c, ParentId: nasubAdminOpsDir, Component: "/nasub/type-models/index", Sort: 1, Visible: "0", IsFrame: "1"},
		{MenuId: 9501, MenuName: "NaSubPools", Title: "站点管理", Path: "/nasub/pools", Paths: "/0/9547/9501", MenuType: c, ParentId: nasubAdminOpsDir, Component: "/nasub/pools/index", Sort: 2, Visible: "0", IsFrame: "1"},
		{MenuId: 9540, MenuName: "NaSubAdminProxyPool", Title: "代理池", Path: "/nasub/admin/proxy-pool", Paths: "/0/9547/9540", MenuType: c, ParentId: nasubAdminOpsDir, Component: "/nasub/admin/proxy-pool/index", Sort: 3, Visible: "0", IsFrame: "1"},
		{MenuId: 9536, MenuName: "NaSubAdminLostChannels", Title: "失联渠道", Path: "/nasub/admin/lost-channels", Paths: "/0/9547/9536", MenuType: c, ParentId: nasubAdminOpsDir, Component: "/nasub/admin/lost-channels/index", Sort: 4, Visible: "0", IsFrame: "1"},
		{MenuId: 9543, MenuName: "NaSubAdminAnomalies", Title: "同步异常", Path: "/nasub/admin/anomalies", Paths: "/0/9547/9543", MenuType: c, ParentId: nasubAdminOpsDir, Component: "/nasub/admin/anomalies/index", Sort: 5, Visible: "0", IsFrame: "1"},
		{MenuId: 9531, MenuName: "NaSubAdminAuditLogs", Title: "操作日志", Path: "/nasub/admin/auditlogs", Paths: "/0/9547/9531", MenuType: c, ParentId: nasubAdminOpsDir, Component: "/nasub/admin/auditlogs/index", Sort: 6, Visible: "0", IsFrame: "1"},
		// 按钮位（paths 嵌着旧目录段）
		{MenuId: nasubChannelGroupsBtn, MenuName: "NaSubChannelGroupsEdit", Title: "保存", MenuType: f, ParentId: nasubChannelGroupsMenu, Permission: "nasub:channel-groups:edit", Paths: "/0/9545/9538/9539", Visible: "0", IsFrame: "1"},
	}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatalf("seed menus: %v", err)
	}

	grants := map[string][]int{
		"admin":         {nasubAdminChannelDir, nasubAdminOpsDir, 9510, 9534, 9538, 9522, 9528, 9501, 9540, 9536, 9543, 9531},
		"nasub_ops_min": {nasubAdminChannelDir, 9538, nasubChannelGroupsBtn},
	}
	for roleKey, menuIDs := range grants {
		var roleID int
		if err := db.Raw("SELECT role_id FROM sys_role WHERE role_key = ?", roleKey).Scan(&roleID).Error; err != nil || roleID == 0 {
			t.Fatalf("read role %s: %v", roleKey, err)
		}
		for _, id := range menuIDs {
			if err := db.Exec("INSERT INTO sys_role_menu (role_id, menu_id) VALUES (?, ?)", roleID, id).Error; err != nil {
				t.Fatalf("seed grant %s/%d: %v", roleKey, id, err)
			}
		}
	}
}

func openChannelGroupsMenuMoveTables(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&adminmodels.SysRole{}, &adminmodels.SysMenu{}, &common.Migration{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// 搬组后：页面与按钮位只换目录与组内次序；持渠道分组的角色补 9547 目录；
// 其余授权集合前后逐行一致。
func TestChannelGroupsMenuMoveKeepsGrants(t *testing.T) {
	db := openChannelGroupsMenuMoveTables(t)
	seedChannelGroupsMenuMove(t, db)

	// 迁移前抓授权快照（menu_id -> 持有角色集合）；排除 9547，它是本次
	// 刻意新增的目录授权，不属于「不动」的部分。
	snapshot := func(t *testing.T) []struct {
		MenuId  int
		RoleKey string
	} {
		t.Helper()
		var rows []struct {
			MenuId  int
			RoleKey string
		}
		if err := db.Raw("SELECT rm.menu_id AS menu_id, r.role_key AS role_key FROM sys_role_menu rm "+
			"JOIN sys_role r ON r.role_id = rm.role_id "+
			"WHERE rm.menu_id != ? ORDER BY rm.menu_id, r.role_key", nasubAdminOpsDir).Scan(&rows).Error; err != nil {
			t.Fatalf("snapshot: %v", err)
		}
		return rows
	}
	before := snapshot(t)

	if err := _1807100000000NasubChannelGroupsMenuMove(db, "1807100000000"); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	if after := snapshot(t); fmt.Sprint(before) != fmt.Sprint(after) {
		t.Fatalf("grants changed:\nbefore %v\nafter  %v", before, after)
	}

	menu := func(id int) adminmodels.SysMenu {
		t.Helper()
		var got adminmodels.SysMenu
		if err := db.Where("menu_id = ?", id).First(&got).Error; err != nil {
			t.Fatalf("read menu %d: %v", id, err)
		}
		return got
	}

	// 渠道分组落位「配置与运维」：模型配置正下方；语义字段一个不动
	//（URL 与路由名/keep-alive 键都保持原样）。
	got := menu(nasubChannelGroupsMenu)
	if got.ParentId != nasubAdminOpsDir || got.Sort != 2 || got.Paths != "/0/9547/9538" {
		t.Fatalf("menu 9538 parent/sort/paths = %d/%d/%q", got.ParentId, got.Sort, got.Paths)
	}
	if got.Path != "/nasub/channel-groups" || got.MenuName != "NaSubChannelGroups" ||
		got.Title != "渠道分组" || got.MenuType != "C" || got.Component != "/nasub/channel-groups/index" {
		t.Fatalf("menu 9538 semantics drifted: %+v", got)
	}

	// 按钮位 paths 重写（父仍是页面）。
	if got := menu(nasubChannelGroupsBtn); got.ParentId != nasubChannelGroupsMenu || got.Paths != "/0/9547/9538/9539" {
		t.Fatalf("button 9539 parent/paths = %d/%q", got.ParentId, got.Paths)
	}

	// 9547 组内次序：模型配置 1、渠道分组 2，其余顺延；未搬页面的 paths 不动。
	pages := map[int]struct {
		sort  int
		paths string
	}{
		9528: {1, "/0/9547/9528"}, 9501: {3, "/0/9547/9501"}, 9540: {4, "/0/9547/9540"},
		9536: {5, "/0/9547/9536"}, 9543: {6, "/0/9547/9543"}, 9531: {7, "/0/9547/9531"},
	}
	for id, want := range pages {
		got := menu(id)
		if got.ParentId != nasubAdminOpsDir || got.Sort != want.sort || got.Paths != want.paths {
			t.Fatalf("page %d parent/sort/paths = %d/%d/%q, want %d/%d/%q",
				id, got.ParentId, got.Sort, got.Paths, nasubAdminOpsDir, want.sort, want.paths)
		}
	}

	// 9545 余下页面原样。
	kept := map[int]struct {
		sort  int
		paths string
	}{
		9510: {1, "/0/9545/9510"}, 9534: {2, "/0/9545/9534"}, 9522: {4, "/0/9545/9522"},
	}
	for id, want := range kept {
		got := menu(id)
		if got.ParentId != nasubAdminChannelDir || got.Sort != want.sort || got.Paths != want.paths {
			t.Fatalf("page %d parent/sort/paths = %d/%d/%q, want %d/%d/%q",
				id, got.ParentId, got.Sort, got.Paths, nasubAdminChannelDir, want.sort, want.paths)
		}
	}

	// 目录授权：ops_min 补进 9547，9545 不回收；admin 原本就持 9547，不重复。
	for roleKey, dirs := range map[string][]int{
		"admin":         {nasubAdminChannelDir, nasubAdminOpsDir},
		"nasub_ops_min": {nasubAdminChannelDir, nasubAdminOpsDir},
	} {
		for _, dir := range dirs {
			var n int64
			if err := db.Raw("SELECT COUNT(*) FROM sys_role_menu rm JOIN sys_role r ON r.role_id = rm.role_id "+
				"WHERE r.role_key = ? AND rm.menu_id = ?", roleKey, dir).Scan(&n).Error; err != nil {
				t.Fatalf("read grant %s/%d: %v", roleKey, dir, err)
			}
			if n != 1 {
				t.Fatalf("role %s holds dir %d %d times, want 1", roleKey, dir, n)
			}
		}
	}
}

// 重放幂等：同一迁移跑两遍，行集不变（Updates 按键收敛、目录授权 NOT EXISTS）。
func TestChannelGroupsMenuMoveIsIdempotent(t *testing.T) {
	db := openChannelGroupsMenuMoveTables(t)
	seedChannelGroupsMenuMove(t, db)
	const version = "1807100000000"
	for _, run := range []string{"first", "replay"} {
		if run == "replay" {
			// 重放前抹掉版本记录（运行器本来也不会重复调用已应用的版本）。
			if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
				t.Fatalf("forget the first run: %v", err)
			}
		}
		if err := _1807100000000NasubChannelGroupsMenuMove(db, version); err != nil {
			t.Fatalf("%s run: %v", run, err)
		}
	}

	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM sys_role_menu WHERE menu_id = ?", nasubAdminOpsDir).Scan(&n).Error; err != nil {
		t.Fatalf("count ops-dir grants: %v", err)
	}
	// admin×1 + ops_min×1
	if n != 2 {
		t.Fatalf("ops-dir grants = %d, want 2", n)
	}
	var got adminmodels.SysMenu
	if err := db.Where("menu_id = ?", nasubChannelGroupsMenu).First(&got).Error; err != nil {
		t.Fatalf("read menu 9538: %v", err)
	}
	if got.ParentId != nasubAdminOpsDir || got.Sort != 2 || got.Paths != "/0/9547/9538" {
		t.Fatalf("menu 9538 parent/sort/paths = %d/%d/%q", got.ParentId, got.Sort, got.Paths)
	}
}
