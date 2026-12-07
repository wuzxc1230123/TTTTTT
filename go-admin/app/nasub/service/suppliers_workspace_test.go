package service

import (
	"context"
	"testing"

	adminmodels "go-admin/app/admin/models"
)

// 1807000000000 把工作台细化分组拆成三个顶层目录（渠道管理 9600、消费与
// 结算 9630、总览与账户 9631）后，MakeSupplier 的工作台边界不再是
// /0/9600 一个子树，而是三个根的并集——角色横跨三组必须照常设为供应商，
// 工作台之外的菜单（后台 9545 下的页面）必须照常拒绝。
func TestWorkspaceSubtreeSpansTheRegroupedRoots(t *testing.T) {
	db := familyDB(t)
	if err := db.AutoMigrate(&adminmodels.SysMenu{}); err != nil {
		t.Fatalf("migrate sys_menu: %v", err)
	}
	rows := []adminmodels.SysMenu{
		{MenuId: 9600, MenuName: "NaSubPortal", Title: "渠道管理", MenuType: "M", ParentId: 0, Paths: "/0/9600"},
		{MenuId: 9601, MenuName: "NaSubPortalChannels", Title: "我的渠道", MenuType: "C", ParentId: 9600, Paths: "/0/9600/9601"},
		{MenuId: 9630, MenuName: "NaSubPortalBillingDir", Title: "消费与结算", MenuType: "M", ParentId: 0, Paths: "/0/9630"},
		{MenuId: 9609, MenuName: "NaSubSettlementLogPortal", Title: "结账记录", MenuType: "C", ParentId: 9630, Paths: "/0/9630/9609"},
		{MenuId: 9631, MenuName: "NaSubPortalAccountDir", Title: "总览与账户", MenuType: "M", ParentId: 0, Paths: "/0/9631"},
		{MenuId: 9620, MenuName: "NaSubPortalSubs", Title: "子供应商管理", MenuType: "C", ParentId: 9631, Paths: "/0/9631/9620"},
		// 工作台之外：后台分组下的页面，怎么都不该进子树。
		{MenuId: 9545, MenuName: "NaSubAdminChannelDir", Title: "渠道管理", MenuType: "M", ParentId: 0, Paths: "/0/9545"},
		{MenuId: 9510, MenuName: "NaSubAdminChannels", Title: "渠道管理", MenuType: "C", ParentId: 9545, Paths: "/0/9545/9510"},
	}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatalf("seed menus: %v", err)
	}

	e := &Suppliers{}
	e.Orm = db
	tree, err := e.workspaceSubtree()
	if err != nil {
		t.Fatalf("workspaceSubtree: %v", err)
	}
	for _, id := range []int{9600, 9601, 9630, 9609, 9631, 9620} {
		if !tree[id] {
			t.Fatalf("workspace tree misses menu %d", id)
		}
	}
	for _, id := range []int{9545, 9510} {
		if tree[id] {
			t.Fatalf("workspace tree must not contain admin menu %d", id)
		}
	}

	// 缺任何一个根（库没跑到 1807000000000）都按未配置处理。
	// workspaceSubtree 走裸表查询，这里物理删行。
	if err := db.Exec("DELETE FROM sys_menu WHERE menu_id = ?", 9631).Error; err != nil {
		t.Fatalf("drop root 9631: %v", err)
	}
	if _, err := e.workspaceSubtree(); err != ErrWorkspaceTree {
		t.Fatalf("workspaceSubtree with a missing root = %v, want ErrWorkspaceTree", err)
	}
}

// 全链路：横跨三个工作台分组的角色照常设为供应商；角色里掺一个后台页面
// 就被拦下。
func TestMakeSupplierAcrossRegroupedRoots(t *testing.T) {
	db := familyDB(t)
	if err := db.AutoMigrate(&adminmodels.SysMenu{}); err != nil {
		t.Fatalf("migrate sys_menu: %v", err)
	}
	seedFamilyRole(t, db, "nasub_portal")
	rows := []adminmodels.SysMenu{
		{MenuId: 9600, MenuName: "NaSubPortal", Title: "渠道管理", MenuType: "M", ParentId: 0, Paths: "/0/9600"},
		{MenuId: 9601, MenuName: "NaSubPortalChannels", Title: "我的渠道", MenuType: "C", ParentId: 9600, Paths: "/0/9600/9601"},
		{MenuId: 9630, MenuName: "NaSubPortalBillingDir", Title: "消费与结算", MenuType: "M", ParentId: 0, Paths: "/0/9630"},
		{MenuId: 9609, MenuName: "NaSubSettlementLogPortal", Title: "结账记录", MenuType: "C", ParentId: 9630, Paths: "/0/9630/9609"},
		{MenuId: 9631, MenuName: "NaSubPortalAccountDir", Title: "总览与账户", MenuType: "M", ParentId: 0, Paths: "/0/9631"},
		{MenuId: 9620, MenuName: "NaSubPortalSubs", Title: "子供应商管理", MenuType: "C", ParentId: 9631, Paths: "/0/9631/9620"},
		{MenuId: 9545, MenuName: "NaSubAdminChannelDir", Title: "渠道管理", MenuType: "M", ParentId: 0, Paths: "/0/9545"},
		{MenuId: 9510, MenuName: "NaSubAdminChannels", Title: "渠道管理", MenuType: "C", ParentId: 9545, Paths: "/0/9545/9510"},
	}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatalf("seed menus: %v", err)
	}
	portalRole := roleIDOf(t, db, "nasub_portal")
	// 9600 已由 seedFamilyRole 授过，这里补另外两根与其页面。
	for _, menuID := range []int{9601, 9630, 9609, 9631, 9620} {
		if err := db.Exec("INSERT INTO sys_role_menu (role_id, menu_id) VALUES (?, ?)", portalRole, menuID).Error; err != nil {
			t.Fatalf("seed grant %d: %v", menuID, err)
		}
	}

	e := &Suppliers{}
	e.Orm = db
	ctx := context.Background()

	seedFamilyUser(t, db, 701, "cross", 1)
	if err := db.Exec("UPDATE sys_user SET role_id = ? WHERE user_id = 701", portalRole).Error; err != nil {
		t.Fatalf("wear portal role: %v", err)
	}
	if err := e.MakeSupplier(ctx, 701, 1, "admin"); err != nil {
		t.Fatalf("make supplier across the three roots: %v", err)
	}
	var n int64
	db.Raw("SELECT COUNT(*) FROM nasub_portal_profile WHERE user_id = 701").Scan(&n)
	if n != 1 {
		t.Fatalf("profile rows = %d, want 1", n)
	}

	// 掺进一个后台页面：拒绝，且不落档案。
	adminRole := adminmodels.SysRole{RoleName: "运营", RoleKey: "ops", DataScope: "5", Status: "2", RoleSort: 9}
	if err := db.Create(&adminRole).Error; err != nil {
		t.Fatalf("seed ops role: %v", err)
	}
	for _, menuID := range []int{9545, 9510} {
		if err := db.Exec("INSERT INTO sys_role_menu (role_id, menu_id) VALUES (?, ?)", adminRole.RoleId, menuID).Error; err != nil {
			t.Fatalf("seed ops grant %d: %v", menuID, err)
		}
	}
	seedFamilyUser(t, db, 702, "mixed", 1)
	if err := db.Exec("UPDATE sys_user SET role_id = ? WHERE user_id = 702", adminRole.RoleId).Error; err != nil {
		t.Fatalf("wear ops role: %v", err)
	}
	if err := e.MakeSupplier(ctx, 702, 1, "admin"); err == nil {
		t.Fatal("a role holding an admin page must be rejected")
	}
	var m int64
	db.Raw("SELECT COUNT(*) FROM nasub_portal_profile WHERE user_id = 702").Scan(&m)
	if m != 0 {
		t.Fatalf("rejected account got %d profile rows, want 0", m)
	}
}
