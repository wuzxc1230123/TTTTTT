package service

import (
	"context"
	"testing"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/dto"
)

// 供应商/子供应商账号启停：翻 sys_user.status（"2" 启用 / "1" 停用），框架
// 登录按 status='2' 过滤——停用即登录被拒。守卫：创建链可达、不能停自己、
// 总代只能停自己名下的子供应商、非总代不进子供应商启停。
func TestSupplierStatusToggle(t *testing.T) {
	db := familyDB(t)
	ctx := context.Background()
	seedFamilyUser(t, db, 711, "m", 1)
	seedFamilyProfile(t, db, 711, models.LevelSupplier)
	seedFamilyUser(t, db, 712, "s", 711)
	seedFamilyProfile(t, db, 712, models.LevelSub)
	seedFamilyUser(t, db, 713, "mm", 1)
	seedFamilyProfile(t, db, 713, models.LevelMaster)
	seedFamilyUser(t, db, 714, "sub-of-master", 713)
	seedFamilyProfile(t, db, 714, models.LevelSub)
	seedFamilyUser(t, db, 715, "plain", 1) // 无档案：不是供应商

	e := &Suppliers{}
	e.Orm = db
	allData := channels.Caller{UserID: 1, Username: "admin", AllData: true}
	loginable := func(id int) bool {
		var n int64
		if err := db.Raw("SELECT COUNT(*) FROM sys_user WHERE user_id = ? AND status = '2'", id).Scan(&n).Error; err != nil {
			t.Fatalf("read status: %v", err)
		}
		return n > 0
	}

	// 管理员停用供应商：登录口径立即失活，启用回 '2'。
	if err := e.SetSupplierStatus(ctx, allData, 711, false, 1, "admin"); err != nil {
		t.Fatalf("disable supplier: %v", err)
	}
	if loginable(711) {
		t.Fatal("停用后供应商仍在登录口径内")
	}
	if err := e.SetSupplierStatus(ctx, allData, 711, true, 1, "admin"); err != nil {
		t.Fatalf("enable supplier: %v", err)
	}
	if !loginable(711) {
		t.Fatal("启用后供应商应回登录口径")
	}

	// 不能停自己；无档案账号拒绝；创建链之外拒绝。
	if err := e.SetSupplierStatus(ctx, allData, 1, false, 1, "admin"); err == nil {
		t.Fatal("管理员停自己必须被拒")
	}
	if err := e.SetSupplierStatus(ctx, allData, 715, false, 1, "admin"); err == nil {
		t.Fatal("无档案账号不是供应商，必须被拒")
	}
	scoped := channels.Caller{UserID: 713, Username: "mm", AllData: false}
	if err := e.SetSupplierStatus(ctx, scoped, 711, false, 713, "mm"); err == nil {
		t.Fatal("创建链之外的供应商必须被拒")
	}

	// 总代停自己的子供应商；别人的子拒绝；非总代拒绝。
	if err := e.SetSubSupplierStatus(ctx, 713, 714, false, "mm"); err != nil {
		t.Fatalf("master disable own sub: %v", err)
	}
	if loginable(714) {
		t.Fatal("停用后子供应商仍在登录口径内")
	}
	if err := e.SetSubSupplierStatus(ctx, 713, 712, false, "mm"); err == nil {
		t.Fatal("别人的子供应商必须被拒")
	}
	if err := e.SetSubSupplierStatus(ctx, 711, 712, false, "m"); err == nil {
		t.Fatal("非总代必须被拒")
	}
	// 幂等：同值重放成功（开关双击不报错）。
	if err := e.SetSubSupplierStatus(ctx, 713, 714, false, "mm"); err != nil {
		t.Fatalf("replay disable: %v", err)
	}
	if err := e.SetSubSupplierStatus(ctx, 713, 714, true, "mm"); err != nil {
		t.Fatalf("enable own sub: %v", err)
	}
	if !loginable(714) {
		t.Fatal("启用后子供应商应回登录口径")
	}

	// 列表按状态筛选：默认口径（"2" 正常）不含停用账号，"1" 只见停用，空 = 全部。
	statusList := func(t *testing.T, q dto.SuppliersGetPageReq) map[int]struct{} {
		t.Helper()
		q.PageIndex, q.PageSize = 1, 10
		out := make([]dto.SupplierView, 0)
		var cnt int64
		if err := e.List(ctx, allData, q, &out, &cnt); err != nil {
			t.Fatalf("list suppliers: %v", err)
		}
		set := map[int]struct{}{}
		for _, r := range out {
			set[r.UserId] = struct{}{}
		}
		return set
	}
	if err := e.SetSupplierStatus(ctx, allData, 711, false, 1, "admin"); err != nil {
		t.Fatalf("disable 711: %v", err)
	}
	if _, hit := statusList(t, dto.SuppliersGetPageReq{Status: "2"})[711]; hit {
		t.Fatal("正常口径不应出现已停用账号")
	}
	if _, hit := statusList(t, dto.SuppliersGetPageReq{Status: "1"})[711]; !hit {
		t.Fatal("停用口径应含已停用账号")
	}
	if _, hit := statusList(t, dto.SuppliersGetPageReq{})[711]; !hit {
		t.Fatal("空状态 = 全部，应含已停用账号")
	}

	// 子供应商列表同一套筛选（总代口径）。
	subList := func(t *testing.T, q dto.SubSuppliersGetPageReq) map[int]struct{} {
		t.Helper()
		q.PageIndex, q.PageSize = 1, 10
		out := make([]dto.SupplierView, 0)
		var cnt int64
		if err := e.ListSubSuppliers(ctx, 713, q, &out, &cnt); err != nil {
			t.Fatalf("list subs: %v", err)
		}
		set := map[int]struct{}{}
		for _, r := range out {
			set[r.UserId] = struct{}{}
		}
		return set
	}
	if err := e.SetSubSupplierStatus(ctx, 713, 714, false, "mm"); err != nil {
		t.Fatalf("disable sub: %v", err)
	}
	if _, hit := subList(t, dto.SubSuppliersGetPageReq{Status: "2"})[714]; hit {
		t.Fatal("正常口径不应出现已停用子供应商")
	}
	if _, hit := subList(t, dto.SubSuppliersGetPageReq{Status: "1"})[714]; !hit {
		t.Fatal("停用口径应含已停用子供应商")
	}
	if _, hit := subList(t, dto.SubSuppliersGetPageReq{})[714]; !hit {
		t.Fatal("空状态 = 全部，应含已停用子供应商")
	}
	// 复位：711 回正常口径（后续排查不受影响）。
	if err := e.SetSupplierStatus(ctx, allData, 711, true, 1, "admin"); err != nil {
		t.Fatalf("re-enable 711: %v", err)
	}
}
