package service

import (
	"context"
	"fmt"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/dto"
)

// The supplier family (供应商/总代/子供应商): the tier helpers, the one-step
// account creations and the family gates. Money flows live in
// bills_rates_test.go (daily bills + special rate applies).

var familyDBRun int

func familyDB(t *testing.T) *gorm.DB {
	t.Helper()
	familyDBRun++
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:family-%s-%d?mode=memory&cache=shared", t.Name(), familyDBRun)), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(
		&adminmodels.SysUser{}, &adminmodels.SysRole{}, // SysRole 的 many2many 顺带建 sys_role_menu
		&models.PortalProfile{}, &models.Channel{}, &models.ChannelPlacement{}, &models.Supply{},
		&models.Template{}, &models.Settlement{}, &models.SettlementItem{},
		&models.SettleBill{}, &models.SettleBillChannel{}, &models.SettleRun{}, &models.RateApply{}, &models.ChannelGroup{},
		&models.AuditLog{}, // audit.Write 的落点，避免每条建号/结账刷错误日志
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// 金额口径接缝：无站点池的测试环境里单位是 0，先固定一个 1 quota=0.5 美元。
	old := homeUnitOverride
	homeUnitOverride = 0.5
	t.Cleanup(func() { homeUnitOverride = old })
	return db
}

func seedFamilyRole(t *testing.T, db *gorm.DB, roleKey string) int {
	t.Helper()
	role := adminmodels.SysRole{RoleName: roleKey, RoleKey: roleKey, DataScope: "5", Status: "2", RoleSort: 9}
	if err := db.Create(&role).Error; err != nil {
		t.Fatalf("seed role %s: %v", roleKey, err)
	}
	if err := db.Exec("INSERT INTO sys_role_menu (role_id, menu_id) VALUES (?, 9600)", role.RoleId).Error; err != nil {
		t.Fatalf("seed role menu: %v", err)
	}
	return role.RoleId
}

func seedFamilyUser(t *testing.T, db *gorm.DB, id int, username string, createBy int) {
	t.Helper()
	u := adminmodels.SysUser{Username: username, Password: "secret", NickName: username, RoleId: 1, Status: "2"}
	u.CreateBy = createBy
	u.UserId = id
	if err := db.Create(&u).Error; err != nil {
		t.Fatalf("seed user %s: %v", username, err)
	}
}

func seedFamilyProfile(t *testing.T, db *gorm.DB, userID, level int) {
	t.Helper()
	if err := db.Create(&models.PortalProfile{UserId: userID, Level: level}).Error; err != nil {
		t.Fatalf("seed profile %d: %v", userID, err)
	}
}

func seedFamilyChannel(t *testing.T, db *gorm.DB, id, owner int, quota float64) {
	t.Helper()
	if err := db.Create(&models.Channel{Id: id, OwnerUserId: owner, AdminId: createByOf(t, db, owner), CachedUsedQuota: &quota}).Error; err != nil {
		t.Fatalf("seed channel %d: %v", id, err)
	}
}

func createByOf(t *testing.T, db *gorm.DB, userID int) int {
	t.Helper()
	var by int
	if err := db.Raw("SELECT create_by FROM sys_user WHERE user_id = ?", userID).Scan(&by).Error; err != nil {
		t.Fatalf("read create_by: %v", err)
	}
	return by
}

func TestCreateSupplierTierAndRole(t *testing.T) {
	db := familyDB(t)
	seedFamilyRole(t, db, "nasub_portal")
	seedFamilyRole(t, db, "nasub_portal_master")
	e := &Suppliers{}
	e.Orm = db
	ctx := context.Background()

	// 供应商：默认（level 0）落 1；总代：显式 2；子供应商：后台不可建。
	id1, err := e.CreateSupplier(ctx, dto.SupplierCreateReq{Username: "plain", Password: "secret", NickName: "普通供应商"}, 1, "admin")
	if err != nil {
		t.Fatalf("create supplier: %v", err)
	}
	id2, err := e.CreateSupplier(ctx, dto.SupplierCreateReq{Username: "master", Password: "secret", NickName: "总代", Level: models.LevelMaster}, 1, "admin")
	if err != nil {
		t.Fatalf("create master: %v", err)
	}
	if _, err := e.CreateSupplier(ctx, dto.SupplierCreateReq{Username: "subman", Password: "secret", NickName: "x", Level: models.LevelSub}, 1, "admin"); err == nil {
		t.Fatal("admin creating a sub-supplier must be rejected")
	}
	var lvl1, lvl2, by2 int
	db.Raw("SELECT level FROM nasub_portal_profile WHERE user_id = ?", id1).Scan(&lvl1)
	var masterRow struct {
		Level    int
		CreateBy int
	}
	db.Raw("SELECT p.level, u.create_by FROM nasub_portal_profile p JOIN sys_user u ON u.user_id = p.user_id WHERE p.user_id = ?", id2).Scan(&masterRow)
	lvl2, by2 = masterRow.Level, masterRow.CreateBy
	if lvl1 != models.LevelSupplier || lvl2 != models.LevelMaster || by2 != 1 {
		t.Fatalf("levels/owner = %d/%d/%d, want %d/%d/1", lvl1, lvl2, by2, models.LevelSupplier, models.LevelMaster)
	}
}

func TestCreateSubSupplierGateAndFamilyHelpers(t *testing.T) {
	db := familyDB(t)
	seedFamilyRole(t, db, "nasub_portal")
	seedFamilyRole(t, db, "nasub_portal_sub")
	seedFamilyRole(t, db, "nasub_portal_master")
	e := &Suppliers{}
	e.Orm = db
	ctx := context.Background()

	master := int64(201)
	seedFamilyUser(t, db, 201, "master", 1)
	seedFamilyProfile(t, db, 201, models.LevelMaster)

	id, err := e.CreateSubSupplier(ctx, master, dto.SubCreateReq{Username: "subby", Password: "secret", NickName: "子供应商"}, "master")
	if err != nil {
		t.Fatalf("create sub: %v", err)
	}
	var lvl, by int
	var subRow struct {
		Level    int
		CreateBy int
	}
	db.Raw("SELECT p.level, u.create_by FROM nasub_portal_profile p JOIN sys_user u ON u.user_id = p.user_id WHERE p.user_id = ?", id).Scan(&subRow)
	lvl, by = subRow.Level, subRow.CreateBy
	if lvl != models.LevelSub || by != 201 {
		t.Fatalf("sub level/owner = %d/%d, want 3/201", lvl, by)
	}

	// 非总代调用一律拒绝：普通供应商与无档案账号同话术。（种子 id 与服务
	// 建号的自增 id 错开：自增从 1 起，种子用 2xx 段。）
	seedFamilyUser(t, db, 210, "plain", 1)
	seedFamilyProfile(t, db, 210, models.LevelSupplier)
	if _, err := e.CreateSubSupplier(ctx, 210, dto.SubCreateReq{Username: "nope1", Password: "secret", NickName: "x"}, "p"); err == nil {
		t.Fatal("plain supplier creating a sub must be rejected")
	}
	if _, err := e.CreateSubSupplier(ctx, 211, dto.SubCreateReq{Username: "nope2", Password: "secret", NickName: "x"}, "a"); err == nil {
		t.Fatal("non-supplier creating a sub must be rejected")
	}

	// 家族助手：总代的家族含自己与子供应商；子供应商的归属人是总代。
	family := familyUserIDs(ctx, db, master)
	if len(family) != 2 || family[0] != master || family[1] != int64(id) {
		t.Fatalf("family = %v, want [201 %d]", family, id)
	}
	if got := familyUserIDs(ctx, db, 210); len(got) != 1 || got[0] != 210 {
		t.Fatalf("plain supplier family = %v, want [210]", got)
	}
	if got := settleOwnerOf(ctx, db, int64(id)); got != master {
		t.Fatalf("sub settle owner = %d, want %d", got, master)
	}
	if got := settleOwnerOf(ctx, db, master); got != master {
		t.Fatalf("master settle owner = %d, want itself", master)
	}
	if got := profileLevelOf(ctx, db, master); got != models.LevelMaster {
		t.Fatalf("profileLevelOf(master) = %d", got)
	}
	if got := profileLevelOf(ctx, db, 999); got != 0 {
		t.Fatalf("profileLevelOf(non-supplier) = %d, want 0", got)
	}
}

func TestUnmakeSupplierFamilyGates(t *testing.T) {
	db := familyDB(t)
	seedFamilyRole(t, db, "nasub_portal")
	e := &Suppliers{}
	e.Orm = db
	ctx := context.Background()

	seedFamilyUser(t, db, 301, "m", 1)
	seedFamilyProfile(t, db, 301, models.LevelMaster)
	seedFamilyUser(t, db, 302, "s", 301)
	seedFamilyProfile(t, db, 302, models.LevelSub)

	// 有子供应商的总代不可取消。
	if err := e.UnmakeSupplier(ctx, 301, 1, "admin"); err == nil {
		t.Fatal("master with subs must not be unmade")
	}
	// 无渠道无结账的子供应商可以取消。
	if err := e.UnmakeSupplier(ctx, 302, 1, "admin"); err != nil {
		t.Fatalf("unmake sub: %v", err)
	}
	var n int64
	db.Raw("SELECT COUNT(*) FROM nasub_portal_profile WHERE user_id = 302").Scan(&n)
	if n != 0 {
		t.Fatalf("profile rows = %d, want 0", n)
	}
	// 子供应商移除后总代可取消。
	if err := e.UnmakeSupplier(ctx, 301, 1, "admin"); err != nil {
		t.Fatalf("unmake master after subs gone: %v", err)
	}
}

func TestUpdateSupplierEditAndTierSwap(t *testing.T) {
	db := familyDB(t)
	seedFamilyRole(t, db, "nasub_portal")
	seedFamilyRole(t, db, "nasub_portal_master")
	e := &Suppliers{}
	e.Orm = db
	ctx := context.Background()

	id, err := e.CreateSupplier(ctx, dto.SupplierCreateReq{Username: "plain", Password: "secret", NickName: "普通供应商"}, 1, "admin")
	if err != nil {
		t.Fatalf("create supplier: %v", err)
	}

	// 昵称必填；密码空 = 不改。
	if err := e.UpdateSupplier(ctx, dto.SupplierUpdateReq{Id: id, NickName: "  "}, 1, "admin"); err == nil {
		t.Fatal("empty nickname must be rejected")
	}
	var before struct {
		NickName string
		RoleID   int
		Password string
	}
	if err := db.Raw("SELECT nick_name, role_id, password FROM sys_user WHERE user_id = ?", id).Scan(&before).Error; err != nil {
		t.Fatalf("read user: %v", err)
	}
	if err := e.UpdateSupplier(ctx, dto.SupplierUpdateReq{Id: id, NickName: "新昵称"}, 1, "admin"); err != nil {
		t.Fatalf("rename: %v", err)
	}
	var row struct {
		NickName string
		RoleID   int
		Password string
	}
	if err := db.Raw("SELECT nick_name, role_id, password FROM sys_user WHERE user_id = ?", id).Scan(&row).Error; err != nil {
		t.Fatalf("read user: %v", err)
	}
	if row.NickName != "新昵称" {
		t.Fatalf("nick = %q, want 新昵称", row.NickName)
	}
	// 空密码 = 不改：库里存的哈希原样不动。
	if row.Password != before.Password {
		t.Fatal("empty password must not touch the stored one")
	}
	if row.RoleID != before.RoleID {
		t.Fatal("rename must not touch the role")
	}

	// 升总代：角色换成 nasub_portal_master，档案 level 跟上；密码可同时重置。
	masterID := roleIDOf(t, db, "nasub_portal_master")
	if err := e.UpdateSupplier(ctx, dto.SupplierUpdateReq{Id: id, NickName: "新昵称", Password: "brand-new", Level: models.LevelMaster}, 1, "admin"); err != nil {
		t.Fatalf("promote: %v", err)
	}
	var up struct {
		RoleID   int
		Password string
		Level    int
	}
	db.Raw(`SELECT u.role_id, u.password, p.level FROM sys_user u JOIN nasub_portal_profile p ON p.user_id = u.user_id WHERE u.user_id = ?`, id).Scan(&up)
	if up.RoleID != masterID || up.Level != models.LevelMaster {
		t.Fatalf("promote = role %d level %d, want role %d level %d", up.RoleID, up.Level, masterID, models.LevelMaster)
	}
	if up.Password == "brand-new" || up.Password == "secret" {
		t.Fatal("password must be stored hashed")
	}

	// 降回供应商：名下还有子供应商时必须先移除。
	seedFamilyUser(t, db, 401, "sub-kid", id)
	seedFamilyProfile(t, db, 401, models.LevelSub)
	if err := e.UpdateSupplier(ctx, dto.SupplierUpdateReq{Id: id, NickName: "新昵称", Level: models.LevelSupplier}, 1, "admin"); err == nil {
		t.Fatal("demoting a master with subs must be rejected")
	}

	// 子供应商的类型不可改；昵称仍可改。
	if err := e.UpdateSupplier(ctx, dto.SupplierUpdateReq{Id: 401, NickName: "kid", Level: models.LevelMaster}, 1, "admin"); err == nil {
		t.Fatal("sub tier must not be editable")
	}
	if err := e.UpdateSupplier(ctx, dto.SupplierUpdateReq{Id: 401, NickName: "kid"}, 1, "admin"); err != nil {
		t.Fatalf("rename sub: %v", err)
	}
	var lvl int
	db.Raw("SELECT level FROM nasub_portal_profile WHERE user_id = 401").Scan(&lvl)
	if lvl != models.LevelSub {
		t.Fatalf("sub level = %d, want %d", lvl, models.LevelSub)
	}

	// 非供应商账号不可通过此入口改（那走 sys-user 管理）。
	seedFamilyUser(t, db, 402, "notsup", 1)
	if err := e.UpdateSupplier(ctx, dto.SupplierUpdateReq{Id: 402, NickName: "x"}, 1, "admin"); err == nil {
		t.Fatal("non-supplier must be rejected")
	}
}

func TestUpdateSubSupplierMasterGate(t *testing.T) {
	db := familyDB(t)
	seedFamilyRole(t, db, "nasub_portal")
	seedFamilyRole(t, db, "nasub_portal_master")
	seedFamilyRole(t, db, "nasub_portal_sub")
	e := &Suppliers{}
	e.Orm = db
	ctx := context.Background()

	// 总代 501 名下子供应商 502；另一供应商 503（非总代）与无归属账号 504。
	master, err := e.CreateSupplier(ctx, dto.SupplierCreateReq{Username: "mas2", Password: "secret", NickName: "总代二", Level: models.LevelMaster}, 1, "admin")
	if err != nil {
		t.Fatalf("create master: %v", err)
	}
	sub, err := e.CreateSubSupplier(ctx, int64(master), dto.SubCreateReq{Username: "kid2", Password: "secret", NickName: "娃二"}, "m2")
	if err != nil {
		t.Fatalf("create sub: %v", err)
	}
	stranger, err := e.CreateSupplier(ctx, dto.SupplierCreateReq{Username: "str2", Password: "secret", NickName: "旁人"}, 1, "admin")
	if err != nil {
		t.Fatalf("create stranger: %v", err)
	}
	var pwdBefore string
	db.Raw("SELECT password FROM sys_user WHERE user_id = ?", sub).Scan(&pwdBefore)

	// 非总代调用直接拒绝（服务内层级门，防角色漂移直调）。
	if err := e.UpdateSubSupplier(ctx, int64(stranger), dto.SubUpdateReq{Id: sub, NickName: "x"}, "str2"); err == nil {
		t.Fatal("plain supplier must be rejected")
	}
	// 总代改别人的子供应商：不存在或不归属。
	if err := e.UpdateSubSupplier(ctx, int64(master), dto.SubUpdateReq{Id: stranger, NickName: "x"}, "m2"); err == nil {
		t.Fatal("other's account must be rejected")
	}
	// 昵称必填。
	if err := e.UpdateSubSupplier(ctx, int64(master), dto.SubUpdateReq{Id: sub, NickName: " "}, "m2"); err == nil {
		t.Fatal("empty nickname must be rejected")
	}
	// 正常改名 + 重置密码。
	if err := e.UpdateSubSupplier(ctx, int64(master), dto.SubUpdateReq{Id: sub, NickName: "娃二改", Password: "brand-new"}, "m2"); err != nil {
		t.Fatalf("update sub: %v", err)
	}
	var row struct {
		NickName string
		Password string
	}
	db.Raw("SELECT nick_name, password FROM sys_user WHERE user_id = ?", sub).Scan(&row)
	if row.NickName != "娃二改" {
		t.Fatalf("nick = %q, want 娃二改", row.NickName)
	}
	if row.Password == pwdBefore || row.Password == "brand-new" {
		t.Fatal("password must be re-hashed and changed")
	}
	// 档案层级不可被动过。
	var lvl int
	db.Raw("SELECT level FROM nasub_portal_profile WHERE user_id = ?", sub).Scan(&lvl)
	if lvl != models.LevelSub {
		t.Fatalf("sub level = %d, want %d", lvl, models.LevelSub)
	}
}

func roleIDOf(t *testing.T, db *gorm.DB, key string) int {
	t.Helper()
	var id int
	if err := db.Raw("SELECT role_id FROM sys_role WHERE role_key = ?", key).Scan(&id).Error; err != nil {
		t.Fatalf("read role %s: %v", key, err)
	}
	return id
}
