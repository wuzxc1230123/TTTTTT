package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 停用分组/模板的影响面预览与级联停用（决策点 D1 的 C 方案）的两条接口。
// 停用本身只挡新上号、不动存量渠道；这两条把「会牵动多少在跑渠道」摆出来，
// 并在管理员确认后把仍在跑的渠道级联停用（意图先行，worker 收敛）。
//
//  1. sys_api 9598/9599——nasub 段（9500-9599）的最后两个空号。分组与模板
//     共用一对路径，:kind 路径参数区分对象（group / template）：
//     GET /nasub/disable-impact/:kind/:id（预览，只读）与
//     POST /nasub/disable-cascade/:kind/:id（确认后的级联停用）；
//  2. casbin 策略：已经能启停分组/模板的角色（持有 PUT …/channel-groups/
//     :id/status 或 PUT …/templates/:id/status）同步获得这两条——级联停用
//     是「停用」的确认环节，不是另立的一项权限，预览一并放行。admin 账号
//     豁免 Enforce（1800700000000 起的口径），不写策略行。
//
// 幂等：接口 upsert、策略 NOT EXISTS。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1807800000000NasubDisableCascade)
}

const (
	nasubDisableApiBase     = 9598 // sys_api 段（supplier_status 的 9597 之后）
	nasubDisableImpactPath  = "/api/v1/nasub/disable-impact/:kind/:id"
	nasubDisableCascadePath = "/api/v1/nasub/disable-cascade/:kind/:id"
)

func _1807800000000NasubDisableCascade(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		apis := []adminmodels.SysApi{
			{Id: nasubDisableApiBase, Handle: "go-admin/app/nasub/apis.Disable.Impact",
				Title: "停用影响面预览", Path: nasubDisableImpactPath, Type: "SYS", Action: "GET"},
			{Id: nasubDisableApiBase + 1, Handle: "go-admin/app/nasub/apis.Disable.Cascade",
				Title: "停用后级联停用渠道", Path: nasubDisableCascadePath, Type: "SYS", Action: "POST"},
		}
		for i := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", apis[i].Id, &apis[i]); err != nil {
				return err
			}
		}
		grants := []struct{ held, path, method string }{
			{"/api/v1/nasub/channel-groups/:id/status", nasubDisableImpactPath, "GET"},
			{"/api/v1/nasub/channel-groups/:id/status", nasubDisableCascadePath, "POST"},
			{"/api/v1/nasub/templates/:id/status", nasubDisableImpactPath, "GET"},
			{"/api/v1/nasub/templates/:id/status", nasubDisableCascadePath, "POST"},
		}
		for _, g := range grants {
			if err := tx.Exec(`INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5)
				SELECT 'p', r.v0, ?, ?, '', '', '' FROM casbin_rule r
				WHERE r.ptype = 'p' AND r.v1 = ? AND r.v2 = 'PUT'
				  AND NOT EXISTS (SELECT 1 FROM casbin_rule x
				    WHERE x.ptype = 'p' AND x.v0 = r.v0 AND x.v1 = ? AND x.v2 = ?)`,
				g.path, g.method, g.held, g.path, g.method).Error; err != nil {
				return err
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
