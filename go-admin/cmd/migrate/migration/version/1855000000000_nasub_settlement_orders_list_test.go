package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	common "go-admin/common/models"
)

// 结算单清单端点登记迁移：接口行落位，重放无害（没有表结构变化）。
func TestNasubSettlementOrdersListMigration(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(
		&adminmodels.SysApi{}, &adminmodels.SysMenu{}, &adminmodels.SysRole{},
		&common.Migration{},
	); err != nil {
		t.Fatalf("migrate base: %v", err)
	}

	const version = "1855000000000"
	run := func(stage string) {
		t.Helper()
		if err := _1855000000000NasubSettlementOrdersList(db, version); err != nil {
			t.Fatalf("%s: migrate: %v", stage, err)
		}
	}
	run("first")

	var api adminmodels.SysApi
	if err := db.Where("id = ?", nasubSettlementOrdersListApi).First(&api).Error; err != nil {
		t.Fatalf("orders list api: %v", err)
	}
	if api.Path != "/api/v1/nasub/settlements/orders" || api.Action != "GET" ||
		api.Handle != "go-admin/app/nasub/apis.Settlements.OrderList" {
		t.Fatalf("orders list api = %+v", api)
	}

	// ---- 重放幂等：计数不涨 ----
	if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	run("replay")
	var n int64
	if err := db.Model(&adminmodels.SysApi{}).Where("id = ?", nasubSettlementOrdersListApi).
		Count(&n).Error; err != nil || n != 1 {
		t.Fatalf("api rows after replay = %d (%v), want 1", n, err)
	}
}
