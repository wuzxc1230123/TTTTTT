package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 特殊折扣申请与「渠道分组」挂钩（原按渠道类型）：nasub_rate_apply 换键
// channel_type → channel_group_id（存量行按「该类型最早创建的启用分组」
// 回填，无启用分组落 0——0 组语义 = 未分组，折扣面价 1），随后删
// channel_type。生效价 = 通过的 (owner, 分组) 申请 > 总代家族申请 > 分组
// 折扣 > 1（EffectiveRates 同步改）。工作台折扣信息接口由「启用渠道类型
// 一行一条」改为「名下渠道绑定的启用分组一行一条」：sys_api 9576 换
// Handle/标题/路径（/templates → /groups），casbin 旧路径策略删除、新路径
// 按角色补齐（nasub_portal / nasub_portal_master）。
//
// 幂等：AutoMigrate 建表补列、HasColumn 守卫删列与回填、接口 upsert、
// 策略删旧补新（NOT EXISTS）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1802000000000NasubRateApplyGroup)
}

func _1802000000000NasubRateApplyGroup(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// 1) 申请表补 channel_group_id 列（模型带 index 标签）
		if err := tx.AutoMigrate(&models.RateApply{}); err != nil {
			return err
		}

		// 2) 申请换键：按「该类型最早的启用分组」回填后删 channel_type
		//（老库才有该列；回填口径与展示/计价的未分组兜底一致——找不到
		// 启用分组落 0，折扣面价 1）。
		if tx.Migrator().HasColumn(&models.RateApply{}, "channel_type") {
			if err := tx.Exec(`UPDATE nasub_rate_apply SET channel_group_id = COALESCE(
					(SELECT g.id FROM nasub_channel_group g
						WHERE g.channel_type = nasub_rate_apply.channel_type AND g.deleted_at = 0 AND g.enabled = 1
						ORDER BY g.id LIMIT 1), 0)
				WHERE channel_group_id = 0`).Error; err != nil {
				return err
			}
			if err := tx.Migrator().DropColumn(&models.RateApply{}, "channel_type"); err != nil {
				return err
			}
		}

		// 3) 工作台折扣信息接口换 Handle/标题/路径（9576 原地 upsert）
		api := adminmodels.SysApi{Id: nasubRateTemplatesApiId,
			Handle: "go-admin/app/nasub/apis.RateApplies.ListOwnRateGroups",
			Title:  "启用分组的折扣信息", Path: "/api/v1/nasub/portal/rate-applies/groups",
			Type: "SYS", Action: "GET"}
		if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", api.Id, &api); err != nil {
			return err
		}

		// 4) casbin：旧 /templates 路径策略删除，新 /groups 路径按角色补齐
		const oldPath = "/api/v1/nasub/portal/rate-applies/templates"
		if err := tx.Exec(`DELETE FROM casbin_rule WHERE ptype = 'p' AND v1 = ?`, oldPath).Error; err != nil {
			return err
		}
		for _, key := range []string{roleNasubPortal, roleNasubPortalMaster} {
			if err := tx.Exec(
				"INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) SELECT 'p', ?, ?, ?, '', '', '' WHERE NOT EXISTS (SELECT 1 FROM casbin_rule WHERE ptype='p' AND v0=? AND v1=? AND v2=?)",
				key, api.Path, api.Action, key, api.Path, api.Action).Error; err != nil {
				return err
			}
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
