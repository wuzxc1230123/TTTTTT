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

func subSupplierDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:subacct-"+strings.NewReplacer("/", "-", ":", "-").Replace(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&adminmodels.SysUser{}, &adminmodels.SysRole{}, &models.PortalProfile{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func subSupplierSvc(db *gorm.DB) *SubSuppliers {
	return &SubSuppliers{Service: service.Service{Orm: db, Log: logger.NewHelper(logger.DefaultLogger)}}
}

// seedRoles 播默认「子供应商」角色与一个旁人角色。
func seedRoles(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := db.Create(&adminmodels.SysRole{RoleId: 3, RoleName: "子供应商", RoleKey: models.RoleKeyPortalSub}).Error; err != nil {
		t.Fatalf("seed sub role: %v", err)
	}
	if err := db.Create(&adminmodels.SysRole{RoleId: 4, RoleName: "操作员", RoleKey: "operator"}).Error; err != nil {
		t.Fatalf("seed operator role: %v", err)
	}
}

// seedSubUser 直插一行子供应商（创建端点已下线，测试数据不再走 Create）：
// 密码哈希落 bcrypt，create_by 是父链接。
func seedSubUser(t *testing.T, db *gorm.DB, username, nickName string, createBy int) adminmodels.SysUser {
	t.Helper()
	row := adminmodels.SysUser{
		Username: username, NickName: nickName,
		Password: "pass1234", RoleId: 3, Status: "2", CreateBy: createBy,
	}
	if err := row.Encrypt(); err != nil {
		t.Fatalf("hash: %v", err)
	}
	if err := db.Create(&row).Error; err != nil {
		t.Fatalf("seed sub user: %v", err)
	}
	return row
}

// seedCreator 直插一行创建者（父账号），供 creatorUsername 解析。
func seedCreator(t *testing.T, db *gorm.DB, id int, username string) {
	t.Helper()
	if err := db.Create(&adminmodels.SysUser{UserId: id, Username: username, Password: "x", RoleId: 4, Status: "2"}).Error; err != nil {
		t.Fatalf("seed creator %d: %v", id, err)
	}
}

// 子供应商两套口径：管理端 List 全量（所有人的子供应商，creatorUsername
// 标归属、只认子供应商角色）；工作台 ListMine 硬限自己创建的 → 工作台的
// 启停只动自己的行，管理端的启停谁建都能动。
func TestSubSupplierLifecycle(t *testing.T) {
	db := subSupplierDB(t)
	s := subSupplierSvc(db)
	ctx := context.Background()
	seedRoles(t, db)
	// 两位创建者（供应商）：1 supp1、9 supp9——归属列各回各的用户名
	seedCreator(t, db, 1, "supp1")
	seedCreator(t, db, 9, "supp9")

	row := seedSubUser(t, db, "oper1", "子供一号", 1)

	// 另一位供应商（id=9）在工作台创建的子供应商：管理端要能看见
	other := seedSubUser(t, db, "other9", "", 9)

	// 挂旁的角色（operator）的账号：两套口径都只认子供应商，不进清单
	if err := db.Create(&adminmodels.SysUser{Username: "operator1", Password: "x", RoleId: 4, Status: "2", CreateBy: 1}).Error; err != nil {
		t.Fatalf("seed operator user: %v", err)
	}

	// 管理端全量：两家的子供应商都在，归属列各回各的用户名
	var list []dto.SubSupplierView
	var count int64
	if err := s.List(ctx, dto.SubSupplierGetPageReq{}, &list, &count); err != nil {
		t.Fatalf("admin list: %v", err)
	}
	if count != 2 || len(list) != 2 || list[0].Username != "oper1" || list[1].Username != "other9" {
		t.Fatalf("admin list = %+v count %d, want sub-suppliers of both creators", list, count)
	}
	if list[0].CreatorUsername != "supp1" || list[1].CreatorUsername != "supp9" {
		t.Fatalf("creator usernames = %q / %q, want supp1 / supp9", list[0].CreatorUsername, list[1].CreatorUsername)
	}

	// 工作台自建：caller=1 只见自己的那一行
	if err := s.ListMine(ctx, dto.SubSupplierGetPageReq{}, 1, &list, &count); err != nil {
		t.Fatalf("portal list: %v", err)
	}
	if count != 1 || len(list) != 1 || list[0].Username != "oper1" {
		t.Fatalf("portal list = %+v count %d, want only own sub-suppliers", list, count)
	}
	if list[0].CreatorUsername != "supp1" {
		t.Fatalf("portal creator username = %q, want supp1", list[0].CreatorUsername)
	}

	// 关键字与状态过滤（两套口径同面）
	if err := s.List(ctx, dto.SubSupplierGetPageReq{Keyword: "不存在词"}, &list, &count); err != nil || count != 0 {
		t.Fatalf("keyword filter: count=%d err=%v", count, err)
	}
	if err := s.SetStatusMine(ctx, row.UserId, false, 1); err != nil {
		t.Fatalf("disable own: %v", err)
	}
	if err := s.List(ctx, dto.SubSupplierGetPageReq{Status: "1"}, &list, &count); err != nil || count != 1 {
		t.Fatalf("list disabled: count=%d err=%v", count, err)
	}
	// 启用面此时剩 other9（另一家的行没被 caller=1 动过）
	if err := s.List(ctx, dto.SubSupplierGetPageReq{Status: "2"}, &list, &count); err != nil || count != 1 || list[0].Username != "other9" {
		t.Fatalf("list enabled after disable: count=%d err=%v, want only other9", count, err)
	}

	// 工作台启停范围隔离：别人的账号（other9，create_by=9）停不了
	if err := s.SetStatusMine(ctx, other.UserId, true, 1); err == nil || !strings.Contains(err.Error(), "子供应商不存在") {
		t.Fatalf("cross-owner status: err = %v", err)
	}

	// 管理端启停全量口径：别人建的子供应商（other9）也能动
	if err := s.SetStatus(ctx, other.UserId, false); err != nil {
		t.Fatalf("admin disable other's row: %v", err)
	}
	var otherRow adminmodels.SysUser
	if err := db.First(&otherRow, "user_id = ?", other.UserId).Error; err != nil {
		t.Fatalf("get other row: %v", err)
	}
	if otherRow.Status != "1" {
		t.Fatalf("other row status = %q, want disabled", otherRow.Status)
	}

	// 管理端启停仍只认子供应商：旁角色（operator1）与不存在的 id 都拒
	var oper adminmodels.SysUser
	if err := db.First(&oper, "username = ?", "operator1").Error; err != nil {
		t.Fatalf("get operator: %v", err)
	}
	if err := s.SetStatus(ctx, oper.UserId, true); err == nil || !strings.Contains(err.Error(), "不是子供应商") {
		t.Fatalf("non-sub status: err = %v", err)
	}
	if err := s.SetStatus(ctx, 9999, true); err == nil || !strings.Contains(err.Error(), "子供应商不存在") {
		t.Fatalf("missing status: err = %v", err)
	}
}

// 编辑：昵称随时可改；密码留空不动、给了就换哈希。管理端 Update 全量
// （谁建都能改）；工作台 UpdateMine 只限自己创建且挂着子供应商角色的行。
func TestSubSupplierUpdate(t *testing.T) {
	db := subSupplierDB(t)
	s := subSupplierSvc(db)
	ctx := context.Background()
	seedRoles(t, db)
	seedCreator(t, db, 1, "supp1")
	seedCreator(t, db, 9, "supp9")

	row := seedSubUser(t, db, "oper1", "旧昵称", 1)

	// 工作台只改昵称：密码哈希原地不动
	if _, err := s.UpdateMine(ctx, row.UserId, dto.SubSupplierUpdateReq{NickName: "新昵称"}, 1); err != nil {
		t.Fatalf("update nickname: %v", err)
	}
	var after adminmodels.SysUser
	if err := db.First(&after, "user_id = ?", row.UserId).Error; err != nil {
		t.Fatalf("get row: %v", err)
	}
	if after.NickName != "新昵称" || after.Password != row.Password {
		t.Fatalf("nickname update = %+v (was %+v)", after, row)
	}

	// 管理端给了密码：换哈希且新密码可登录（bcrypt 校验通过）——不限创建者
	upd, err := s.Update(ctx, row.UserId, dto.SubSupplierUpdateReq{NickName: "新昵称", Password: "newpass99"})
	if err != nil {
		t.Fatalf("admin update password: %v", err)
	}
	var reloaded adminmodels.SysUser
	if err := db.First(&reloaded, "user_id = ?", row.UserId).Error; err != nil {
		t.Fatalf("get row: %v", err)
	}
	if reloaded.Password == row.Password {
		t.Fatalf("password not rotated")
	}
	if bcrypt.CompareHashAndPassword([]byte(reloaded.Password), []byte("newpass99")) != nil {
		t.Fatalf("new hash does not verify: %q", reloaded.Password)
	}
	if upd.NickName != "新昵称" || upd.CreatorUsername != "supp1" {
		t.Fatalf("update view = %+v", upd)
	}

	// 校验边界：昵称超长、密码长度出界
	if _, err := s.UpdateMine(ctx, row.UserId, dto.SubSupplierUpdateReq{NickName: strings.Repeat("n", 65)}, 1); err == nil || !strings.Contains(err.Error(), "昵称最多 64 个字符") {
		t.Fatalf("nick too long: err = %v", err)
	}
	if _, err := s.UpdateMine(ctx, row.UserId, dto.SubSupplierUpdateReq{NickName: "x", Password: "123"}, 1); err == nil || !strings.Contains(err.Error(), "密码须为 6 至 64 个字符") {
		t.Fatalf("password too short: err = %v", err)
	}

	// 工作台范围隔离：别人的子供应商编辑不了
	if _, err := s.UpdateMine(ctx, row.UserId, dto.SubSupplierUpdateReq{NickName: "劫持"}, 9); err == nil || !strings.Contains(err.Error(), "子供应商不存在") {
		t.Fatalf("cross-owner update: err = %v", err)
	}
	// 管理端全量口径：别人建的一样能改（supp9 建的子账号改昵称）
	other := seedSubUser(t, db, "other9", "", 9)
	if _, err := s.Update(ctx, other.UserId, dto.SubSupplierUpdateReq{NickName: "管理端改"}); err != nil {
		t.Fatalf("admin update other's row: %v", err)
	}

	// 挂旁角色的账号不归本页编辑（管理端口径也要挡）
	if err := db.Create(&adminmodels.SysUser{Username: "operator1", Password: "x", RoleId: 4, Status: "2", CreateBy: 1}).Error; err != nil {
		t.Fatalf("seed operator user: %v", err)
	}
	var oper adminmodels.SysUser
	if err := db.First(&oper, "username = ?", "operator1").Error; err != nil {
		t.Fatalf("get operator: %v", err)
	}
	if _, err := s.UpdateMine(ctx, oper.UserId, dto.SubSupplierUpdateReq{NickName: "越权"}, 1); err == nil || !strings.Contains(err.Error(), "不是子供应商") {
		t.Fatalf("non-sub update: err = %v", err)
	}
	if _, err := s.Update(ctx, oper.UserId, dto.SubSupplierUpdateReq{NickName: "越权"}); err == nil || !strings.Contains(err.Error(), "不是子供应商") {
		t.Fatalf("non-sub admin update: err = %v", err)
	}
}

// 工作台创建子供应商（供应商自服务）：调用者必须是持档案的供应商；账号
// 固定挂「子供应商」角色、create_by = 供应商、**档案行随账号同事务落库**
// （Level 3 + 继承创建者的折扣分组绑定）——没有档案行的子账号会被
// WorkbenchGuard 挡在所有工作台路由外。
func TestSubSupplierCreate(t *testing.T) {
	db := subSupplierDB(t)
	s := subSupplierSvc(db)
	ctx := context.Background()
	seedRoles(t, db)

	// 调用者：供应商 1（档案 Level 1，绑定分组 7）
	if err := db.Create(&adminmodels.SysUser{UserId: 1, Username: "supp1", Password: "x", RoleId: 4, Status: "2"}).Error; err != nil {
		t.Fatalf("seed supplier: %v", err)
	}
	if err := db.Create(&models.PortalProfile{UserId: 1, Level: models.LevelSupplier, DiscountGroupId: 7}).Error; err != nil {
		t.Fatalf("seed supplier profile: %v", err)
	}

	view, err := s.Create(ctx, 1, dto.SubSupplierCreateReq{
		Username: " sub1 ", NickName: "一号", Password: "pass1234",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if view.Username != "sub1" || !view.Enabled || view.RoleId != 3 || view.RoleName != "子供应商" || view.CreatorUsername != "supp1" {
		t.Fatalf("view = %+v", view)
	}

	// 落库两行：账号（哈希 + 父链接）与档案（Level 3 + 分组继承）
	var row adminmodels.SysUser
	if err := db.First(&row, "user_id = ?", view.Id).Error; err != nil {
		t.Fatalf("get row: %v", err)
	}
	if row.CreateBy != 1 || row.Status != "2" || row.RoleId != 3 {
		t.Fatalf("row = %+v", row)
	}
	if strings.HasPrefix(row.Password, "pass1234") || len(row.Password) < 50 {
		t.Fatalf("password stored in plain/short form: %q", row.Password)
	}
	var profile models.PortalProfile
	if err := db.First(&profile, "user_id = ?", view.Id).Error; err != nil {
		t.Fatalf("sub profile missing (workbench guard would 403 this account): %v", err)
	}
	if profile.Level != models.LevelSub || profile.DiscountGroupId != 7 {
		t.Fatalf("profile = %+v, want level 3 with group 7 inherited", profile)
	}

	// 校验边界：用户名空/超长、密码长度、重名、昵称超长
	bad := []struct {
		name string
		req  dto.SubSupplierCreateReq
		want string
	}{
		{"用户名空白", dto.SubSupplierCreateReq{Username: "  ", Password: "pass1234"}, "请填写用户名"},
		{"用户名超长", dto.SubSupplierCreateReq{Username: strings.Repeat("m", 33), Password: "pass1234"}, "请填写用户名"},
		{"密码过短", dto.SubSupplierCreateReq{Username: "sub2", Password: "123"}, "请填写密码"},
		{"密码过长", dto.SubSupplierCreateReq{Username: "sub2", Password: strings.Repeat("p", 65)}, "请填写密码"},
		{"重名", dto.SubSupplierCreateReq{Username: "sub1", Password: "pass1234"}, "用户名已存在"},
		{"昵称超长", dto.SubSupplierCreateReq{Username: "sub2", NickName: strings.Repeat("n", 65), Password: "pass1234"}, "昵称最多 64 个字符"},
	}
	for _, tc := range bad {
		_, err := s.Create(ctx, 1, tc.req)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want containing %q", tc.name, err, tc.want)
		}
	}
}

// 创建的第二道兜底：无档案账号（casbin 配错时的直调）与子供应商（Level 3）
// 都不许养子供应商。
func TestSubSupplierCreateCallerGuard(t *testing.T) {
	db := subSupplierDB(t)
	s := subSupplierSvc(db)
	ctx := context.Background()
	seedRoles(t, db)

	// 无档案的管理员直调：拒绝
	if _, err := s.Create(ctx, 99, dto.SubSupplierCreateReq{Username: "sub9", Password: "pass1234"}); err == nil || !strings.Contains(err.Error(), "仅供应商") {
		t.Fatalf("admin caller: err = %v, want 仅供应商", err)
	}

	// 子供应商（Level 3）自己再养：拒绝
	db.Create(&adminmodels.SysUser{UserId: 5, Username: "sub0", Password: "x", RoleId: 3, Status: "2"})
	db.Create(&models.PortalProfile{UserId: 5, Level: models.LevelSub})
	if _, err := s.Create(ctx, 5, dto.SubSupplierCreateReq{Username: "sub9", Password: "pass1234"}); err == nil || !strings.Contains(err.Error(), "不能再创建") {
		t.Fatalf("sub caller: err = %v, want 不能再创建", err)
	}
}
