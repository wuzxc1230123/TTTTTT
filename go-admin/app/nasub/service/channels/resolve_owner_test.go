package channels

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/service/connection"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
)

// 上号归属解析：供应商（含总代）一律只能为自己上号——总代的家族经营体现
// 在渠道视野/折扣/结算口径，不在代上号；管理员仍可代自己创建链上的供应商。

var ownerRun atomic.Int64

func ownerDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:owner-%s-%d?mode=memory&cache=shared", t.Name(), ownerRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&adminmodels.SysUser{}, &models.PortalProfile{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	seed := func(id int, name string, createBy int, level int) {
		u := adminmodels.SysUser{Username: name, Password: "x", NickName: name, RoleId: 1, Status: "2"}
		u.CreateBy = createBy
		u.UserId = id
		if err := db.Create(&u).Error; err != nil {
			t.Fatalf("seed user %s: %v", name, err)
		}
		if level > 0 {
			if err := db.Create(&models.PortalProfile{UserId: id, Level: level}).Error; err != nil {
				t.Fatalf("seed profile %d: %v", id, err)
			}
		}
	}
	seed(1, "admin", 0, 0)                        // 管理员（无档案）
	seed(10, "master", 1, models.LevelMaster)     // 总代
	seed(11, "sub", 10, models.LevelSub)          // 子供应商
	seed(12, "stranger", 1, models.LevelSupplier) // 别人家的供应商
	seed(13, "orphan", 999, models.LevelSupplier) // 链外供应商（create_by=999）
	return db
}

func TestResolveOwnerSuppliersOnlyForThemselves(t *testing.T) {
	db := ownerDB(t)
	ctx := context.Background()

	// 总代/子供应商/普通供应商：指定任何人（含自己名下的子代理）都拒绝。
	for _, caller := range []int64{10, 11, 12} {
		for _, requested := range []int64{10, 11, 12} {
			if caller == requested {
				continue // 提交自己：走自我分支
			}
			own, err := resolveOwner(ctx, db, caller, false, requested)
			if err == nil {
				t.Fatalf("caller %d for %d must be rejected, got %+v", caller, requested, own)
			}
			var ce *connection.Error
			if !errors.As(err, &ce) || ce.Status != http.StatusForbidden {
				t.Fatalf("caller %d for %d err = %v, want 403 供应商只能为自己上号", caller, requested, err)
			}
		}
	}

	// 提交自己：归属自己，AdminID = 其 create_by。
	own, err := resolveOwner(ctx, db, 10, false, 10)
	if err != nil {
		t.Fatalf("master for self: %v", err)
	}
	if own.UserID != 10 || own.AdminID != 1 {
		t.Fatalf("self owner = %+v, want user 10 admin 1", own)
	}

	// 管理员链条不变：代自己创建链上的供应商上号。
	own, err = resolveOwner(ctx, db, 1, false, 12)
	if err != nil {
		t.Fatalf("admin for own supplier: %v", err)
	}
	if own.UserID != 12 || own.AdminID != 1 {
		t.Fatalf("admin-side owner = %+v, want user 12 admin 1", own)
	}

	// 管理员指定链外供应商：404 形状。
	if _, err := resolveOwner(ctx, db, 1, false, 13); err == nil {
		t.Fatal("admin for out-of-chain supplier must be rejected")
	}
}
