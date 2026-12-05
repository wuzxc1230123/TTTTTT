package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 批次修改下线（「上号」页只留 测试/启停，批次不再改）：路由/处理/服务已从
// 代码摘除，本迁移回收 1803100000000 播下的修改面——
//   - sys_api 9584（nasubApiP2Base+72，apis.Channels.UpdateSupply，
//     PUT /nasub/supplies/:id）
//   - casbin_rule 的 PUT /api/v1/nasub/supplies/:id 授权（任何角色）
//
// 批次列表与启停（GET /nasub/supplies、POST /nasub/supplies/:id/status）保留。
// 历史审计里的 supply.update 记录保留（审计不回删）。幂等：DELETE 天然幂等。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1803800000000NasubSupplyUpdateOff)
}

func _1803800000000NasubSupplyUpdateOff(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("DELETE FROM sys_api WHERE id = ?", nasubApiP2Base+72).Error; err != nil {
			return err
		}
		if err := tx.Exec(
			"DELETE FROM casbin_rule WHERE ptype = 'p' AND v1 = ? AND v2 = 'PUT'",
			"/api/v1/nasub/supplies/:id").Error; err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
