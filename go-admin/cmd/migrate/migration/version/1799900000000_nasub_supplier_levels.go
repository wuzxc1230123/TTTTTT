package version

import (
	"errors"
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 供应商三级（供应商/总代/子供应商）的种子，四件事：
// 1) nasub_portal_profile 加 level 列（存量行落默认 1=供应商；父子链复用
//    sys_user.create_by，不加冗余父列——所有权链的那一列兼任家族链）；
	// 2) 建 nasub_portal_master（总供应商）角色：菜单拿工作台 9600 子树的
	//    全部（动态 INSERT SELECT，对历史/未来新增菜单免疫），casbin 从
	//    nasub_portal 复制全部策略再追加子供应商两条——两角色同基线，总
	//    供应商只多「子供应商管理」；
// 3) 工作台菜单 9620「子供应商管理」+ 按钮位 9621（nasub:subs:manage），
//    只授给总代角色：普通供应商/子供应商按角色下发菜单，天然看不到；
// 4) sys_api 9570/9571 登记 GET/POST /api/v1/nasub/portal/subs。
//
// 幂等：AutoMigrate 补列、角色/菜单/接口 upsert、授权与策略 NOT EXISTS。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1799900000000NasubSupplierLevels)
}

const (
	roleNasubPortalMaster = "nasub_portal_master" // 总供应商
	nasubSubsMenu         = 9620                  // 子供应商管理（9612 之后）
	nasubSubsMenuButton   = 9621                  // 创建子供应商按钮位
	nasubSubsApiBase      = 9570                  // sys_api id 段（9568 之后）
)

func _1799900000000NasubSupplierLevels(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// 1) level 列
		if err := tx.AutoMigrate(&models.PortalProfile{}); err != nil {
			return err
		}

		// 2) 总代角色（存在即沿用）
		var role adminmodels.SysRole
		err := tx.Where("role_key = ?", roleNasubPortalMaster).First(&role).Error
		if err != nil {
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			role = adminmodels.SysRole{RoleName: "总供应商", RoleKey: roleNasubPortalMaster,
				DataScope: "5", Status: "2", RoleSort: 3,
				Remark: "nasub 初始模板：总供应商（可发展子供应商，家族归结结算）"}
			if err := tx.Create(&role).Error; err != nil {
				return err
			}
		}

		// 3) 菜单：页 + 按钮位
		page := adminmodels.SysMenu{MenuId: nasubSubsMenu, MenuName: "NaSubPortalSubs", Title: "子供应商管理",
			Icon: "peoples", Path: "/portal/subs", Component: "/nasub/portal/subs/index",
			Sort: 3, Visible: "0", IsFrame: "1"}
		page.ParentId, page.MenuType, page.Paths = 9600, "C", "/0/9600/9620"
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", page.MenuId, &page); err != nil {
			return err
		}
		button := adminmodels.SysMenu{MenuId: nasubSubsMenuButton, MenuName: "NaSubPortalSubsManage", Title: "创建子供应商",
			MenuType: "F", ParentId: nasubSubsMenu, Permission: "nasub:subs:manage", Sort: 1,
			Visible: "0", IsFrame: "1", Paths: "/0/9600/9620/9621"}
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", button.MenuId, &button); err != nil {
			return err
		}

		// 4) sys_api 登记
		type seedApi struct {
			id                  int
			handle, title, path string
			method              string
		}
		apis := []seedApi{
			{nasubSubsApiBase, "go-admin/app/nasub/apis.Suppliers.ListSubSuppliers", "子供应商列表", "/api/v1/nasub/portal/subs", "GET"},
			{nasubSubsApiBase + 1, "go-admin/app/nasub/apis.Suppliers.CreateSubSupplier", "创建子供应商", "/api/v1/nasub/portal/subs", "POST"},
		}
		for _, a := range apis {
			row := adminmodels.SysApi{Id: a.id, Handle: a.handle, Title: a.title, Path: a.path, Type: "SYS", Action: a.method}
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", a.id, &row); err != nil {
				return err
			}
		}

		// 5) 授权：总代角色拿子供应商页位 + 工作台 9600 子树全部菜单
		for _, menuId := range []int{nasubSubsMenu, nasubSubsMenuButton} {
			if err := tx.Exec(
				"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
				role.RoleId, menuId, role.RoleId, menuId).Error; err != nil {
				return err
			}
		}
		// 括号不可省：a OR b AND c 会先算 AND。
		if err := tx.Exec(
			"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, menu_id FROM sys_menu "+
				"WHERE (menu_id = 9600 OR paths LIKE '/0/9600/%') "+
				"AND NOT EXISTS (SELECT 1 FROM sys_role_menu rm WHERE rm.role_id = ? AND rm.menu_id = sys_menu.menu_id)",
			role.RoleId, role.RoleId).Error; err != nil {
			return err
		}

		// 6) casbin：复制 nasub_portal 的全部策略为总代基线，再补两条子供应商接口
		if err := tx.Exec(
			"INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) "+
				"SELECT 'p', ?, v1, v2, v3, v4, v5 FROM casbin_rule "+
				"WHERE ptype = 'p' AND v0 = ? "+
				"AND NOT EXISTS (SELECT 1 FROM casbin_rule c2 WHERE c2.ptype = 'p' AND c2.v0 = ? AND c2.v1 = casbin_rule.v1 AND c2.v2 = casbin_rule.v2)",
			roleNasubPortalMaster, roleNasubPortal, roleNasubPortalMaster).Error; err != nil {
			return err
		}
		for _, a := range apis {
			if err := tx.Exec(
				"INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) SELECT 'p', ?, ?, ?, '', '', '' WHERE NOT EXISTS (SELECT 1 FROM casbin_rule WHERE ptype='p' AND v0=? AND v1=? AND v2=?)",
				roleNasubPortalMaster, a.path, a.method, roleNasubPortalMaster, a.path, a.method).Error; err != nil {
				return err
			}
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
