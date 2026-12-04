package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 全量复刻：nasub_resync_job 任务台账 + 失联对账页的 JOIN 索引。API 与
// casbin 同批登记（POST/GET /nasub/channels/resync），授后台两角色——
// 与失联渠道页同一口径（admin 角色不在此授予，角色管理里配）。幂等：
// AutoMigrate 建表、HasIndex 守住索引、upsert + NOT EXISTS 守授权。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1802600000000NasubResync)
}

func _1802600000000NasubResync(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.AutoMigrate(&models.ResyncJob{}); err != nil {
			return err
		}
		// 失联对账查询的驱动索引：s.status <> c.want / 远端快照比较都从
		// supply→channel 的 join 走，(supply_id, deleted_at) 覆盖子表侧过滤。
		if !tx.Migrator().HasIndex("nasub_channel", "idx_nasub_channel_supply_del") {
			if err := tx.Exec("CREATE INDEX idx_nasub_channel_supply_del ON nasub_channel (supply_id, deleted_at)").Error; err != nil {
				return err
			}
		}

		apis := []adminmodels.SysApi{
			{Id: nasubApiP2Base + 52, Handle: "go-admin/app/nasub/apis.Channels.ResyncStart", Title: "触发全量复刻", Path: "/api/v1/nasub/channels/resync", Type: "SYS", Action: "POST"},
			{Id: nasubApiP2Base + 53, Handle: "go-admin/app/nasub/apis.Channels.ResyncStatus", Title: "全量复刻进度", Path: "/api/v1/nasub/channels/resync", Type: "SYS", Action: "GET"},
		}
		for _, a := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", a.Id, &a); err != nil {
				return err
			}
		}

		roleID := func(key string) int {
			var r adminmodels.SysRole
			if err := tx.Where("role_key = ?", key).First(&r).Error; err != nil {
				return 0
			}
			return r.RoleId
		}
		paths := []struct{ path, method string }{
			{"/api/v1/nasub/channels/resync", "POST"},
			{"/api/v1/nasub/channels/resync", "GET"},
		}
		for _, role := range []struct {
			key string
			id  int
		}{
			{roleNasubSuper, roleID(roleNasubSuper)}, {roleNasubAdmin, roleID(roleNasubAdmin)},
		} {
			if role.id == 0 {
				continue
			}
			for _, p := range paths {
				if err := tx.Exec(
					"INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) SELECT 'p', ?, ?, ?, '', '', '' WHERE NOT EXISTS (SELECT 1 FROM casbin_rule WHERE ptype='p' AND v0=? AND v1=? AND v2=?)",
					role.key, p.path, p.method, role.key, p.path, p.method).Error; err != nil {
					return err
				}
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
