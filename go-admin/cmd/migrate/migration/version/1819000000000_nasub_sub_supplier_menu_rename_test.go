package version

import (
	"testing"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	common "go-admin/common/models"
)

// seedOldSubAccountFace 把 1817000000000+1818000000000 留下的旧「子账号」面
// 摆出来（改名迁移的输入态）：页面 9564（openSubSupplierEnv 已按 1817 的行
// 摆出，这里只把标题翻到旧 1818 改口径后的「子供应商管理」——改名迁移不看
// 标题，摆出来只为还原输入态）+ 三枚按钮位 + admin 授权。
func seedOldSubAccountFace(t *testing.T, db *gorm.DB) {
	t.Helper()
	var dir adminmodels.SysMenu
	if err := db.Where("menu_id = ?", nasubAdminOpsDir).First(&dir).Error; err != nil {
		t.Fatalf("ops dir: %v", err)
	}
	if err := db.Model(&adminmodels.SysMenu{}).Where("menu_id = ?", nasubSubMenu).
		Update("title", "子供应商管理").Error; err != nil {
		t.Fatalf("flip old page title: %v", err)
	}
	buttons := []adminmodels.SysMenu{
		{MenuId: 9565, MenuName: "NaSubSubAccountsAdd", Title: "添加", MenuType: "F", ParentId: nasubSubMenu, Permission: "nasub:subaccounts:add", Paths: dir.Paths + "/9564/9565", Sort: 1, Visible: "0", IsFrame: "1"},
		{MenuId: 9566, MenuName: "NaSubSubAccountsStatus", Title: "启停", MenuType: "F", ParentId: nasubSubMenu, Permission: "nasub:subaccounts:status", Paths: dir.Paths + "/9564/9566", Sort: 2, Visible: "0", IsFrame: "1"},
		{MenuId: nasubSubEditBtn, MenuName: "NaSubSubAccountsEdit", Title: "编辑", MenuType: "F", ParentId: nasubSubMenu, Permission: "nasub:subaccounts:edit", Paths: dir.Paths + "/9564/9567", Sort: 3, Visible: "0", IsFrame: "1"},
	}
	for i := range buttons {
		if err := db.Create(&buttons[i]).Error; err != nil {
			t.Fatalf("seed old button: %v", err)
		}
	}
	// 旧 sys_api：路径与 handle 都是 sub-accounts 口径
	apis := []adminmodels.SysApi{
		{Id: nasubSubApiBase, Handle: "go-admin/app/nasub/apis.SubAccounts.List", Title: "子供应商清单", Path: "/api/v1/nasub/sub-accounts", Type: "SYS", Action: "GET"},
		{Id: nasubSubApiBase + 1, Handle: "go-admin/app/nasub/apis.SubAccounts.Create", Title: "创建子供应商", Path: "/api/v1/nasub/sub-accounts", Type: "SYS", Action: "POST"},
		{Id: nasubSubApiBase + 2, Handle: "go-admin/app/nasub/apis.SubAccounts.Status", Title: "子供应商启停", Path: "/api/v1/nasub/sub-accounts/:id/status", Type: "SYS", Action: "POST"},
		{Id: nasubSubEditApi, Handle: "go-admin/app/nasub/apis.SubAccounts.Update", Title: "编辑子供应商", Path: "/api/v1/nasub/sub-accounts/:id", Type: "SYS", Action: "PUT"},
	}
	for i := range apis {
		if err := db.Create(&apis[i]).Error; err != nil {
			t.Fatalf("seed old api: %v", err)
		}
	}
	var admin adminmodels.SysRole
	if err := db.Where("role_key = ?", "admin").First(&admin).Error; err != nil {
		t.Fatalf("admin role: %v", err)
	}
	for _, id := range []int{nasubSubMenu, 9565, 9566, nasubSubEditBtn} {
		if err := db.Exec("INSERT INTO sys_role_menu (role_id, menu_id) VALUES (?, ?)", admin.RoleId, id).Error; err != nil {
			t.Fatalf("seed old grant: %v", err)
		}
	}
}

// 改名迁移：旧面四行整段退场（含授权），新面四行以新键控上位，sys_api 换
// handle 与路径——重放无害。
func TestNasubSubSupplierMenuRename(t *testing.T) {
	db := openSubSupplierEnv(t)
	seedOldSubAccountFace(t, db)
	const version = "1819000000000"
	run := func(stage string) {
		t.Helper()
		if err := _1819000000000NasubSubSupplierMenuRename(db, version); err != nil {
			t.Fatalf("%s: migrate: %v", stage, err)
		}
	}
	run("first")

	// ---- 旧面四行不再存在，授权一并清掉 ----
	var oldLeft int64
	if err := db.Model(&adminmodels.SysMenu{}).Where("menu_id IN ?", nasubSubAccountMenuIds).Count(&oldLeft).Error; err != nil || oldLeft != 0 {
		t.Fatalf("old menus left = %d (%v), want 0", oldLeft, err)
	}
	var admin adminmodels.SysRole
	if err := db.Where("role_key = ?", "admin").First(&admin).Error; err != nil {
		t.Fatalf("admin role: %v", err)
	}
	var oldGrants int64
	if err := db.Table("sys_role_menu").Where("role_id = ? AND menu_id IN ?", admin.RoleId, nasubSubAccountMenuIds).Count(&oldGrants).Error; err != nil || oldGrants != 0 {
		t.Fatalf("old grants left = %d (%v), want 0", oldGrants, err)
	}

	// ---- 新页面：新键控、新路径、新组件路径 ----
	var page adminmodels.SysMenu
	if err := db.Where("menu_id = ?", nasubSupplierMenu).First(&page).Error; err != nil {
		t.Fatalf("new page menu: %v", err)
	}
	if page.MenuName != "NaSubAdminSubSuppliers" || page.Title != "子供应商管理" ||
		page.Path != "/nasub/admin/sub-suppliers" || page.Component != "/nasub/admin/sub-suppliers/index" ||
		page.ParentId != nasubAdminOpsDir {
		t.Fatalf("new page = %+v", page)
	}

	// ---- 新按钮位：新权限键，挂在页面下 ----
	wantPerms := []string{"nasub:subsuppliers:add", "nasub:subsuppliers:status", "nasub:subsuppliers:edit"}
	var btnCount int64
	if err := db.Model(&adminmodels.SysMenu{}).
		Where("menu_id IN ? AND permission IN ?", []int{nasubSupplierBtnBase, nasubSupplierBtnBase + 1, nasubSupplierBtnBase + 2}, wantPerms).
		Count(&btnCount).Error; err != nil || btnCount != 3 {
		t.Fatalf("new buttons = %d (%v), want 3", btnCount, err)
	}

	// ---- sys_api：路径与 handle 都换到 sub-suppliers，id 不动 ----
	var apiCount int64
	if err := db.Model(&adminmodels.SysApi{}).Where("id IN ?", []int{9616, 9617, 9618, 9619}).Count(&apiCount).Error; err != nil || apiCount != 4 {
		t.Fatalf("sys_api rows = %d (%v), want 4", apiCount, err)
	}
	var oldPath int64
	if err := db.Model(&adminmodels.SysApi{}).Where("path LIKE ?", "%sub-accounts%").Count(&oldPath).Error; err != nil || oldPath != 0 {
		t.Fatalf("old api paths left = %d (%v), want 0", oldPath, err)
	}
	var editApi adminmodels.SysApi
	if err := db.Where("id = ?", nasubSubEditApi).First(&editApi).Error; err != nil {
		t.Fatalf("edit api: %v", err)
	}
	if editApi.Path != "/api/v1/nasub/sub-suppliers/:id" || editApi.Action != "PUT" ||
		editApi.Handle != "go-admin/app/nasub/apis.SubSuppliers.Update" {
		t.Fatalf("edit api = %+v", editApi)
	}

	// ---- 授权：admin 拿到新面四行 ----
	var grants int64
	if err := db.Table("sys_role_menu").
		Where("role_id = ? AND menu_id IN ?", admin.RoleId, []int{nasubSupplierMenu, nasubSupplierBtnBase, nasubSupplierBtnBase + 1, nasubSupplierBtnBase + 2}).
		Count(&grants).Error; err != nil || grants != 4 {
		t.Fatalf("grants = %d (%v), want 4", grants, err)
	}

	// ---- 重放：记录被拿走后再跑一遍，结果不变 ----
	if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	run("replay")
	var replayPage int64
	if err := db.Model(&adminmodels.SysMenu{}).Where("menu_id = ?", nasubSupplierMenu).Count(&replayPage).Error; err != nil || replayPage != 1 {
		t.Fatalf("replay page = %d (%v), want 1", replayPage, err)
	}
	var replayGrants int64
	if err := db.Table("sys_role_menu").
		Where("role_id = ? AND menu_id IN ?", admin.RoleId, []int{nasubSupplierMenu, nasubSupplierBtnBase, nasubSupplierBtnBase + 1, nasubSupplierBtnBase + 2}).
		Count(&replayGrants).Error; err != nil || replayGrants != 4 {
		t.Fatalf("replay grants = %d (%v), want 4", replayGrants, err)
	}
}
