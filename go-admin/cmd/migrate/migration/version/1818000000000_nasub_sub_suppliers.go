package version

import (
	"runtime"
	"strconv"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 子账号面改张子供应商（页面还是 9564、路由还是 sub-accounts，改的是口径
// 与名字），四件事一次做全：
//
//  1. 默认角色播种：sys_role「子供应商」（role_key = nasub_portal_sub，域里
//     子供应商的既有键）——创建不再挑角色，清单只查挂这个角色的账号；
//  2. 页面 9564 沿用 1817000000000 的行，此处只读不改——同一号位二次播种
//     是互相覆盖（menu-id-collision 红线），而 9564 整段在 1819000000000
//     改名时删旧建新退场，这里就算改名也从未到达终态；
//  3. sys_api 9616-9618 标题随口径改子供应商，9619 登记新编辑端点
//     （PUT /:id，昵称与密码，9619 同在 1809000000000 的清场删除清单里）；
//  4. 按钮位 9567「编辑」（9565/9566 之后的空位，Paths 接在页面行后）+
//     授权 admin。
//
// 幂等：NOT EXISTS 播角色、upsert、NOT EXISTS 授权。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1818000000000NasubSubSuppliers)
}

const (
	nasubSubEditBtn = 9567 // 子供应商「编辑」按钮位
	nasubSubEditApi = 9619 // sys_api 编辑端点 id
)

func _1818000000000NasubSubSuppliers(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// ---- 1. 默认角色：子供应商（键 = nasub_portal_sub，有则不动）----
		var n int64
		if err := tx.Model(&adminmodels.SysRole{}).
			Where("role_key = ?", models.RoleKeyPortalSub).Count(&n).Error; err != nil {
			return err
		}
		if n == 0 {
			role := adminmodels.SysRole{
				RoleName: "子供应商", Status: "2", RoleKey: models.RoleKeyPortalSub,
				RoleSort: 9, Remark: "子供应商默认角色：子供应商管理页创建的账号固定挂它",
			}
			if err := tx.Create(&role).Error; err != nil {
				return err
			}
		}

		// ---- 2. 页面 9564：只读 1817 播下的行，拿 Paths 给新按钮位续段 ----
		var page adminmodels.SysMenu
		if err := tx.Where("menu_id = ?", nasubSubMenu).First(&page).Error; err != nil {
			return err // 页面由 1817000000000 播种；缺行说明迁移链断裂
		}

		// ---- 3. sys_api：三个旧端点标题随口径，编辑端点新登记 ----
		apis := []adminmodels.SysApi{
			{Id: nasubSubApiBase, Handle: "go-admin/app/nasub/apis.SubAccounts.List", Title: "子供应商清单", Path: "/api/v1/nasub/sub-accounts", Type: "SYS", Action: "GET"},
			{Id: nasubSubApiBase + 1, Handle: "go-admin/app/nasub/apis.SubAccounts.Create", Title: "创建子供应商", Path: "/api/v1/nasub/sub-accounts", Type: "SYS", Action: "POST"},
			{Id: nasubSubApiBase + 2, Handle: "go-admin/app/nasub/apis.SubAccounts.Status", Title: "子供应商启停", Path: "/api/v1/nasub/sub-accounts/:id/status", Type: "SYS", Action: "POST"},
			{Id: nasubSubEditApi, Handle: "go-admin/app/nasub/apis.SubAccounts.Update", Title: "编辑子供应商", Path: "/api/v1/nasub/sub-accounts/:id", Type: "SYS", Action: "PUT"},
		}
		for i := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", apis[i].Id, &apis[i]); err != nil {
				return err
			}
		}

		// ---- 4. 「编辑」按钮位 + 授权 admin（admin 账号豁免 Enforce）----
		edit := adminmodels.SysMenu{MenuId: nasubSubEditBtn, MenuName: "NaSubSubAccountsEdit",
			Title: "编辑", MenuType: "F", ParentId: nasubSubMenu, Permission: "nasub:subaccounts:edit",
			Sort: 3, Visible: "0", IsFrame: "1"}
		edit.Paths = page.Paths + "/" + strconv.Itoa(edit.MenuId)
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", edit.MenuId, &edit); err != nil {
			return err
		}
		var admin adminmodels.SysRole
		if err := tx.Where("role_key = ?", "admin").First(&admin).Error; err != nil {
			return err // 基础种子必然建 admin 角色；缺角色说明库未初始化
		}
		for _, id := range []int{page.MenuId, edit.MenuId} {
			if err := tx.Exec(
				"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
				admin.RoleId, id, admin.RoleId, id).Error; err != nil {
				return err
			}
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
