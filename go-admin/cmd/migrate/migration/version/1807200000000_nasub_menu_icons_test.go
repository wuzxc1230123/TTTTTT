package version

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	common "go-admin/common/models"
)

// 种子形状照抄存量库（1807100000000 之后的实况）：1807000000000 分组、
// 1807100000000 渠道分组搬组后的三段式后台侧栏与两段式工作台侧栏，图标
// 是 regroup 落下的实况——component/money/peoples/chart/upload/guide 各有
// 重复。另播框架菜单（db.sql 的 系统管理 一族，角色管理也是 peoples），
// 去重断言按「包括框架在内的全部 M/C」计。
func seedMenuIcons(t *testing.T, db *gorm.DB) {
	t.Helper()

	const (
		m = "M"
		c = "C"
	)
	rows := []adminmodels.SysMenu{
		// 框架菜单（config/db.sql，admin 全量固化后同样可见）
		{MenuId: 2, MenuName: "Admin", Title: "系统管理", Icon: "api-server", Path: "/admin", Paths: "/0/2", MenuType: m, ParentId: 0, Component: "Layout", Sort: 10, Visible: "0", IsFrame: "1"},
		{MenuId: 3, MenuName: "SysUserManage", Title: "用户管理", Icon: "user", Paths: "/0/2/3", MenuType: c, ParentId: 2, Component: "/admin/sys-user/index", Sort: 10, Visible: "0", IsFrame: "1"},
		{MenuId: 51, MenuName: "SysMenuManage", Title: "菜单管理", Icon: "tree-table", Paths: "/0/2/51", MenuType: c, ParentId: 2, Component: "/admin/sys-menu/index", Sort: 30, Visible: "0", IsFrame: "1"},
		{MenuId: 52, MenuName: "SysRoleManage", Title: "角色管理", Icon: "peoples", Paths: "/0/2/52", MenuType: c, ParentId: 2, Component: "/admin/sys-role/index", Sort: 20, Visible: "0", IsFrame: "1"},
		{MenuId: 528, MenuName: "SysApiManage", Title: "接口管理", Icon: "api-doc", Paths: "/0/2/528", MenuType: c, ParentId: 2, Component: "/admin/sys-api/index", Sort: 0, Visible: "0", IsFrame: "0"},
		{MenuId: 540, MenuName: "SysConfigSet", Title: "参数设置", Icon: "system-tools", MenuType: c, ParentId: 2, Component: "/admin/sys-config/set", Sort: 0, Visible: "0", IsFrame: "1"},
		// 后台目录
		{MenuId: nasubAdminDirId, MenuName: "NaSubAdmin", Title: "总览与账户", Icon: "guide", Path: "/nasub", Paths: "/0/9500", MenuType: m, ParentId: 0, Component: "Layout", Sort: 111, Visible: "0", IsFrame: "1"},
		{MenuId: nasubAdminChannelDir, MenuName: "NaSubAdminChannelDir", Title: "渠道管理", Icon: "component", Path: "/nasub-channels", Paths: "/0/9545", MenuType: m, ParentId: 0, Component: "Layout", Sort: 113, Visible: "0", IsFrame: "1"},
		{MenuId: nasubAdminBillingDir, MenuName: "NaSubAdminBillingDir", Title: "消费与结算", Icon: "money", Path: "/nasub-billing", Paths: "/0/9546", MenuType: m, ParentId: 0, Component: "Layout", Sort: 114, Visible: "0", IsFrame: "1"},
		{MenuId: nasubAdminOpsDir, MenuName: "NaSubAdminOpsDir", Title: "配置与运维", Icon: "tool", Path: "/nasub-ops", Paths: "/0/9547", MenuType: m, ParentId: 0, Component: "Layout", Sort: 115, Visible: "0", IsFrame: "1"},
		// 后台页面
		{MenuId: 9516, MenuName: "NaSubUsers", Title: "供应商管理", Icon: "peoples", Path: "/nasub/users", Paths: "/0/9500/9516", MenuType: c, ParentId: nasubAdminDirId, Component: "/nasub/users/index", Sort: 1, Visible: "0", IsFrame: "1"},
		{MenuId: 9510, MenuName: "NaSubAdminChannels", Title: "渠道管理", Icon: "component", Path: "/nasub/admin/channels", Paths: "/0/9545/9510", MenuType: c, ParentId: nasubAdminChannelDir, Component: "/nasub/admin/channels/index", Sort: 1, Visible: "0", IsFrame: "1"},
		{MenuId: 9534, MenuName: "NaSubAdminUpload", Title: "上号", Icon: "upload", Path: "/nasub/admin/upload", Paths: "/0/9545/9534", MenuType: c, ParentId: nasubAdminChannelDir, Component: "/nasub/admin/upload/index", Sort: 2, Visible: "0", IsFrame: "1"},
		{MenuId: 9522, MenuName: "NaSubTemplates", Title: "渠道模板", Icon: "list", Path: "/nasub/templates", Paths: "/0/9545/9522", MenuType: c, ParentId: nasubAdminChannelDir, Component: "/nasub/templates/index", Sort: 4, Visible: "1", IsFrame: "1"},
		{MenuId: 9520, MenuName: "NaSubSettlementLog", Title: "结账日志", Icon: "money", Path: "/nasub/settlement-log", Paths: "/0/9546/9520", MenuType: c, ParentId: nasubAdminBillingDir, Component: "/nasub/settlement-log/index", Sort: 1, Visible: "0", IsFrame: "1"},
		{MenuId: 9532, MenuName: "NaSubRateApplies", Title: "折扣审批", Icon: "money", Path: "/nasub/admin/rate-applies", Paths: "/0/9546/9532", MenuType: c, ParentId: nasubAdminBillingDir, Component: "/nasub/admin/rate-applies/index", Sort: 2, Visible: "0", IsFrame: "1"},
		{MenuId: 9541, MenuName: "NaSubAdminRequestLogs", Title: "请求日志", Icon: "chart", Path: "/nasub/admin/request-logs", Paths: "/0/9546/9541", MenuType: c, ParentId: nasubAdminBillingDir, Component: "/nasub/admin/request-logs/index", Sort: 3, Visible: "0", IsFrame: "1"},
		{MenuId: 9528, MenuName: "NaSubTypeModels", Title: "模型配置", Icon: "skill", Path: "/nasub/type-models", Paths: "/0/9547/9528", MenuType: c, ParentId: nasubAdminOpsDir, Component: "/nasub/type-models/index", Sort: 1, Visible: "0", IsFrame: "1"},
		{MenuId: 9538, MenuName: "NaSubChannelGroups", Title: "渠道分组", Icon: "money", Path: "/nasub/channel-groups", Paths: "/0/9547/9538", MenuType: c, ParentId: nasubAdminOpsDir, Component: "/nasub/channel-groups/index", Sort: 2, Visible: "0", IsFrame: "1"},
		{MenuId: 9501, MenuName: "NaSubPools", Title: "站点管理", Icon: "international", Path: "/nasub/pools", Paths: "/0/9547/9501", MenuType: c, ParentId: nasubAdminOpsDir, Component: "/nasub/pools/index", Sort: 3, Visible: "0", IsFrame: "1"},
		{MenuId: 9540, MenuName: "NaSubAdminProxyPool", Title: "代理池", Icon: "guide", Path: "/nasub/admin/proxy-pool", Paths: "/0/9547/9540", MenuType: c, ParentId: nasubAdminOpsDir, Component: "/nasub/admin/proxy-pool/index", Sort: 4, Visible: "0", IsFrame: "1"},
		{MenuId: 9536, MenuName: "NaSubAdminLostChannels", Title: "失联渠道", Icon: "link", Path: "/nasub/admin/lost-channels", Paths: "/0/9547/9536", MenuType: c, ParentId: nasubAdminOpsDir, Component: "/nasub/admin/lost-channels/index", Sort: 5, Visible: "0", IsFrame: "1"},
		{MenuId: 9543, MenuName: "NaSubAdminAnomalies", Title: "同步异常", Icon: "warning", Path: "/nasub/admin/anomalies", Paths: "/0/9547/9543", MenuType: c, ParentId: nasubAdminOpsDir, Component: "/nasub/admin/anomalies/index", Sort: 6, Visible: "0", IsFrame: "1"},
		{MenuId: 9531, MenuName: "NaSubAdminAuditLogs", Title: "操作日志", Icon: "clipboard", Path: "/nasub/admin/auditlogs", Paths: "/0/9547/9531", MenuType: c, ParentId: nasubAdminOpsDir, Component: "/nasub/admin/auditlogs/index", Sort: 7, Visible: "0", IsFrame: "1"},
		// 工作台目录与页面
		{MenuId: workspaceDir, MenuName: "NaSubPortal", Title: "渠道管理", Icon: "component", Path: "/portal", Paths: "/0/9600", MenuType: m, ParentId: 0, Component: "Layout", Sort: 112, Visible: "0", IsFrame: "1"},
		{MenuId: nasubPortalBillingDir, MenuName: "NaSubPortalBillingDir", Title: "消费与结算", Icon: "money", Path: "/portal-billing", Paths: "/0/9630", MenuType: m, ParentId: 0, Component: "Layout", Sort: 116, Visible: "0", IsFrame: "1"},
		{MenuId: nasubPortalAccountDir, MenuName: "NaSubPortalAccountDir", Title: "总览与账户", Icon: "peoples", Path: "/portal-account", Paths: "/0/9631", MenuType: m, ParentId: 0, Component: "Layout", Sort: 117, Visible: "0", IsFrame: "1"},
		{MenuId: 9610, MenuName: "NaSubPortalUpload", Title: "添加供货", Icon: "upload", Path: "/portal/upload", Paths: "/0/9600/9610", MenuType: c, ParentId: workspaceDir, Component: "/nasub/portal/upload/index", Sort: 1, Visible: "0", IsFrame: "1"},
		{MenuId: 9601, MenuName: "NaSubPortalChannels", Title: "我的渠道", Icon: "component", Path: "/portal/channels", Paths: "/0/9600/9601", MenuType: c, ParentId: workspaceDir, Component: "/nasub/portal/channels/index", Sort: 2, Visible: "0", IsFrame: "1"},
		{MenuId: 9609, MenuName: "NaSubSettlementLog", Title: "结账记录", Icon: "money", Path: "/portal/settlement-log", Paths: "/0/9630/9609", MenuType: c, ParentId: nasubPortalBillingDir, Component: "/nasub/settlement-log/index", Sort: 1, Visible: "0", IsFrame: "1"},
		{MenuId: 9613, MenuName: "NaSubPortalRateApplies", Title: "折扣申请", Icon: "money", Path: "/portal/rate-applies", Paths: "/0/9630/9613", MenuType: c, ParentId: nasubPortalBillingDir, Component: "/nasub/portal/rate-applies/index", Sort: 2, Visible: "0", IsFrame: "1"},
		{MenuId: 9615, MenuName: "NaSubPortalRequestLogs", Title: "请求日志", Icon: "chart", Path: "/portal/request-logs", Paths: "/0/9630/9615", MenuType: c, ParentId: nasubPortalBillingDir, Component: "/nasub/portal/request-logs/index", Sort: 3, Visible: "0", IsFrame: "1"},
		{MenuId: 9620, MenuName: "NaSubPortalSubs", Title: "子供应商管理", Icon: "peoples", Path: "/portal/subs", Paths: "/0/9631/9620", MenuType: c, ParentId: nasubPortalAccountDir, Component: "/nasub/portal/subs/index", Sort: 1, Visible: "0", IsFrame: "1"},
	}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatalf("seed menus: %v", err)
	}
}

func openMenuIconTables(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&adminmodels.SysMenu{}, &common.Migration{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

type menuShape struct {
	MenuId   int
	MenuName string
	Title    string
	Path     string
	Paths    string
	ParentId int
	Compo    string
	Sort     int
	Visible  string
}

func menuShapes(t *testing.T, db *gorm.DB) []menuShape {
	t.Helper()
	var rows []menuShape
	if err := db.Raw("SELECT menu_id, menu_name, title, path, paths, parent_id, component, sort, visible " +
		"FROM sys_menu ORDER BY menu_id").Scan(&rows).Error; err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	return rows
}

// iconDuplicates 返回迁移后仍被多个 M/C 菜单共用的图标（含框架菜单——
// admin 全量固化后它们同样挂在侧边栏上）。
func iconDuplicates(t *testing.T, db *gorm.DB) []string {
	t.Helper()
	var icons []string
	if err := db.Raw("SELECT icon FROM sys_menu WHERE menu_type IN ('M','C') " +
		"GROUP BY icon HAVING COUNT(*) > 1").Scan(&icons).Error; err != nil {
		t.Fatalf("count icon dupes: %v", err)
	}
	return icons
}

// 换完后：清单里的每个菜单拿到指定图标；包括框架菜单在内的全部 M/C
// 图标两两不同；除 icon 列外其余列逐行不变。
func TestMenuIconsDedupeKeepsEverythingElse(t *testing.T) {
	db := openMenuIconTables(t)
	seedMenuIcons(t, db)

	before := menuShapes(t, db)
	if err := _1807200000000NasubMenuIcons(db, "1807200000000"); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	// 逐条核对清单目标。
	for _, f := range menuIconFixes {
		var got adminmodels.SysMenu
		if err := db.Where("menu_id = ?", f.id).First(&got).Error; err != nil {
			t.Fatalf("read menu %d: %v", f.id, err)
		}
		if got.Icon != f.icon {
			t.Fatalf("menu %d icon = %q, want %q", f.id, got.Icon, f.icon)
		}
	}

	// 全表 M/C 去重：应有零重复。
	if dupes := iconDuplicates(t, db); len(dupes) != 0 {
		t.Fatalf("icon(s) still shared by multiple menus: %v", dupes)
	}

	// 除 icon 外其余列不变。
	after := menuShapes(t, db)
	if len(before) != len(after) {
		t.Fatalf("row count changed: %d -> %d", len(before), len(after))
	}
	for i := range after {
		if fmt.Sprint(before[i]) != fmt.Sprint(after[i]) {
			t.Fatalf("menu row changed beyond icon:\nbefore %+v\nafter  %+v", before[i], after[i])
		}
	}
}

// 重放幂等：同一迁移跑两遍，行集不变。
func TestMenuIconsAreIdempotent(t *testing.T) {
	db := openMenuIconTables(t)
	seedMenuIcons(t, db)
	const version = "1807200000000"
	for _, run := range []string{"first", "replay"} {
		if run == "replay" {
			if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
				t.Fatalf("forget the first run: %v", err)
			}
		}
		if err := _1807200000000NasubMenuIcons(db, version); err != nil {
			t.Fatalf("%s run: %v", run, err)
		}
	}
	if dupes := iconDuplicates(t, db); len(dupes) != 0 {
		t.Fatalf("icon(s) still shared by multiple menus: %v", dupes)
	}
}

// 路标必须真实存在：迁移后每个 M/C 菜单的图标（含框架与沿用的）都应是
// 前端 go-admin-ui/src/icons/svg 的一个文件——后端种子写一个前端没有的
// 名字，侧边栏只会静默空白。图标库不在本仓检出里时跳过。
func TestMenuIconsResolveInFrontendIconSet(t *testing.T) {
	dir := filepath.Join("..", "..", "..", "..", "..", "go-admin-ui", "src", "icons", "svg")
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		t.Skipf("frontend icon set not found at %s", dir)
	}
	db := openMenuIconTables(t)
	seedMenuIcons(t, db)
	if err := _1807200000000NasubMenuIcons(db, "1807200000000"); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	var icons []string
	if err := db.Raw("SELECT DISTINCT icon FROM sys_menu WHERE menu_type IN ('M','C')").Scan(&icons).Error; err != nil {
		t.Fatalf("read icons: %v", err)
	}
	for _, icon := range icons {
		if icon == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, icon+".svg")); err != nil {
			t.Fatalf("icon %q has no svg in go-admin-ui/src/icons/svg", icon)
		}
	}
}
