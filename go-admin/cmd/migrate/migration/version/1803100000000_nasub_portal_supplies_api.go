package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 工作台「我的渠道」（/nasub/portal/channels）改主表视图，与后台「上号」页
// 同款（SuppliesPanel）：补齐接口白名单——
//   - GET /nasub/supplies（批次列表）与 POST /nasub/supplies/:id/status（批次
//     启停）此前只授后台两角色（1802400000000），工作台三角色一律 403；
//   - PUT /nasub/supplies/:id（批次修改，改主表 + 重跑匹配 + 子表三态同步）
//     此前从未登记 sys_api，只有平台 admin 账号经 Casbin 豁免用得上，
//     这里一并登记。后台可见面走 admin 的 sys_role_menu 固化口径
//     （1800700000000），不再单独授后台角色模板。
//
// 可见范围仍由服务端 Caller.Scope 划定（供应商=自己/家族，越界拒绝），授
// 白名单不放大数据面。幂等：upsert + NOT EXISTS。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1803100000000NasubPortalSuppliesApi)
}

func _1803100000000NasubPortalSuppliesApi(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		apis := []adminmodels.SysApi{
			{Id: nasubApiP2Base + 72, Handle: "go-admin/app/nasub/apis.Channels.UpdateSupply", Title: "批次修改", Path: "/api/v1/nasub/supplies/:id", Type: "SYS", Action: "PUT"},
		}
		for _, a := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", a.Id, &a); err != nil {
				return err
			}
		}

		paths := map[string]string{
			"/api/v1/nasub/supplies":            "GET",
			"/api/v1/nasub/supplies/:id/status": "POST",
			"/api/v1/nasub/supplies/:id":        "PUT",
		}
		for _, key := range []string{
			roleNasubPortal, roleNasubPortalMaster, roleNasubPortalSub,
		} {
			for k, method := range paths {
				if err := tx.Exec(
					"INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) SELECT 'p', ?, ?, ?, '', '', '' WHERE NOT EXISTS (SELECT 1 FROM casbin_rule WHERE ptype='p' AND v0=? AND v1=? AND v2=?)",
					key, k, method, key, k, method).Error; err != nil {
					return err
				}
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
