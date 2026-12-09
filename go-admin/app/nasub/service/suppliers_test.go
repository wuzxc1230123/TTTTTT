package service

import (
	"context"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/go-admin-team/go-admin-core/v2/logger"
	"github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/dto"
)

func supplierDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:supplier-"+strings.NewReplacer("/", "-", ":", "-").Replace(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&adminmodels.SysUser{}, &adminmodels.SysRole{}, &models.PortalProfile{}, &models.DiscountGroup{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func supplierSvc(db *gorm.DB) *Suppliers {
	return &Suppliers{Service: service.Service{Orm: db, Log: logger.NewHelper(logger.DefaultLogger)}}
}

// seedSupplierRoles 播默认「供应商」角色与一个旁人角色；省略供应商角色可测
// 未初始化口径。
func seedSupplierRoles(t *testing.T, db *gorm.DB, withSupplierRole bool) {
	t.Helper()
	if withSupplierRole {
		if err := db.Create(&adminmodels.SysRole{RoleId: 3, RoleName: "供应商", RoleKey: models.RoleKeyPortal}).Error; err != nil {
			t.Fatalf("seed supplier role: %v", err)
		}
	}
	if err := db.Create(&adminmodels.SysRole{RoleId: 4, RoleName: "操作员", RoleKey: "operator"}).Error; err != nil {
		t.Fatalf("seed operator role: %v", err)
	}
}

// seedGroups 播一枚启用组（id 自增为 1）与一枚停用组（id 2）：停用组退出
// 选用范围，创建/编辑选它都要被拒。停用组不能靠 Create 传 Enabled:false——
// 字段带 default:true，零值会被吞，落库后仍算启用；建完再单独翻开关。
func seedGroups(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := db.Create(&models.DiscountGroup{Name: "默认组", Enabled: true}).Error; err != nil {
		t.Fatalf("seed group: %v", err)
	}
	disabled := &models.DiscountGroup{Name: "停用组"}
	if err := db.Create(disabled).Error; err != nil {
		t.Fatalf("seed disabled group: %v", err)
	}
	if err := db.Model(disabled).Update("enabled", false).Error; err != nil {
		t.Fatalf("disable seeded group: %v", err)
	}
}

// 供应商：创建（哈希落库/固定角色/档案带分组绑定）→ 清单范围硬限自己创建
// 的 + 只挂供应商角色的 → 启停与编辑只动自己的行。
func TestSupplierLifecycle(t *testing.T) {
	db := supplierDB(t)
	s := supplierSvc(db)
	ctx := context.Background()
	seedSupplierRoles(t, db, true)
	seedGroups(t, db)

	view, err := s.Create(ctx, dto.SupplierCreateReq{
		Username: "  oper1 ", NickName: "供一号", Password: "pass1234", DiscountGroupId: 1,
	}, 1)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if view.Username != "oper1" || !view.Enabled || view.RoleName != "供应商" || view.RoleId != 3 {
		t.Fatalf("view = %+v", view)
	}
	if view.DiscountGroupId != 1 || view.DiscountGroupName != "默认组" {
		t.Fatalf("group binding = %d/%q, want 1/默认组", view.DiscountGroupId, view.DiscountGroupName)
	}

	// 哈希落库：Password 列是 bcrypt 而不是明文；角色固定挂默认供应商角色，
	// 档案随账号落库（Level 1 + 分组绑定）
	var row adminmodels.SysUser
	if err := db.First(&row, "user_id = ?", view.Id).Error; err != nil {
		t.Fatalf("get row: %v", err)
	}
	if strings.HasPrefix(row.Password, "pass1234") || len(row.Password) < 50 {
		t.Fatalf("password stored in plain/short form: %q", row.Password)
	}
	if row.CreateBy != 1 || row.Status != "2" || row.RoleId != 3 {
		t.Fatalf("parent link/status/role = %+v", row)
	}
	var profile models.PortalProfile
	if err := db.First(&profile, "user_id = ?", view.Id).Error; err != nil {
		t.Fatalf("get profile: %v", err)
	}
	if profile.Level != models.LevelSupplier || profile.DiscountGroupId != 1 {
		t.Fatalf("profile = %+v", profile)
	}

	// 另一位管理员（id=9）创建的供应商，不该出现在 caller=1 的清单里
	if _, err := s.Create(ctx, dto.SupplierCreateReq{
		Username: "other9", Password: "pass1234", DiscountGroupId: 1,
	}, 9); err != nil {
		t.Fatalf("create other: %v", err)
	}

	// 自己创建但挂旁的角色（operator）的账号：本页只查供应商，不进清单
	if err := db.Create(&adminmodels.SysUser{Username: "operator1", Password: "x", RoleId: 4, Status: "2"}).Error; err != nil {
		t.Fatalf("seed operator user: %v", err)
	}
	db.Model(&adminmodels.SysUser{}).Where("username = ?", "operator1").Update("create_by", 1)

	var list []dto.SupplierView
	var count int64
	if err := s.List(ctx, dto.SupplierGetPageReq{}, 1, &list, &count); err != nil {
		t.Fatalf("list: %v", err)
	}
	if count != 1 || len(list) != 1 || list[0].Username != "oper1" {
		t.Fatalf("list = %+v count %d, want only own suppliers", list, count)
	}

	// 关键字与状态过滤
	if err := s.List(ctx, dto.SupplierGetPageReq{Keyword: "不存在词"}, 1, &list, &count); err != nil || count != 0 {
		t.Fatalf("keyword filter: count=%d err=%v", count, err)
	}
	if err := s.SetStatus(ctx, view.Id, false, 1); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if err := s.List(ctx, dto.SupplierGetPageReq{Status: "1"}, 1, &list, &count); err != nil || count != 1 {
		t.Fatalf("list disabled: count=%d err=%v", count, err)
	}
	if err := s.List(ctx, dto.SupplierGetPageReq{Status: "2"}, 1, &list, &count); err != nil || count != 0 {
		t.Fatalf("list enabled after disable: count=%d err=%v", count, err)
	}

	// 启停范围隔离：别人的账号（other9，create_by=9）停不了
	if err := s.SetStatus(ctx, view.Id+1, true, 1); err == nil || !strings.Contains(err.Error(), "供应商不存在") {
		t.Fatalf("cross-owner status: err = %v", err)
	}

	// 校验边界：用户名空/超长、密码长度、重名、昵称超长、分组缺选/停用
	bad := []struct {
		name string
		req  dto.SupplierCreateReq
		want string
	}{
		{"用户名空白", dto.SupplierCreateReq{Username: "  ", Password: "pass1234", DiscountGroupId: 1}, "请填写用户名"},
		{"用户名超长", dto.SupplierCreateReq{Username: strings.Repeat("m", 33), Password: "pass1234", DiscountGroupId: 1}, "请填写用户名"},
		{"密码过短", dto.SupplierCreateReq{Username: "oper2", Password: "123", DiscountGroupId: 1}, "请填写密码"},
		{"密码过长", dto.SupplierCreateReq{Username: "oper2", Password: strings.Repeat("p", 65), DiscountGroupId: 1}, "请填写密码"},
		{"重名", dto.SupplierCreateReq{Username: "oper1", Password: "pass1234", DiscountGroupId: 1}, "用户名已存在"},
		{"昵称超长", dto.SupplierCreateReq{Username: "oper2", NickName: strings.Repeat("n", 65), Password: "pass1234", DiscountGroupId: 1}, "昵称最多 64 个字符"},
		{"分组缺选", dto.SupplierCreateReq{Username: "oper2", Password: "pass1234"}, "请选择折扣分组"},
		{"分组不存在", dto.SupplierCreateReq{Username: "oper2", Password: "pass1234", DiscountGroupId: 99}, "折扣分组不存在或已停用"},
		{"分组已停用", dto.SupplierCreateReq{Username: "oper2", Password: "pass1234", DiscountGroupId: 2}, "折扣分组不存在或已停用"},
	}
	for _, tc := range bad {
		_, err := s.Create(ctx, tc.req, 1)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want containing %q", tc.name, err, tc.want)
		}
	}
}

// 未播种默认角色的库上创建一口回绝，不落半行。
func TestSupplierCreateWithoutRole(t *testing.T) {
	db := supplierDB(t)
	s := supplierSvc(db)
	seedSupplierRoles(t, db, false)

	_, err := s.Create(context.Background(), dto.SupplierCreateReq{
		Username: "oper1", Password: "pass1234", DiscountGroupId: 1,
	}, 1)
	if err == nil || !strings.Contains(err.Error(), "供应商角色未初始化") {
		t.Fatalf("err = %v, want 供应商角色未初始化", err)
	}
}

// 编辑：昵称随时可改；密码留空不动、给了就换哈希；折扣分组可换（停用组
// 仍被拒）；范围只限自己创建且挂着供应商角色的行。
func TestSupplierUpdate(t *testing.T) {
	db := supplierDB(t)
	s := supplierSvc(db)
	ctx := context.Background()
	seedSupplierRoles(t, db, true)
	seedGroups(t, db)

	view, err := s.Create(ctx, dto.SupplierCreateReq{
		Username: "oper1", NickName: "旧昵称", Password: "pass1234", DiscountGroupId: 1,
	}, 1)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	var before adminmodels.SysUser
	if err := db.First(&before, "user_id = ?", view.Id).Error; err != nil {
		t.Fatalf("get row: %v", err)
	}

	// 只改昵称：密码哈希原地不动
	if _, err := s.Update(ctx, view.Id, dto.SupplierUpdateReq{NickName: "新昵称", DiscountGroupId: 1}, 1); err != nil {
		t.Fatalf("update nickname: %v", err)
	}
	var after adminmodels.SysUser
	if err := db.First(&after, "user_id = ?", view.Id).Error; err != nil {
		t.Fatalf("get row: %v", err)
	}
	if after.NickName != "新昵称" || after.Password != before.Password {
		t.Fatalf("nickname update = %+v (was %+v)", after, before)
	}

	// 给了密码：换哈希且新密码可登录（bcrypt 校验通过）
	upd, err := s.Update(ctx, view.Id, dto.SupplierUpdateReq{NickName: "新昵称", Password: "newpass99", DiscountGroupId: 1}, 1)
	if err != nil {
		t.Fatalf("update password: %v", err)
	}
	var reloaded adminmodels.SysUser
	if err := db.First(&reloaded, "user_id = ?", view.Id).Error; err != nil {
		t.Fatalf("get row: %v", err)
	}
	if reloaded.Password == before.Password {
		t.Fatalf("password not rotated")
	}
	if bcrypt.CompareHashAndPassword([]byte(reloaded.Password), []byte("newpass99")) != nil {
		t.Fatalf("new hash does not verify: %q", reloaded.Password)
	}
	if upd.NickName != "新昵称" {
		t.Fatalf("update view = %+v", upd)
	}

	// 换组：档案行的绑定跟着走，回执里的组名同步
	if err := db.Create(&models.DiscountGroup{Name: "新组", Enabled: true}).Error; err != nil {
		t.Fatalf("seed new group: %v", err)
	}
	upd, err = s.Update(ctx, view.Id, dto.SupplierUpdateReq{NickName: "新昵称", DiscountGroupId: 3}, 1)
	if err != nil {
		t.Fatalf("update group: %v", err)
	}
	if upd.DiscountGroupId != 3 || upd.DiscountGroupName != "新组" {
		t.Fatalf("group rebind = %d/%q, want 3/新组", upd.DiscountGroupId, upd.DiscountGroupName)
	}
	var profile models.PortalProfile
	if err := db.First(&profile, "user_id = ?", view.Id).Error; err != nil {
		t.Fatalf("get profile: %v", err)
	}
	if profile.DiscountGroupId != 3 {
		t.Fatalf("profile binding = %d, want 3", profile.DiscountGroupId)
	}

	// 校验边界：昵称超长、密码长度出界、停用组
	if _, err := s.Update(ctx, view.Id, dto.SupplierUpdateReq{NickName: strings.Repeat("n", 65), DiscountGroupId: 1}, 1); err == nil || !strings.Contains(err.Error(), "昵称最多 64 个字符") {
		t.Fatalf("nick too long: err = %v", err)
	}
	if _, err := s.Update(ctx, view.Id, dto.SupplierUpdateReq{NickName: "x", Password: "123", DiscountGroupId: 1}, 1); err == nil || !strings.Contains(err.Error(), "密码须为 6 至 64 个字符") {
		t.Fatalf("password too short: err = %v", err)
	}
	if _, err := s.Update(ctx, view.Id, dto.SupplierUpdateReq{NickName: "x", DiscountGroupId: 2}, 1); err == nil || !strings.Contains(err.Error(), "折扣分组不存在或已停用") {
		t.Fatalf("disabled group: err = %v", err)
	}

	// 范围隔离：别人的供应商编辑不了；挂旁角色的账号不归本页编辑
	if _, err := s.Update(ctx, view.Id, dto.SupplierUpdateReq{NickName: "劫持", DiscountGroupId: 1}, 9); err == nil || !strings.Contains(err.Error(), "供应商不存在") {
		t.Fatalf("cross-owner update: err = %v", err)
	}
	if err := db.Create(&adminmodels.SysUser{Username: "operator1", Password: "x", RoleId: 4, Status: "2", CreateBy: 1}).Error; err != nil {
		t.Fatalf("seed operator user: %v", err)
	}
	var oper adminmodels.SysUser
	if err := db.First(&oper, "username = ?", "operator1").Error; err != nil {
		t.Fatalf("get operator: %v", err)
	}
	if _, err := s.Update(ctx, oper.UserId, dto.SupplierUpdateReq{NickName: "冒名", DiscountGroupId: 1}, 1); err == nil || !strings.Contains(err.Error(), "该账号不是供应商") {
		t.Fatalf("non-supplier update: err = %v", err)
	}
}
