package version

import (
	"fmt"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	common "go-admin/common/models"
)

// 种子形状照抄存量库（1805900000000 之后的实况）：后台「供货管理」9500
// 平铺 13 页（含隐藏的渠道模板 9522），工作台「供应商工作台」9600 平铺 6 页；
// admin 经重同步固化持有全部后台 M/C，工作台三角色按 1800100000000、
// 1804100000000 的口径差异化持有（子供应商也有请求日志 9615）。
func seedMenuRegroup(t *testing.T, db *gorm.DB) {
	t.Helper()
	roles := []adminmodels.SysRole{
		{RoleName: "系统管理员", RoleKey: "admin", RoleSort: 1},
		{RoleName: "供应商", RoleKey: roleNasubPortal, RoleSort: 2},
		{RoleName: "总供应商", RoleKey: "nasub_portal_master", RoleSort: 3},
		{RoleName: "子供应商", RoleKey: roleNasubPortalSub, RoleSort: 4},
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
		// 后台目录与平铺页面
		{MenuId: nasubAdminDirId, MenuName: "NaSubAdmin", Title: "供货管理", Icon: "guide", Path: "/nasub", Paths: "/0/9500", MenuType: m, ParentId: 0, Component: "Layout", Sort: 111, Visible: "0", IsFrame: "1"},
		{MenuId: 9501, MenuName: "NaSubPools", Title: "站点管理", Path: "/nasub/pools", Paths: "/0/9500/9501", MenuType: c, ParentId: nasubAdminDirId, Component: "/nasub/pools/index", Sort: 1, Visible: "0", IsFrame: "1"},
		{MenuId: 9510, MenuName: "NaSubAdminChannels", Title: "渠道管理", Path: "/nasub/admin/channels", Paths: "/0/9500/9510", MenuType: c, ParentId: nasubAdminDirId, Component: "/nasub/admin/channels/index", Sort: 2, Visible: "0", IsFrame: "1"},
		{MenuId: 9516, MenuName: "NaSubUsers", Title: "供应商管理", Path: "/nasub/users", Paths: "/0/9500/9516", MenuType: c, ParentId: nasubAdminDirId, Component: "/nasub/users/index", Sort: 3, Visible: "0", IsFrame: "1"},
		{MenuId: 9520, MenuName: "NaSubSettlementLog", Title: "结账日志", Path: "/nasub/settlement-log", Paths: "/0/9500/9520", MenuType: c, ParentId: nasubAdminDirId, Component: "/nasub/settlement-log/index", Sort: 5, Visible: "0", IsFrame: "1"},
		{MenuId: 9522, MenuName: "NaSubTemplates", Title: "渠道模板", Path: "/nasub/templates", Paths: "/0/9500/9522", MenuType: c, ParentId: nasubAdminDirId, Component: "/nasub/templates/index", Sort: 3, Visible: "1", IsFrame: "1"},
		{MenuId: 9528, MenuName: "NaSubTypeModels", Title: "模型配置", Path: "/nasub/type-models", Paths: "/0/9500/9528", MenuType: c, ParentId: nasubAdminDirId, Component: "/nasub/type-models/index", Sort: 4, Visible: "0", IsFrame: "1"},
		{MenuId: 9531, MenuName: "NaSubAdminAuditLogs", Title: "操作日志", Path: "/nasub/admin/auditlogs", Paths: "/0/9500/9531", MenuType: c, ParentId: nasubAdminDirId, Component: "/nasub/admin/auditlogs/index", Sort: 8, Visible: "0", IsFrame: "1"},
		{MenuId: 9532, MenuName: "NaSubRateApplies", Title: "折扣审批", Path: "/nasub/admin/rate-applies", Paths: "/0/9500/9532", MenuType: c, ParentId: nasubAdminDirId, Component: "/nasub/admin/rate-applies/index", Sort: 4, Visible: "0", IsFrame: "1"},
		{MenuId: 9534, MenuName: "NaSubAdminUpload", Title: "上号", Path: "/nasub/admin/upload", Paths: "/0/9500/9534", MenuType: c, ParentId: nasubAdminDirId, Component: "/nasub/admin/upload/index", Sort: 7, Visible: "0", IsFrame: "1"},
		{MenuId: 9536, MenuName: "NaSubAdminLostChannels", Title: "失联渠道", Path: "/nasub/admin/lost-channels", Paths: "/0/9500/9536", MenuType: c, ParentId: nasubAdminDirId, Component: "/nasub/admin/lost-channels/index", Sort: 9, Visible: "0", IsFrame: "1"},
		{MenuId: 9538, MenuName: "NaSubChannelGroups", Title: "渠道分组", Path: "/nasub/type-rates", Paths: "/0/9500/9538", MenuType: c, ParentId: nasubAdminDirId, Component: "/nasub/channel-groups/index", Sort: 10, Visible: "0", IsFrame: "1"},
		{MenuId: 9540, MenuName: "NaSubAdminProxyPool", Title: "代理池", Path: "/nasub/admin/proxy-pool", Paths: "/0/9500/9540", MenuType: c, ParentId: nasubAdminDirId, Component: "/nasub/admin/proxy-pool/index", Sort: 10, Visible: "0", IsFrame: "1"},
		{MenuId: 9541, MenuName: "NaSubAdminRequestLogs", Title: "请求日志", Path: "/nasub/admin/request-logs", Paths: "/0/9500/9541", MenuType: c, ParentId: nasubAdminDirId, Component: "/nasub/admin/request-logs/index", Sort: 11, Visible: "0", IsFrame: "1"},
		{MenuId: 9543, MenuName: "NaSubAdminAnomalies", Title: "同步异常", Path: "/nasub/admin/anomalies", Paths: "/0/9500/9543", MenuType: c, ParentId: nasubAdminDirId, Component: "/nasub/admin/anomalies/index", Sort: 12, Visible: "0", IsFrame: "1"},
		// 工作台目录与平铺页面
		{MenuId: workspaceDir, MenuName: "NaSubPortal", Title: "供应商工作台", Icon: "shopping", Path: "/portal", Paths: "/0/9600", MenuType: m, ParentId: 0, Component: "Layout", Sort: 112, Visible: "0", IsFrame: "1"},
		{MenuId: 9601, MenuName: "NaSubPortalChannels", Title: "我的渠道", Path: "/portal/channels", Paths: "/0/9600/9601", MenuType: c, ParentId: workspaceDir, Component: "/nasub/portal/channels/index", Sort: 1, Visible: "0", IsFrame: "1"},
		{MenuId: 9609, MenuName: "NaSubSettlementLog", Title: "结账记录", Path: "/portal/settlement-log", Paths: "/0/9600/9609", MenuType: c, ParentId: workspaceDir, Component: "/nasub/settlement-log/index", Sort: 4, Visible: "0", IsFrame: "1"},
		{MenuId: 9610, MenuName: "NaSubPortalUpload", Title: "添加供货", Path: "/portal/upload", Paths: "/0/9600/9610", MenuType: c, ParentId: workspaceDir, Component: "/nasub/portal/upload/index", Sort: 0, Visible: "0", IsFrame: "1"},
		{MenuId: 9613, MenuName: "NaSubPortalRateApplies", Title: "折扣申请", Path: "/portal/rate-applies", Paths: "/0/9600/9613", MenuType: c, ParentId: workspaceDir, Component: "/nasub/portal/rate-applies/index", Sort: 5, Visible: "0", IsFrame: "1"},
		{MenuId: 9615, MenuName: "NaSubPortalRequestLogs", Title: "请求日志", Path: "/portal/request-logs", Paths: "/0/9600/9615", MenuType: c, ParentId: workspaceDir, Component: "/nasub/portal/request-logs/index", Sort: 8, Visible: "0", IsFrame: "1"},
		{MenuId: 9620, MenuName: "NaSubPortalSubs", Title: "子供应商管理", Path: "/portal/subs", Paths: "/0/9600/9620", MenuType: c, ParentId: workspaceDir, Component: "/nasub/portal/subs/index", Sort: 3, Visible: "0", IsFrame: "1"},
		// 按钮位（paths 嵌着旧目录段）
		{MenuId: 9502, MenuName: "NaSubPoolsAdd", Title: "新增", MenuType: f, ParentId: 9501, Permission: "nasub:pools:add", Paths: "/0/9500/9501/9502", Visible: "0", IsFrame: "1"},
		{MenuId: 9511, MenuName: "NaSubChannelsAdd", Title: "上号", MenuType: f, ParentId: 9510, Permission: "nasub:channels:add", Paths: "/0/9500/9510/9511", Visible: "0", IsFrame: "1"},
		{MenuId: 9517, MenuName: "NaSubUsersSupplier", Title: "设为/取消供应商", MenuType: f, ParentId: 9516, Permission: "nasub:users:supplier", Paths: "/0/9500/9516/9517", Visible: "0", IsFrame: "1"},
		{MenuId: 9523, MenuName: "NaSubTemplatesAdd", Title: "新增", MenuType: f, ParentId: 9522, Paths: "/0/9500/9522/9523", Visible: "0", IsFrame: "1"},
		{MenuId: 9529, MenuName: "NaSubTypeModelsEdit", Title: "保存", MenuType: f, ParentId: 9528, Permission: "nasub:type-models:edit", Paths: "/0/9500/9528/9529", Visible: "0", IsFrame: "1"},
		{MenuId: 9533, MenuName: "NaSubRateAppliesReview", Title: "通过/驳回", MenuType: f, ParentId: 9532, Permission: "nasub:rates:review", Paths: "/0/9500/9532/9533", Visible: "0", IsFrame: "1"},
		{MenuId: 9535, MenuName: "NaSubAdminUploadAdd", Title: "提交供货", MenuType: f, ParentId: 9534, Permission: "nasub:channels:add", Paths: "/0/9500/9534/9535", Visible: "0", IsFrame: "1"},
		{MenuId: 9539, MenuName: "NaSubChannelGroupsEdit", Title: "保存", MenuType: f, ParentId: 9538, Permission: "nasub:channel-groups:edit", Paths: "/0/9500/9538/9539", Visible: "0", IsFrame: "1"},
		{MenuId: 9542, MenuName: "NaSubUsersRates", Title: "折扣", MenuType: f, ParentId: 9516, Permission: "nasub:users:rates", Paths: "/0/9500/9516/9542", Visible: "0", IsFrame: "1"},
		{MenuId: 9608, MenuName: "NaSubPortalChannelsAdd", Title: "上号", MenuType: f, ParentId: 9601, Permission: "nasub:channels:add", Paths: "/0/9600/9601/9608", Visible: "0", IsFrame: "1"},
		{MenuId: 9611, MenuName: "NaSubPortalUploadAdd", Title: "提交供货", MenuType: f, ParentId: 9610, Permission: "nasub:channels:add", Paths: "/0/9600/9610/9611", Visible: "0", IsFrame: "1"},
		{MenuId: 9614, MenuName: "NaSubPortalRateApply", Title: "发起申请", MenuType: f, ParentId: 9613, Permission: "nasub:rates:apply", Paths: "/0/9600/9613/9614", Visible: "0", IsFrame: "1"},
		{MenuId: 9621, MenuName: "NaSubPortalSubsManage", Title: "创建子供应商", MenuType: f, ParentId: 9620, Paths: "/0/9600/9620/9621", Visible: "0", IsFrame: "1"},
	}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatalf("seed menus: %v", err)
	}

	// 授权：admin 持全部后台 M/C（重同步口径，不含按钮位，不含 9600 子树）；
	// 工作台三角色按真实链（E2E 全量迁移核对）各持页面+按钮位：子供应商管理
	// 9620/9621 只授了总代；子供应商少结账记录与折扣申请、多请求日志
	// （1804100000000）。
	grants := map[string][]int{
		"admin":               {nasubAdminDirId, 9501, 9510, 9516, 9520, 9522, 9528, 9531, 9532, 9534, 9536, 9538, 9540, 9541, 9543},
		roleNasubPortal:       {workspaceDir, 9601, 9608, 9609, 9610, 9611, 9613, 9614, 9615},
		"nasub_portal_master": {workspaceDir, 9601, 9608, 9609, 9610, 9611, 9613, 9614, 9615, 9620, 9621},
		roleNasubPortalSub:    {workspaceDir, 9601, 9608, 9610, 9611, 9615},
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

func openMenuRegroupTables(t *testing.T) *gorm.DB {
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

// 分组后：页面与按钮位只换目录与组内次序；新目录按子页面持有者补授权；
// 页面授权集合前后逐行一致。
func TestMenuRegroupMovesPagesWithoutTouchingGrants(t *testing.T) {
	db := openMenuRegroupTables(t)
	seedMenuRegroup(t, db)

	// 迁移前抓页面授权快照（menu_id -> 持有角色集合）；排除五个新目录 id，
	// 它们是本次刻意新增的授权，不属于「不动」的部分。
	var before []struct {
		MenuId  int
		RoleKey string
	}
	if err := db.Raw("SELECT rm.menu_id AS menu_id, r.role_key AS role_key FROM sys_role_menu rm "+
		"JOIN sys_role r ON r.role_id = rm.role_id "+
		"WHERE rm.menu_id NOT IN (?, ?, ?, ?, ?) ORDER BY rm.menu_id, r.role_key",
		nasubAdminChannelDir, nasubAdminBillingDir, nasubAdminOpsDir,
		nasubPortalBillingDir, nasubPortalAccountDir).Scan(&before).Error; err != nil {
		t.Fatalf("snapshot before: %v", err)
	}

	if err := _1807000000000NasubMenuRegroup(db, "1807000000000"); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	// 页面授权集合逐行一致——分组不改变任何角色对任何菜单的持有。
	var after []struct {
		MenuId  int
		RoleKey string
	}
	if err := db.Raw("SELECT rm.menu_id AS menu_id, r.role_key AS role_key FROM sys_role_menu rm "+
		"JOIN sys_role r ON r.role_id = rm.role_id "+
		"WHERE rm.menu_id NOT IN (?, ?, ?, ?, ?) ORDER BY rm.menu_id, r.role_key",
		nasubAdminChannelDir, nasubAdminBillingDir, nasubAdminOpsDir,
		nasubPortalBillingDir, nasubPortalAccountDir).Scan(&after).Error; err != nil {
		t.Fatalf("snapshot after: %v", err)
	}
	if fmt.Sprint(before) != fmt.Sprint(after) {
		t.Fatalf("page grants changed:\nbefore %v\nafter  %v", before, after)
	}

	menu := func(id int) adminmodels.SysMenu {
		t.Helper()
		var got adminmodels.SysMenu
		if err := db.Where("menu_id = ?", id).First(&got).Error; err != nil {
			t.Fatalf("read menu %d: %v", id, err)
		}
		return got
	}

	// 五个新目录：顶层 M、标题与排序就位。
	for _, want := range []struct {
		id    int
		title string
		sort  int
	}{
		{nasubAdminChannelDir, "渠道管理", 113},
		{nasubAdminBillingDir, "消费与结算", 114},
		{nasubAdminOpsDir, "配置与运维", 115},
		{nasubPortalBillingDir, "消费与结算", 116},
		{nasubPortalAccountDir, "总览与账户", 117},
	} {
		got := menu(want.id)
		if got.MenuType != "M" || got.ParentId != 0 || got.Title != want.title || got.Sort != want.sort {
			t.Fatalf("dir %d = %q type %s parent %d sort %d, want %q M/0/%d",
				want.id, got.Title, got.MenuType, got.ParentId, got.Sort, want.title, want.sort)
		}
	}

	// 两个老目录原地改名，menu_name 不动（keep-alive/路由名）。
	if got := menu(nasubAdminDirId); got.Title != "总览与账户" || got.MenuName != "NaSubAdmin" || got.Sort != 111 {
		t.Fatalf("dir 9500 = %q/%q sort %d", got.Title, got.MenuName, got.Sort)
	}
	if got := menu(workspaceDir); got.Title != "渠道管理" || got.MenuName != "NaSubPortal" || got.Sort != 112 {
		t.Fatalf("dir 9600 = %q/%q sort %d", got.Title, got.MenuName, got.Sort)
	}

	// 页面全部落位：parent / paths / sort。
	pages := map[int]struct {
		parent int
		sort   int
	}{
		9510: {nasubAdminChannelDir, 1}, 9534: {nasubAdminChannelDir, 2},
		9538: {nasubAdminChannelDir, 3}, 9522: {nasubAdminChannelDir, 4},
		9520: {nasubAdminBillingDir, 1}, 9532: {nasubAdminBillingDir, 2}, 9541: {nasubAdminBillingDir, 3},
		9528: {nasubAdminOpsDir, 1}, 9501: {nasubAdminOpsDir, 2}, 9540: {nasubAdminOpsDir, 3},
		9536: {nasubAdminOpsDir, 4}, 9543: {nasubAdminOpsDir, 5}, 9531: {nasubAdminOpsDir, 6},
		9609: {nasubPortalBillingDir, 1}, 9613: {nasubPortalBillingDir, 2}, 9615: {nasubPortalBillingDir, 3},
		9620: {nasubPortalAccountDir, 1},
		9601: {workspaceDir, 2}, 9610: {workspaceDir, 1}, 9516: {nasubAdminDirId, 1},
	}
	for id, want := range pages {
		got := menu(id)
		if got.ParentId != want.parent || got.Sort != want.sort {
			t.Fatalf("page %d parent/sort = %d/%d, want %d/%d", id, got.ParentId, got.Sort, want.parent, want.sort)
		}
		if wantPaths := fmt.Sprintf("/0/%d/%d", want.parent, id); got.Paths != wantPaths {
			t.Fatalf("page %d paths = %q, want %q", id, got.Paths, wantPaths)
		}
	}

	// 按钮位 paths 重写（父仍是页面）。
	buttons := []struct {
		id, page, parent int
	}{
		{9511, 9510, nasubAdminChannelDir}, {9535, 9534, nasubAdminChannelDir},
		{9539, 9538, nasubAdminChannelDir}, {9523, 9522, nasubAdminChannelDir},
		{9533, 9532, nasubAdminBillingDir}, {9529, 9528, nasubAdminOpsDir},
		{9502, 9501, nasubAdminOpsDir}, {9542, 9516, nasubAdminDirId},
		{9614, 9613, nasubPortalBillingDir}, {9621, 9620, nasubPortalAccountDir},
		{9608, 9601, workspaceDir}, {9611, 9610, workspaceDir},
	}
	for _, b := range buttons {
		got := menu(b.id)
		if got.ParentId != b.page {
			t.Fatalf("button %d parent = %d, want %d", b.id, got.ParentId, b.page)
		}
		if wantPaths := fmt.Sprintf("/0/%d/%d/%d", b.parent, b.page, b.id); got.Paths != wantPaths {
			t.Fatalf("button %d paths = %q, want %q", b.id, got.Paths, wantPaths)
		}
	}

	// 目录授权跟子页面走：谁持页面谁进组。子供应商管理只授了总代，所以
	// 9631 只有总代进；普通供应商与子供应商凭请求日志进 9630。
	for roleKey, dirs := range map[string][]int{
		"admin":               {nasubAdminChannelDir, nasubAdminBillingDir, nasubAdminOpsDir},
		roleNasubPortal:       {nasubPortalBillingDir},
		"nasub_portal_master": {nasubPortalBillingDir, nasubPortalAccountDir},
		roleNasubPortalSub:    {nasubPortalBillingDir},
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
	// admin 不进工作台（9600/9630/9631 都没有）；普通供应商与子供应商没有
	// 子供应商管理，进不了 9631（9600 本身是它们合法持有的目录）。
	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM sys_role_menu rm JOIN sys_role r ON r.role_id = rm.role_id "+
		"WHERE r.role_key = 'admin' AND rm.menu_id IN (?, ?, ?)",
		workspaceDir, nasubPortalBillingDir, nasubPortalAccountDir).Scan(&n).Error; err != nil {
		t.Fatalf("read admin workspace grants: %v", err)
	}
	if n != 0 {
		t.Fatalf("admin holds %d workspace dirs, want 0", n)
	}
	if err := db.Raw("SELECT COUNT(*) FROM sys_role_menu rm JOIN sys_role r ON r.role_id = rm.role_id "+
		"WHERE r.role_key IN (?, ?) AND rm.menu_id = ?",
		roleNasubPortal, roleNasubPortalSub, nasubPortalAccountDir).Scan(&n).Error; err != nil {
		t.Fatalf("read portal account-dir grants: %v", err)
	}
	if n != 0 {
		t.Fatalf("portal/sub hold %d account-dir grants, want 0", n)
	}
}

// 重放幂等：同一迁移跑两遍，行集不变（NOT EXISTS 与 upsert 都按键收敛）。
func TestMenuRegroupIsIdempotent(t *testing.T) {
	db := openMenuRegroupTables(t)
	seedMenuRegroup(t, db)
	const version = "1807000000000"
	for _, run := range []string{"first", "replay"} {
		if run == "replay" {
			// 重放前抹掉版本记录（运行器本来也不会重复调用已应用的版本）。
			if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
				t.Fatalf("forget the first run: %v", err)
			}
		}
		if err := _1807000000000NasubMenuRegroup(db, version); err != nil {
			t.Fatalf("%s run: %v", run, err)
		}
	}
	var menus, grants int64
	if err := db.Raw("SELECT COUNT(*) FROM sys_menu WHERE menu_id IN (?, ?, ?, ?, ?)",
		nasubAdminChannelDir, nasubAdminBillingDir, nasubAdminOpsDir,
		nasubPortalBillingDir, nasubPortalAccountDir).Scan(&menus).Error; err != nil {
		t.Fatalf("count dirs: %v", err)
	}
	if menus != 5 {
		t.Fatalf("dir rows = %d, want 5", menus)
	}
	if err := db.Raw("SELECT COUNT(*) FROM sys_role_menu WHERE menu_id IN (?, ?, ?, ?, ?)",
		nasubAdminChannelDir, nasubAdminBillingDir, nasubAdminOpsDir,
		nasubPortalBillingDir, nasubPortalAccountDir).Scan(&grants).Error; err != nil {
		t.Fatalf("count dir grants: %v", err)
	}
	// admin×3 + portal×1 + master×2 + sub×1 = 7
	if grants != 7 {
		t.Fatalf("dir grants = %d, want 7", grants)
	}
}
