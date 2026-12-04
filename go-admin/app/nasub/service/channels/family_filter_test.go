package channels

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
)

// 管理员按 user_id 收窄的归属解析（供应商页「渠道管理」弹窗）：总代展开为
// 家族 owner 集（自己+名下子供应商），其余按本人——供应商页的行合计与结账
// 弹窗都是家族口径，渠道列表只列自有会与行上的数字自相矛盾。测试直接打解
// 析函数与 scope SQL（sqlite 内存库）。
var familyDBRun atomic.Int64

func TestAdminOwnerSetFamily(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), familyDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Channel{}, &models.PortalProfile{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// 家族 SQL 只用到 sys_user 的 user_id 与 create_by 两列，建最小表即可
	if err := db.Exec(`CREATE TABLE sys_user (user_id INTEGER PRIMARY KEY, create_by INTEGER)`).Error; err != nil {
		t.Fatalf("create sys_user: %v", err)
	}
	// 10 = 总代（子 11/12）；20 = 普通供应商；30 = 无档案（自上号的账号）
	user := func(id, by int64) {
		t.Helper()
		if err := db.Exec(`INSERT INTO sys_user (user_id, create_by) VALUES (?, ?)`, id, by).Error; err != nil {
			t.Fatalf("seed user %d: %v", id, err)
		}
	}
	user(10, 0)
	user(11, 10)
	user(12, 10)
	user(20, 0)
	user(30, 0)
	profile := func(id int64, level int) {
		t.Helper()
		if err := db.Exec(`INSERT INTO nasub_portal_profile (user_id, level) VALUES (?, ?)`, id, level).Error; err != nil {
			t.Fatalf("seed profile %d: %v", id, err)
		}
	}
	profile(10, models.LevelMaster)
	profile(11, models.LevelSub)
	profile(12, models.LevelSub)
	profile(20, models.LevelSupplier)
	ctx := context.Background()

	// 总代：家族三人（自己+两名子供应商），single 留空（Filter 两形只设其一）
	userIDs, single := adminOwnerSet(ctx, db, 10)
	if single != 0 || len(userIDs) != 3 {
		t.Fatalf("总代应解析为家族 3 人, 得 userIDs=%v single=%d", userIDs, single)
	}
	// 子供应商 / 普通供应商 / 无档案账号：都按本人一条
	for _, uid := range []int64{11, 12, 20, 30} {
		userIDs, single = adminOwnerSet(ctx, db, uid)
		if len(userIDs) != 0 || single != uid {
			t.Fatalf("user %d 应按本人收窄, 得 userIDs=%v single=%d", uid, userIDs, single)
		}
	}

	// 解析结果经 Filter.scope 真的只命中该家的渠道
	chanOwner := func(id int, owner int) {
		t.Helper()
		if err := db.Create(&models.Channel{Id: id, OwnerUserId: owner}).Error; err != nil {
			t.Fatalf("seed channel %d: %v", id, err)
		}
	}
	chanOwner(1, 10) // 总代自有
	chanOwner(2, 11) // 子供应商
	chanOwner(3, 12) // 子供应商
	chanOwner(4, 20)
	chanOwner(5, 20)
	chanOwner(6, 30)
	count := func(f Filter) int64 {
		t.Helper()
		var n int64
		if err := f.scope(db.Model(&models.Channel{})).Count(&n).Error; err != nil {
			t.Fatalf("count: %v", err)
		}
		return n
	}
	fam := Filter{ActiveOnly: true}
	fam.UserIDs, fam.UserID = adminOwnerSet(ctx, db, 10)
	if n := count(fam); n != 3 {
		t.Fatalf("总代家族渠道应 3 条, 得 %d", n)
	}
	own := Filter{ActiveOnly: true}
	own.UserIDs, own.UserID = adminOwnerSet(ctx, db, 20)
	if n := count(own); n != 2 {
		t.Fatalf("普通供应商渠道应 2 条, 得 %d", n)
	}
}
