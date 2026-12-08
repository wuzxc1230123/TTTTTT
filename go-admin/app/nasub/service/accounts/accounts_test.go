package accounts

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
)

var dbRun atomic.Int64

// openDB 播种 sys_user 与档案表：1 个总代（10，名下 11、12 两个子供应商）、
// 1 个普通供应商（20）、1 个档案行 level 为 NULL 的老账号（30）、1 个子代
// （13，挂在别的总代 99 名下）。
func openDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:accounts-%d?mode=memory&cache=shared", dbRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.PortalProfile{}); err != nil {
		t.Fatalf("migrate profile: %v", err)
	}
	if err := db.Exec(`CREATE TABLE sys_user (user_id INTEGER PRIMARY KEY, username TEXT, create_by BIGINT)`).Error; err != nil {
		t.Fatalf("create sys_user: %v", err)
	}
	users := []struct {
		id       int
		username string
		createBy int
	}{
		{10, "master", 0}, {11, "sub-a", 10}, {12, "sub-b", 10}, {13, "sub-elsewhere", 99}, {20, "plain", 0}, {30, "legacy", 0},
	}
	for _, u := range users {
		if err := db.Exec(`INSERT INTO sys_user (user_id, username, create_by) VALUES (?, ?, ?)`, u.id, u.username, u.createBy).Error; err != nil {
			t.Fatalf("seed user %d: %v", u.id, err)
		}
	}
	for id, level := range map[int]int{10: models.LevelMaster, 11: models.LevelSub, 12: models.LevelSub, 13: models.LevelSub, 20: models.LevelSupplier} {
		if err := db.Create(&models.PortalProfile{UserId: id, Level: level}).Error; err != nil {
			t.Fatalf("seed profile %d: %v", id, err)
		}
	}
	if err := db.Exec(`INSERT INTO nasub_portal_profile (user_id, level) VALUES (30, NULL)`).Error; err != nil {
		t.Fatalf("seed the legacy profile: %v", err)
	}
	return db
}

// 名字按 id 去重、丢掉非正数、读不到的（账号已删、表不在）留空——名字列不
// 拖垮列表，也不报错。
func TestNamesAnswerWhatExistsAndSkipTheRest(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	got := Names(ctx, db, []int64{10, 11, 10, 0, -3, 999, 20})
	if len(got) != 3 || got[10] != "master" || got[11] != "sub-a" || got[20] != "plain" {
		t.Fatalf("names = %v, want exactly the three accounts that exist (each once)", got)
	}
	if empty := Names(ctx, db, nil); len(empty) != 0 {
		t.Fatalf("names of nothing = %v, want an empty map", empty)
	}
	// 超过一页（inChunk）的 id 也读全：分片不丢不重。
	many := make([]int64, 0, inChunk+5)
	for i := 0; i < inChunk+5; i++ {
		many = append(many, int64(i+1))
	}
	if got := Names(ctx, db, many); len(got) != 6 {
		t.Fatalf("names over two chunks = %d, want the 6 seeded accounts", len(got))
	}
	if err := db.Exec(`DROP TABLE sys_user`).Error; err != nil {
		t.Fatal(err)
	}
	if got := Names(ctx, db, []int64{10}); len(got) != 0 {
		t.Fatalf("names with the table gone = %v, want empty and no panic", got)
	}
}

// 层级：总代 / 普通 / 子代各归各位；level 为 NULL 的老档案读作普通供应商
// （与 models 的约定一致）；没有档案的账号是 0。
func TestSupplierLevelReadsALegacyRowAsAPlainSupplier(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	for id, want := range map[int64]int{10: models.LevelMaster, 11: models.LevelSub, 20: models.LevelSupplier, 30: models.LevelSupplier, 999: 0} {
		if got := SupplierLevel(ctx, db, id); got != want {
			t.Errorf("level of %d = %d, want %d", id, got, want)
		}
	}
}

// 家族：总代 = 自己 + 名下子供应商（别人名下的不算）；其余账号只有自己；
// 读失败（表不在）也至少答自己。
func TestFamilyCoversTheMasterAndItsOwnSubs(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	if got := Family(ctx, db, 10); len(got) != 3 || got[0] != 10 || got[1] != 11 || got[2] != 12 {
		t.Fatalf("master's family = %v, want [10 11 12]", got)
	}
	for _, self := range []int64{11, 12, 13, 20, 30, 999} {
		if got := Family(ctx, db, self); len(got) != 1 || got[0] != self {
			t.Errorf("family of %d = %v, want [%d]", self, got, self)
		}
	}
	if err := db.Exec(`DROP TABLE nasub_portal_profile`).Error; err != nil {
		t.Fatal(err)
	}
	if got := Family(ctx, db, 10); len(got) != 1 || got[0] != 10 {
		t.Fatalf("family with the table gone = %v, want [10]", got)
	}
}
