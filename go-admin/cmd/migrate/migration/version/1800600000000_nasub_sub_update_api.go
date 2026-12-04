package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 总代工作台子供应商页补「修改」操作（改名/重置密码，仅名下 level=3）：
// 接口 PUT /api/v1/nasub/portal/subs/:id（sys_api 9578）与总代角色的
// casbin 策略。前端按钮沿用本页已有的 nasub:subs:manage 按钮位，不另设；
// 子供应商角色与普通供应商角色按设计不授。
//
// 幂等：接口 upsert、策略 NOT EXISTS。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1800600000000NasubSubUpdateApi)
}

// nasubSubUpdateApiId 紧跟用户修改段（9577）之后的空位。
const (
	nasubSubUpdateApiId  = 9578
	nasubSubUpdatePath   = "/api/v1/nasub/portal/subs/:id"
	nasubSubUpdateMethod = "PUT"
)

func _1800600000000NasubSubUpdateApi(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		api := adminmodels.SysApi{Id: nasubSubUpdateApiId,
			Handle: "go-admin/app/nasub/apis.Suppliers.UpdateSubSupplier", Title: "修改子供应商",
			Path: nasubSubUpdatePath, Type: "SYS", Action: nasubSubUpdateMethod}
		if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", api.Id, &api); err != nil {
			return err
		}
		key := roleNasubPortalMaster
		if err := tx.Exec(
			"INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) SELECT 'p', ?, ?, ?, '', '', '' WHERE NOT EXISTS (SELECT 1 FROM casbin_rule WHERE ptype='p' AND v0=? AND v1=? AND v2=?)",
			key, nasubSubUpdatePath, nasubSubUpdateMethod, key, nasubSubUpdatePath, nasubSubUpdateMethod).Error; err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
