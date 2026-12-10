package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 工作台「结算记录」的账单明细弹窗有两层：逐模型明细（items）与用量下钻
// （usages：该账单日「站点 × 渠道 × 模型」的消耗构成）。1848000000000 播
// 种时只授了前两层（清单 + items），usages 的 casbin 策略行漏播——供应商
// 打开明细弹窗、展开某模型行即被 AuthCheckRole 拒（「没有接口访问权限」），
// 而接口本身（sys_api 9675，PortalBillUsages）早就在、服务端也写死只认调
// 用者自己的账单。本迁移补上「供应商」× usages 的 GET 策略行：对账透明是
// 明细弹窗的本意（钱怎么算出来的要能核对）。
//
// 子供应商不补——1872000000000 已把子代理从结算记录页退役（整页摘除）。
//
// 幂等：NOT EXISTS 播策略；角色未播种（迁移链未跑全）时零行通过。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1873000000000NasubPortalSettlementsUsagesGrant)
}

// nasubPortalSettlementsUsagesPath 是用量下钻端点（sys_api 9675）。
const nasubPortalSettlementsUsagesPath = "/api/v1/nasub/portal/settlements/:id/usages"

func _1873000000000NasubPortalSettlementsUsagesGrant(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var roles []adminmodels.SysRole
		if err := tx.Where("role_key = ?", models.RoleKeyPortal).Find(&roles).Error; err != nil {
			return err
		}
		if len(roles) == 0 {
			return nil // 角色未播种：迁移链未跑全，策略行由角色页后补
		}
		if err := tx.Exec(
			"INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) SELECT 'p', ?, ?, 'GET', '', '', '' WHERE NOT EXISTS (SELECT 1 FROM casbin_rule WHERE ptype='p' AND v0=? AND v1=? AND v2='GET')",
			models.RoleKeyPortal, nasubPortalSettlementsUsagesPath, models.RoleKeyPortal, nasubPortalSettlementsUsagesPath).Error; err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
