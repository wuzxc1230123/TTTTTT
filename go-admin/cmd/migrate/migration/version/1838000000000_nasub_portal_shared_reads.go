package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 工作台账号登录落点的共用读面补 casbin 策略行，两处一次做全：
//
//  1. GET /api/v1/nasub/board——控制台（/dashboard）是登录落点，供应商登录
//     即落在这（board.go：管理员与工作台账号都看）；1815000000000 只登记了
//     sys_api 9615，当时工作台角色还不在库里，策略行无人可授——1827000000000
//     重新播种「供应商」后没人回头补，工作台账号进首页即 403「对不起，您
//     没有该接口访问权限，请联系管理员」；
//  2. GET /api/v1/nasub/broadcasts/active——播报每日弹窗挂在 layout 上，
//     任何登录账号挂载即拉；1809000000000 写明「active GET 无需 casbin 行」
//     的前提（门户工作台角色已随清场退场）被 1827000000000 打破，同样 403。
//
// 两个端点的 sys_api 登记早就在（9595/9615），这里只补策略：口径与
// 1832000000000 相同——工作台路由不在 CasbinExclude，AuthCheckRole 对非
// admin 账号按显式策略行放行。
//
// 幂等：NOT EXISTS 播策略；角色未播种（迁移链未跑全）时零行通过，角色
// 管理页可后补。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1838000000000NasubPortalSharedReads)
}

// nasubPortalSharedReads 是工作台账号登录落点即调的共用读端点：控制台数据
// 看板与生效播报。工作台角色靠这些显式策略行过 AuthCheckRole。
var nasubPortalSharedReads = []struct{ Path, Method string }{
	{Path: "/api/v1/nasub/board", Method: "GET"},
	{Path: "/api/v1/nasub/broadcasts/active", Method: "GET"},
}

func _1838000000000NasubPortalSharedReads(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var roles []adminmodels.SysRole
		if err := tx.Where("role_key IN ?", []string{models.RoleKeyPortal, models.RoleKeyPortalSub}).
			Find(&roles).Error; err != nil {
			return err
		}
		for _, role := range roles {
			for _, r := range nasubPortalSharedReads {
				if err := tx.Exec(
					"INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) SELECT 'p', ?, ?, ?, '', '', '' WHERE NOT EXISTS (SELECT 1 FROM casbin_rule WHERE ptype='p' AND v0=? AND v1=? AND v2=?)",
					role.RoleKey, r.Path, r.Method, role.RoleKey, r.Path, r.Method).Error; err != nil {
					return err
				}
			}
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
