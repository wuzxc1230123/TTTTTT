package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	common "go-admin/common/models"
)

func openSettlementsEnv(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(
		&adminmodels.SysApi{}, &adminmodels.SysMenu{}, &adminmodels.SysRole{},
		&common.Migration{},
		&models.SettlementBill{}, &models.SettlementBillItem{},
	); err != nil {
		t.Fatalf("migrate base: %v", err)
	}
	if err := db.Create(&adminmodels.SysRole{RoleKey: "admin", RoleName: "管理员"}).Error; err != nil {
		t.Fatalf("seed admin role: %v", err)
	}
	// 目录 9547 由 1809000000000 播种；这里直接补上，页面菜单才挂得上去
	dir := adminmodels.SysMenu{MenuId: nasubAdminOpsDir, MenuName: "NaSubAdminOpsDir",
		Title: "配置与运维", Path: "/nasub-ops", Paths: "/0/9547",
		MenuType: "M", ParentId: 0, Component: "Layout", Sort: 115, Visible: "0", IsFrame: "1"}
	if err := db.Create(&dir).Error; err != nil {
		t.Fatalf("seed ops dir: %v", err)
	}
	return db
}

// 结算记录迁移：两张表、三个读端点、页面菜单与授权一次落齐，重放无害。
func TestNasubSettlementsMigration(t *testing.T) {
	db := openSettlementsEnv(t)
	const version = "1847000000000"
	run := func(stage string) {
		t.Helper()
		if err := _1847000000000NasubSettlements(db, version); err != nil {
			t.Fatalf("%s: migrate: %v", stage, err)
		}
	}
	run("first")

	// ---- sys_api：三端点登记在修复后的终态号位，路径 / handle / 动作各就各位 ----
	var apiCount int64
	if err := db.Model(&adminmodels.SysApi{}).Where("id IN ?",
		[]int{nasubSettlementsItemsApi, nasubSettlementsSupplierApi, nasubSettlementsListApi}).
		Count(&apiCount).Error; err != nil || apiCount != 3 {
		t.Fatalf("sys_api rows = %d (%v), want 3", apiCount, err)
	}
	var supplierApi adminmodels.SysApi
	if err := db.Where("id = ?", nasubSettlementsSupplierApi).First(&supplierApi).Error; err != nil {
		t.Fatalf("supplier settlements api: %v", err)
	}
	if supplierApi.Path != "/api/v1/nasub/suppliers/:id/settlements" || supplierApi.Action != "GET" ||
		supplierApi.Handle != "go-admin/app/nasub/apis.Settlements.SupplierSettlements" {
		t.Fatalf("supplier settlements api = %+v", supplierApi)
	}
	var listApi adminmodels.SysApi
	if err := db.Where("id = ?", nasubSettlementsListApi).First(&listApi).Error; err != nil {
		t.Fatalf("list api: %v", err)
	}
	if listApi.Path != "/api/v1/nasub/settlements" || listApi.Handle != "go-admin/app/nasub/apis.Settlements.List" {
		t.Fatalf("list api = %+v", listApi)
	}

	// ---- 菜单：页面挂配置与运维，键控与路径正确 ----
	var page adminmodels.SysMenu
	if err := db.Where("menu_id = ?", nasubSettlementsMenu).First(&page).Error; err != nil {
		t.Fatalf("page menu: %v", err)
	}
	if page.MenuName != "NaSubAdminSettlements" || page.Title != "结算记录" ||
		page.Path != "/nasub/admin/settlements" || page.Component != "/nasub/admin/settlements/index" ||
		page.ParentId != nasubAdminOpsDir {
		t.Fatalf("page = %+v", page)
	}

	// ---- 授权：admin 拿到页面 ----
	var admin adminmodels.SysRole
	if err := db.Where("role_key = ?", "admin").First(&admin).Error; err != nil {
		t.Fatalf("admin role: %v", err)
	}
	var grants int64
	if err := db.Table("sys_role_menu").
		Where("role_id = ? AND menu_id = ?", admin.RoleId, nasubSettlementsMenu).
		Count(&grants).Error; err != nil || grants != 1 {
		t.Fatalf("grants = %d (%v), want 1", grants, err)
	}

	// ---- 重放幂等：计数不涨 ----
	if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	run("replay")
	if err := db.Model(&adminmodels.SysMenu{}).Where("menu_id = ?", nasubSettlementsMenu).
		Count(&grants).Error; err != nil || grants != 1 {
		t.Fatalf("menu rows after replay = %d (%v), want 1", grants, err)
	}
}

// 子供应商创建下线迁移：sys_api 9617 与「添加」按钮位 9569 退场，重放无害。
func TestNasubSubSupplierCreateRetiredMigration(t *testing.T) {
	db := openSettlementsEnv(t)
	// 退场对象先行播种（模拟 1817000000000/1819000000000 落过的库）
	db.Create(&adminmodels.SysApi{Id: nasubSubSupplierCreateApi, Handle: "go-admin/app/nasub/apis.SubSuppliers.Create",
		Title: "创建子供应商", Path: "/api/v1/nasub/sub-suppliers", Type: "SYS", Action: "POST"})
	addBtn := adminmodels.SysMenu{MenuId: nasubSubSupplierAddBtn, MenuName: "NaSubSubSuppliersAdd",
		Title: "添加", MenuType: "F", ParentId: 9568, Permission: "nasub:subsuppliers:add",
		Sort: 1, Visible: "0", IsFrame: "1"}
	db.Create(&addBtn)
	var admin adminmodels.SysRole
	db.Where("role_key = ?", "admin").First(&admin)
	db.Exec("INSERT INTO sys_role_menu (role_id, menu_id) VALUES (?, ?)", admin.RoleId, nasubSubSupplierAddBtn)

	const version = "1847100000000"
	run := func(stage string) {
		t.Helper()
		if err := _1847100000000NasubSubSupplierCreateRetired(db, version); err != nil {
			t.Fatalf("%s: migrate: %v", stage, err)
		}
	}
	run("first")

	var apiRows, btnRows, grantRows int64
	db.Model(&adminmodels.SysApi{}).Where("id = ?", nasubSubSupplierCreateApi).Count(&apiRows)
	db.Model(&adminmodels.SysMenu{}).Where("menu_id = ?", nasubSubSupplierAddBtn).Count(&btnRows)
	db.Table("sys_role_menu").Where("menu_id = ?", nasubSubSupplierAddBtn).Count(&grantRows)
	if apiRows != 0 || btnRows != 0 || grantRows != 0 {
		t.Fatalf("retired rows = api %d, btn %d, grant %d, want all 0", apiRows, btnRows, grantRows)
	}

	// 重放无害：空库上再跑一遍不报错
	if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	run("replay")
}

// 号位修复迁移：把被误占的 9657 还给家族成员端点、结算全库清单落 9660；
// 「按旧内容跑过的库」与「新库」两条路都收敛到同一终态。
func TestNasubSettlementApiRepairMigration(t *testing.T) {
	db := openSettlementsEnv(t)
	// 老库形态：9657 被 1847000000000 旧内容写成结算清单（覆盖了家族登记）
	db.Create(&adminmodels.SysApi{Id: 9657, Handle: "go-admin/app/nasub/apis.Settlements.List",
		Title: "结算账单清单", Path: "/api/v1/nasub/settlements", Type: "SYS", Action: "GET"})

	const version = "1847200000000"
	if err := _1847200000000NasubSettlementApiRepair(db, version); err != nil {
		t.Fatalf("repair: %v", err)
	}

	var family, list adminmodels.SysApi
	if err := db.Where("id = ?", 9657).First(&family).Error; err != nil {
		t.Fatalf("family api: %v", err)
	}
	if family.Handle != "go-admin/app/nasub/apis.SupplyKeys.Family" ||
		family.Path != "/api/v1/nasub/portal/family" {
		t.Fatalf("family api = %+v, want the 1845000000000 registration back", family)
	}
	if err := db.Where("id = ?", 9660).First(&list).Error; err != nil {
		t.Fatalf("list api: %v", err)
	}
	if list.Handle != "go-admin/app/nasub/apis.Settlements.List" || list.Path != "/api/v1/nasub/settlements" {
		t.Fatalf("list api = %+v", list)
	}

	// 重放幂等
	if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	if err := _1847200000000NasubSettlementApiRepair(db, version); err != nil {
		t.Fatalf("repair replay: %v", err)
	}
}

// 工作台「结算记录」迁移：两个端点、casbin 双角色策略、渠道目录下的页面
// 与双角色授权一次落齐，重放无害。
func TestNasubPortalSettlementsMigration(t *testing.T) {
	db := openSettlementsEnv(t)
	// casbin_rule 表由 AutoMigrate(CasbinRule) 建——经 gorm 建表
	if err := db.Exec(`CREATE TABLE IF NOT EXISTS casbin_rule (
		id INTEGER PRIMARY KEY AUTOINCREMENT, ptype TEXT, v0 TEXT, v1 TEXT, v2 TEXT, v3 TEXT, v4 TEXT, v5 TEXT)`).Error; err != nil {
		t.Fatalf("casbin table: %v", err)
	}
	// 播两个工作台角色 + 渠道目录（1831000000000 播种）
	db.Create(&adminmodels.SysRole{RoleId: 7, RoleName: "供应商", RoleKey: models.RoleKeyPortal})
	db.Create(&adminmodels.SysRole{RoleId: 8, RoleName: "子供应商", RoleKey: models.RoleKeyPortalSub})
	dir := adminmodels.SysMenu{MenuId: nasubChannelDir, MenuName: "NaSubChannelDir",
		Title: "渠道", Path: "/nasub-portal", Paths: "/0/9584",
		MenuType: "M", ParentId: 0, Component: "Layout", Sort: 120, Visible: "0", IsFrame: "1"}
	db.Create(&dir)

	const version = "1848000000000"
	run := func(stage string) {
		t.Helper()
		if err := _1848000000000NasubPortalSettlements(db, version); err != nil {
			t.Fatalf("%s: migrate: %v", stage, err)
		}
	}
	run("first")

	// ---- sys_api：两端点 ----
	var apiRows int64
	db.Model(&adminmodels.SysApi{}).Where("id IN ?", []int{9661, 9662}).Count(&apiRows)
	if apiRows != 2 {
		t.Fatalf("sys_api rows = %d, want 2", apiRows)
	}

	// ---- casbin：两角色 × 两路径 ----
	var policies int64
	db.Table("casbin_rule").Where("ptype = 'p' AND v0 IN ? AND v1 IN ?",
		[]string{models.RoleKeyPortal, models.RoleKeyPortalSub}, nasubPortalSettlementsPaths).Count(&policies)
	if policies != 4 {
		t.Fatalf("casbin policies = %d, want 4", policies)
	}

	// ---- 菜单：页面挂渠道目录 ----
	var page adminmodels.SysMenu
	if err := db.Where("menu_id = ?", nasubPortalSettlementsMenu).First(&page).Error; err != nil {
		t.Fatalf("page menu: %v", err)
	}
	if page.MenuName != "NaSubPortalSettlements" || page.Title != "结算记录" ||
		page.Path != "/nasub/portal/settlements" || page.Component != "/nasub/portal/settlements/index" ||
		page.ParentId != nasubChannelDir {
		t.Fatalf("page = %+v", page)
	}

	// ---- 授权：两个工作台角色都拿到页面 ----
	var grants int64
	db.Table("sys_role_menu").Where("menu_id = ?", nasubPortalSettlementsMenu).Count(&grants)
	if grants != 2 {
		t.Fatalf("grants = %d, want 2", grants)
	}

	// ---- 重放幂等：计数不涨 ----
	if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	run("replay")
	db.Table("casbin_rule").Where("ptype = 'p' AND v0 IN ? AND v1 IN ?",
		[]string{models.RoleKeyPortal, models.RoleKeyPortalSub}, nasubPortalSettlementsPaths).Count(&policies)
	db.Table("sys_role_menu").Where("menu_id = ?", nasubPortalSettlementsMenu).Count(&grants)
	if policies != 4 || grants != 2 {
		t.Fatalf("replay: policies = %d grants = %d, want 4 / 2", policies, grants)
	}
}
