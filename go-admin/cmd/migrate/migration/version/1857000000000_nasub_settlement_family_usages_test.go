package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	common "go-admin/common/models"
)

// 账单用量下钻端点登记迁移：两行接口落位，重放无害（没有表结构变化）。
func TestNasubSettlementFamilyUsagesMigration(t *testing.T) {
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

	const version = "1857000000000"
	run := func(stage string) {
		t.Helper()
		if err := _1857000000000NasubSettlementFamilyUsages(db, version); err != nil {
			t.Fatalf("%s: migrate: %v", stage, err)
		}
	}
	run("first")

	for _, tc := range []struct {
		id   int
		path string
		call string
	}{
		{nasubBillUsagesApi, "/api/v1/nasub/settlements/:id/usages", "go-admin/app/nasub/apis.Settlements.BillUsages"},
		{nasubPortalBillUsagesApi, "/api/v1/nasub/portal/settlements/:id/usages", "go-admin/app/nasub/apis.Settlements.PortalBillUsages"},
	} {
		var api adminmodels.SysApi
		if err := db.Where("id = ?", tc.id).First(&api).Error; err != nil {
			t.Fatalf("api %d: %v", tc.id, err)
		}
		if api.Path != tc.path || api.Action != "GET" || api.Handle != tc.call {
			t.Fatalf("api %d = %+v, want %s GET %s", tc.id, api, tc.call, tc.path)
		}
	}

	// ---- 重放幂等：计数不涨 ----
	if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	run("replay")
	var n int64
	if err := db.Model(&adminmodels.SysApi{}).Where("id IN ?", []int{nasubBillUsagesApi, nasubPortalBillUsagesApi}).
		Count(&n).Error; err != nil || n != 2 {
		t.Fatalf("api rows after replay = %d (%v), want 2", n, err)
	}
}
