package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	common "go-admin/common/models"
)

// 结算单迁移：母表/子表/账单关联列一次落齐，旧锚点（表 + 端点 + 按钮 +
// 授权）一并退场，重放无害。
func TestNasubSettlementOrderMigration(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(
		&adminmodels.SysApi{}, &adminmodels.SysMenu{}, &adminmodels.SysRole{},
		&common.Migration{},
		&models.SettlementBill{}, &legacySettlementMark{},
	); err != nil {
		t.Fatalf("migrate base: %v", err)
	}
	if err := db.Create(&adminmodels.SysRole{RoleKey: "admin", RoleName: "管理员"}).Error; err != nil {
		t.Fatalf("seed admin role: %v", err)
	}
	// 页面 9580 / 9651 与目录 9547 由 1827000000000 / 1847000000000 /
	// 1809000000000 播种；这里直接补上，按钮才挂得上去
	dir := adminmodels.SysMenu{MenuId: nasubAdminOpsDir, MenuName: "NaSubAdminOpsDir",
		Title: "配置与运维", Path: "/nasub-ops", Paths: "/0/9547",
		MenuType: "M", ParentId: 0, Component: "Layout", Sort: 115, Visible: "0", IsFrame: "1"}
	if err := db.Create(&dir).Error; err != nil {
		t.Fatalf("seed ops dir: %v", err)
	}
	suppliersPage := adminmodels.SysMenu{MenuId: nasubSuppliersMenu, MenuName: "NaSubAdminSuppliers",
		Title: "供应商管理", Path: "/nasub/admin/suppliers", Paths: "/0/9547/9580",
		MenuType: "C", ParentId: nasubAdminOpsDir, Component: "/nasub/admin/suppliers/index",
		Sort: 14, Visible: "0", IsFrame: "1"}
	if err := db.Create(&suppliersPage).Error; err != nil {
		t.Fatalf("seed suppliers page: %v", err)
	}
	settlementsPage := adminmodels.SysMenu{MenuId: nasubSettlementsMenu, MenuName: "NaSubAdminSettlements",
		Title: "结算记录", Path: "/nasub/admin/settlements", Paths: "/0/9547/9651",
		MenuType: "C", ParentId: nasubAdminOpsDir, Component: "/nasub/admin/settlements/index",
		Sort: 15, Visible: "0", IsFrame: "1"}
	if err := db.Create(&settlementsPage).Error; err != nil {
		t.Fatalf("seed settlements page: %v", err)
	}
	// 旧登记在位（1851000000000 的产物），迁移要能退干净
	oldApi := adminmodels.SysApi{Id: nasubSettlementMarkApiRetired,
		Handle: "go-admin/app/nasub/apis.Settlements.MarkSettled", Title: "标记结算",
		Path: "/api/v1/nasub/settlements/mark", Type: "SYS", Action: "POST"}
	if err := db.Create(&oldApi).Error; err != nil {
		t.Fatalf("seed old mark api: %v", err)
	}
	oldBtn := adminmodels.SysMenu{MenuId: nasubSettlementMarkMenuRetired, MenuName: "NaSubSettlementsMark",
		Title: "标记结算", MenuType: "F", ParentId: nasubSettlementsMenu,
		Permission: "nasub:settlements:mark", Sort: 1, Visible: "0", IsFrame: "1"}
	if err := db.Create(&oldBtn).Error; err != nil {
		t.Fatalf("seed old mark button: %v", err)
	}

	const version = "1854000000000"
	run := func(stage string) {
		t.Helper()
		if err := _1854000000000NasubSettlementOrder(db, version); err != nil {
			t.Fatalf("%s: migrate: %v", stage, err)
		}
	}
	run("first")

	// ---- 结算单两表在位 + 账单挂上结算单列 ----
	if !db.Migrator().HasTable("nasub_settlement_order") {
		t.Fatalf("nasub_settlement_order missing after migrate")
	}
	if !db.Migrator().HasTable("nasub_settlement_order_item") {
		t.Fatalf("nasub_settlement_order_item missing after migrate")
	}
	if !db.Migrator().HasColumn(&models.SettlementBill{}, "settlement_id") {
		t.Fatalf("nasub_settlement_bill.settlement_id missing after migrate")
	}
	// 旧锚点表退场
	if db.Migrator().HasTable("nasub_settlement_mark") {
		t.Fatalf("nasub_settlement_mark still alive, want dropped")
	}

	// ---- sys_api：旧 mark 退场，三个新端点登记 ----
	var n int64
	if err := db.Model(&adminmodels.SysApi{}).Where("id = ?", nasubSettlementMarkApiRetired).
		Count(&n).Error; err != nil || n != 0 {
		t.Fatalf("old mark api rows = %d (%v), want 0", n, err)
	}
	apis := []struct {
		id     int
		path   string
		action string
	}{
		{nasubSettleApi, "/api/v1/nasub/settlements/settle", "POST"},
		{nasubOrderViewApi, "/api/v1/nasub/settlements/orders/:id", "GET"},
		{nasubOrderEditApi, "/api/v1/nasub/settlements/orders/:id", "PUT"},
	}
	for _, a := range apis {
		var row adminmodels.SysApi
		if err := db.Where("id = ?", a.id).First(&row).Error; err != nil {
			t.Fatalf("api %d: %v", a.id, err)
		}
		if row.Path != a.path || row.Action != a.action {
			t.Fatalf("api %d = %+v, want %s %s", a.id, row, a.action, a.path)
		}
	}

	// ---- 按钮：旧 9654 退场；结算 9656 挂供应商管理、修改结算 9657 挂结
	//      算记录，键控正确 ----
	if err := db.Model(&adminmodels.SysMenu{}).Where("menu_id = ?", nasubSettlementMarkMenuRetired).
		Count(&n).Error; err != nil || n != 0 {
		t.Fatalf("old mark button rows = %d (%v), want 0", n, err)
	}
	buttons := []struct {
		id     int
		parent int
		perm   string
	}{
		{nasubSuppliersSettleMenu, nasubSuppliersMenu, "nasub:suppliers:settle"},
		{nasubSettlementsEditMenu, nasubSettlementsMenu, "nasub:settlements:edit"},
	}
	for _, b := range buttons {
		var row adminmodels.SysMenu
		if err := db.Where("menu_id = ?", b.id).First(&row).Error; err != nil {
			t.Fatalf("button %d: %v", b.id, err)
		}
		if row.MenuType != "F" || row.ParentId != b.parent || row.Permission != b.perm {
			t.Fatalf("button %d = %+v", b.id, row)
		}
	}

	// ---- 授权：admin 拿到两个新按钮 ----
	var admin adminmodels.SysRole
	if err := db.Where("role_key = ?", "admin").First(&admin).Error; err != nil {
		t.Fatalf("admin role: %v", err)
	}
	for _, b := range buttons {
		var grants int64
		if err := db.Table("sys_role_menu").
			Where("role_id = ? AND menu_id = ?", admin.RoleId, b.id).
			Count(&grants).Error; err != nil || grants != 1 {
			t.Fatalf("grants for %d = %d (%v), want 1", b.id, grants, err)
		}
	}

	// ---- 重放幂等：计数不涨 ----
	if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	run("replay")
	if err := db.Model(&adminmodels.SysMenu{}).Where("menu_id = ?", nasubSuppliersSettleMenu).
		Count(&n).Error; err != nil || n != 1 {
		t.Fatalf("settle button rows after replay = %d (%v), want 1", n, err)
	}
	if err := db.Model(&adminmodels.SysMenu{}).Where("menu_id = ?", nasubSettlementsEditMenu).
		Count(&n).Error; err != nil || n != 1 {
		t.Fatalf("edit button rows after replay = %d (%v), want 1", n, err)
	}
}
