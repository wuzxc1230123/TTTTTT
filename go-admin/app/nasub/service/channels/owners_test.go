package channels

import (
	"context"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
)

// OwnerIDsOf 是请求日志页「按人」筛选的解析，与供应商页的收窄同一口径：
// 总代读整个家族，其余按本人。
var ownersDBRun atomic.Int64

func TestOwnerIDsOf(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), ownersDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.PortalProfile{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Exec(`CREATE TABLE sys_user (user_id INTEGER PRIMARY KEY, create_by INTEGER)`).Error; err != nil {
		t.Fatalf("create sys_user: %v", err)
	}
	// 10 = 总代（子 11/12）；20 = 普通供应商；30 = 无档案（自上号的账号）。
	for _, u := range [][2]int64{{10, 0}, {11, 10}, {12, 10}, {20, 0}, {30, 0}} {
		if err := db.Exec(`INSERT INTO sys_user (user_id, create_by) VALUES (?, ?)`, u[0], u[1]).Error; err != nil {
			t.Fatalf("seed user %d: %v", u[0], err)
		}
	}
	for _, p := range [][2]int{{10, models.LevelMaster}, {11, models.LevelSub}, {12, models.LevelSub}, {20, models.LevelSupplier}} {
		if err := db.Exec(`INSERT INTO nasub_portal_profile (user_id, level) VALUES (?, ?)`, p[0], p[1]).Error; err != nil {
			t.Fatalf("seed profile %d: %v", p[0], err)
		}
	}
	ctx := context.Background()

	for _, tc := range []struct {
		user int64
		want []int64
	}{
		{10, []int64{10, 11, 12}}, // 总代：家族三人
		{11, []int64{11}},         // 子供应商：本人
		{20, []int64{20}},         // 普通供应商：本人
		{30, []int64{30}},         // 无档案：本人
	} {
		got := OwnerIDsOf(ctx, db, tc.user)
		slices.Sort(got)
		if !slices.Equal(got, tc.want) {
			t.Fatalf("user %d = %v, want %v", tc.user, got, tc.want)
		}
	}
}
