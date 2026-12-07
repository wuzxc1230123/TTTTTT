package service

import (
	"context"
	"fmt"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/channels"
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
		&models.TypeModels{}, // 分组保存的范围校验（rejectDisabledModels）读停用名单，查无表按错误处理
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

// 取消供应商身份把工作台角色一并摘掉：只删档案会留下一个「能登录工作台、
// 能过上号白名单、却没有档案」的账号——它上出的号按管理员自带处理，永不出
// 账。角色置 0 与 1805000000000 下线角色时同一口径（等待重新分配）；账号
// 已改穿别的角色则不动，被拒的取消也不动。
func TestUnmakeSupplierClearsTheWorkspaceRole(t *testing.T) {
	db := familyDB(t)
	portal := seedFamilyRole(t, db, models.RoleKeyPortal)
	master := seedFamilyRole(t, db, models.RoleKeyPortalMaster)
	other := seedFamilyRole(t, db, "ops")
	e := &Suppliers{}
	e.Orm = db
	ctx := context.Background()
	roleOf := func(id int) int {
		t.Helper()
		var role int
		if err := db.Raw("SELECT role_id FROM sys_user WHERE user_id = ?", id).Scan(&role).Error; err != nil {
			t.Fatalf("read role of %d: %v", id, err)
		}
		return role
	}
	wear := func(id, role int) {
		t.Helper()
		if err := db.Exec("UPDATE sys_user SET role_id = ? WHERE user_id = ?", role, id).Error; err != nil {
			t.Fatalf("dress user %d in role %d: %v", id, role, err)
		}
	}

	for i, role := range []int{portal, master} {
		id := 401 + i
		seedFamilyUser(t, db, id, fmt.Sprintf("s%d", id), 1)
		wear(id, role)
		seedFamilyProfile(t, db, id, models.LevelSupplier)
		if err := e.UnmakeSupplier(ctx, id, 1, "admin"); err != nil {
			t.Fatalf("unmake %d: %v", id, err)
		}
		if got := roleOf(id); got != 0 {
			t.Errorf("user %d keeps role_id %d after unmake; want 0 (no workspace left to sign into)", id, got)
		}
	}

	// 改穿了工作台之外的角色：那不是工作台的角色，留着
	seedFamilyUser(t, db, 403, "ops", 1)
	wear(403, other)
	seedFamilyProfile(t, db, 403, models.LevelSupplier)
	if err := e.UnmakeSupplier(ctx, 403, 1, "admin"); err != nil {
		t.Fatalf("unmake a non-workspace account: %v", err)
	}
	if got := roleOf(403); got != other {
		t.Errorf("a non-workspace role was changed to %d; want it kept (%d)", got, other)
	}

	// 被拒的取消（名下还有渠道）：档案与角色都不动
	seedFamilyUser(t, db, 404, "busy", 1)
	wear(404, portal)
	seedFamilyProfile(t, db, 404, models.LevelSupplier)
	seedFamilyChannel(t, db, 9001, 404, 1)
	if err := e.UnmakeSupplier(ctx, 404, 1, "admin"); err == nil {
		t.Fatal("an account with channels must not be unmade")
	}
	if got := roleOf(404); got != portal {
		t.Errorf("a refused unmake changed the role to %d; want it kept (%d)", got, portal)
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

// 子供应商的登记结账/结账记录：入口在子行，账落在总代——从子行勾选的账单
// 结清后流水记在其总代名下（家族同一本账，勾选按家族校验），冲销的归属
// 跟同一口径；子行打开的结账记录读的也是总代的流水。创建链之外的调用者
// 依旧进不来。
func TestSettlementFromSubRowLandsOnTheMaster(t *testing.T) {
	db := familyDB(t)
	e := &Suppliers{}
	e.Orm = db
	ctx := context.Background()

	seedFamilyUser(t, db, 601, "master", 1)
	seedFamilyProfile(t, db, 601, models.LevelMaster)
	seedFamilyUser(t, db, 602, "sub", 601)
	seedFamilyProfile(t, db, 602, models.LevelSub)
	seedFamilyUser(t, db, 610, "stranger", 1)
	seedFamilyProfile(t, db, 610, models.LevelSupplier)

	bill := models.SettleBill{OwnerUserId: 602, SupplyId: 7, BillDate: "2026-12-04",
		Status: models.BillUnsettled, FaceUsd: 10, PayableUsd: 8}
	if err := db.Create(&bill).Error; err != nil {
		t.Fatalf("seed bill: %v", err)
	}

	admin := channels.Caller{UserID: 1, AllData: true, Supplier: true}
	// 从子行登记（勾该子自己名下的账单）：流水记在其总代 601 名下，
	// 消耗/面额由服务端从账单冻结值算出。
	if err := e.RecordSettlement(ctx, admin, dto.SettlementReq{
		Id: 602, BillIds: []int{int(bill.Id)}, AmountUsd: 8, ExchangeRate: 6.7, Note: "子行代结",
	}, 1, "admin"); err != nil {
		t.Fatalf("settle from sub row: %v", err)
	}
	var row struct {
		Id        int
		UserId    int
		UsedUsd   float64
		SettleUsd float64
	}
	if err := db.Model(&models.Settlement{}).Select("id, user_id, face_usd AS used_usd, settle_usd").
		Order("id DESC").Limit(1).Scan(&row).Error; err != nil {
		t.Fatalf("read settlement: %v", err)
	}
	if row.UserId != 601 || row.UsedUsd != 10 || row.SettleUsd != 8 {
		t.Fatalf("settlement = user %d used %.2f settle %.2f, want user 601 used 10 settle 8",
			row.UserId, row.UsedUsd, row.SettleUsd)
	}
	var bstat struct {
		Status       int
		SettlementId int
	}
	if err := db.Model(&models.SettleBill{}).Select("status, settlement_id").
		Where("id = ?", bill.Id).Scan(&bstat).Error; err != nil {
		t.Fatalf("read bill: %v", err)
	}
	if bstat.Status != models.BillSettled || bstat.SettlementId != row.Id {
		t.Fatalf("bill = status %d settlement %d, want settled under %d", bstat.Status, bstat.SettlementId, row.Id)
	}

	// 子行打开的结账记录读的是总代的流水：两个入口看到同一行，合计一致。
	listSub := func(caller channels.Caller, who, wantSum float64) []dto.SettlementRow {
		t.Helper()
		var rows []dto.SettlementRow
		var count int64
		sum, err := e.ListSettlements(ctx, caller, int(who), dto.SettlementsGetPageReq{}, &rows, &count)
		if err != nil {
			t.Fatalf("list settlements for %v: %v", who, err)
		}
		if count != int64(len(rows)) {
			t.Fatalf("count = %d for %d rows", count, len(rows))
		}
		if sum != wantSum {
			t.Fatalf("sumUsd = %.2f, want %.2f", sum, wantSum)
		}
		return rows
	}
	for _, who := range []float64{601, 602} {
		rows := listSub(admin, who, 8)
		if len(rows) != 1 || rows[0].Id != row.Id {
			t.Fatalf("payments of %v = %+v, want the master's row %d", who, rows, row.Id)
		}
	}

	// 冲销从子行发起同样落到总代名下，且归属校验认的是总代的账。
	if err := e.RecordSettlement(ctx, admin, dto.SettlementReq{
		Id: 602, ReversesId: row.Id, AmountUsd: -3, Note: "冲一部分",
	}, 1, "admin"); err != nil {
		t.Fatalf("reverse from sub row: %v", err)
	}
	var revUserId int
	if err := db.Model(&models.Settlement{}).Select("user_id").Order("id DESC").Limit(1).Scan(&revUserId).Error; err != nil {
		t.Fatalf("read reversal: %v", err)
	}
	if revUserId != 601 {
		t.Fatalf("reversal user = %d, want 601", revUserId)
	}
	// 剩余可冲 5：再冲 6 必须拒。
	if err := e.RecordSettlement(ctx, admin, dto.SettlementReq{
		Id: 602, ReversesId: row.Id, AmountUsd: -6,
	}, 1, "admin"); err == nil {
		t.Fatal("over-reversal must be rejected")
	}

	// 创建链之外看不见也动不了：旁人供应商对子行的登记与记录同话术拒绝。
	if err := e.RecordSettlement(ctx, channels.Caller{UserID: 610, Supplier: true}, dto.SettlementReq{
		Id: 602, AmountUsd: 1,
	}, 610, "stranger"); err == nil {
		t.Fatal("stranger settling the sub must be rejected")
	}
	if _, err := e.ListSettlements(ctx, channels.Caller{UserID: 610, Supplier: true}, 602, dto.SettlementsGetPageReq{}, &[]dto.SettlementRow{}, new(int64)); err == nil {
		t.Fatal("stranger reading the sub's payments must be rejected")
	}
	// 子的创建人（总代自己）可以从子行登记与查看。
	if err := e.RecordSettlement(ctx, channels.Caller{UserID: 601, Supplier: true}, dto.SettlementReq{
		Id: 602, AmountUsd: 1, Note: "总代手工小额",
	}, 601, "master"); err != nil {
		t.Fatalf("master settling from the sub row: %v", err)
	}
	_ = listSub(channels.Caller{UserID: 601, Supplier: true}, 602, 6) // 8 - 3 冲销 + 1 手工
}

// The admin list's 名下渠道 is a family rollup: a master agent's row counts
// its sub-suppliers' live batches on top of its own, whether or not the
// sub-supplier is on the page; the sub-supplier's row and a plain supplier's
// row count their own only.
func TestSupplierListRollsTheFamilyIntoTheMasterRow(t *testing.T) {
	db := familyDB(t)
	seedFamilyUser(t, db, 201, "master", 1)
	seedFamilyProfile(t, db, 201, models.LevelMaster)
	seedFamilyUser(t, db, 202, "sub", 201)
	seedFamilyProfile(t, db, 202, models.LevelSub)
	seedFamilyUser(t, db, 210, "plain", 1)
	seedFamilyProfile(t, db, 210, models.LevelSupplier)
	batch := func(id, owner int) {
		t.Helper()
		if err := db.Create(&models.Supply{Id: id, OwnerUserId: owner, Label: fmt.Sprintf("b%d", id)}).Error; err != nil {
			t.Fatalf("seed supply %d: %v", id, err)
		}
	}
	batch(1, 201)
	batch(2, 202)
	batch(3, 202)
	batch(4, 210)
	batch(5, 202) // soft-deleted below: off the books on every row
	if err := db.Delete(&models.Supply{}, 5).Error; err != nil {
		t.Fatalf("soft delete supply 5: %v", err)
	}

	e := &Suppliers{}
	e.Orm = db
	list := func(c channels.Caller) []dto.SupplierView {
		t.Helper()
		var rows []dto.SupplierView
		var count int64
		if err := e.List(context.Background(), c, dto.SuppliersGetPageReq{}, &rows, &count); err != nil {
			t.Fatalf("list: %v", err)
		}
		if count != int64(len(rows)) {
			t.Fatalf("count = %d for %d rows", count, len(rows))
		}
		return rows
	}
	want := map[int]int64{201: 3, 202: 2, 210: 1}
	rows := list(channels.Caller{UserID: 1, AllData: true})
	if len(rows) != len(want) {
		t.Fatalf("all-data list has %d rows, want %d", len(rows), len(want))
	}
	for _, r := range rows {
		if r.Channels != want[r.UserId] {
			t.Errorf("user %d 名下渠道 = %d, want %d", r.UserId, r.Channels, want[r.UserId])
		}
	}
	// A scoped admin's page holds only the accounts they created: the master
	// is on it, the sub-supplier is not — the rollup still has to reach it.
	rows = list(channels.Caller{UserID: 1})
	if len(rows) != 2 || rows[0].UserId != 201 || rows[0].Channels != 3 || rows[1].UserId != 210 || rows[1].Channels != 1 {
		t.Fatalf("scoped list = %+v, want master(3) and plain(1) only", rows)
	}
}
