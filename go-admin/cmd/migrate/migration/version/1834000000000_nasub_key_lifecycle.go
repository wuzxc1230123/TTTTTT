package version

import (
	"fmt"
	"runtime"
	"strings"
	"time"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 密钥生命周期与状态对账上线（停用/启用、换钥、撤下、配置重推、渠道测
// 试、站点现状快照），三件事：
//
//  1. AutoMigrate 带出全部新列（渠道子表的生命周期脏标记与站点现状快照、
//     密钥行的换钥时间、站点的出口代理与配额单位、请求日志主键收编
//     created_at）；
//  2. sys_api 9640-9644 登记（status/content/offline/repush/channel-test
//     五个生命周期端点——9636-9639 已被上传与查询取走）；
//  3. casbin_rule 播种：五端点给「供应商」「子供应商」两角色（工作台路
//     由不在豁免表，非 admin 全靠显式策略行放行）。
//
// 请求日志的分区：MySQL 上把明细表转成按天 RANGE 分区（分区键必须在每
// 个唯一键里——主键已含 created_at），保留期清理从整表 DELETE 变成删分
// 区；SQLite（测试）不支持分区，跳过。幂等：AutoMigrate、upsert、NOT
// EXISTS、分区 DDL 前先查 information_schema 已分区即跳过。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1834000000000NasubKeyLifecycle)
}

const nasubKeyLifecycleApiBase = 9640 // sys_api id 段（5 个端点）

func _1834000000000NasubKeyLifecycle(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(
		&models.SupplyKey{}, &models.SupplyKeyChannel{}, &models.Site{},
		&models.KeyRequestLog{}, &models.KeyLogCursor{},
	); err != nil {
		return err
	}
	// 分区（MySQL）：在事务外执行（DDL 会隐式提交）
	if err := partitionKeyRequestLog(db); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		// ---- 1. 接口登记 ----
		apis := []adminmodels.SysApi{
			{Id: nasubKeyLifecycleApiBase, Handle: "go-admin/app/nasub/apis.SupplyKeys.KeyStatus", Title: "密钥停用启用", Path: "/api/v1/nasub/keys/status", Type: "SYS", Action: "POST"},
			{Id: nasubKeyLifecycleApiBase + 1, Handle: "go-admin/app/nasub/apis.SupplyKeys.KeyContent", Title: "密钥换钥", Path: "/api/v1/nasub/keys/content", Type: "SYS", Action: "PUT"},
			{Id: nasubKeyLifecycleApiBase + 2, Handle: "go-admin/app/nasub/apis.SupplyKeys.Offline", Title: "密钥撤下", Path: "/api/v1/nasub/keys/offline", Type: "SYS", Action: "POST"},
			{Id: nasubKeyLifecycleApiBase + 3, Handle: "go-admin/app/nasub/apis.SupplyKeys.Repush", Title: "配置重推", Path: "/api/v1/nasub/keys/repush", Type: "SYS", Action: "POST"},
			{Id: nasubKeyLifecycleApiBase + 4, Handle: "go-admin/app/nasub/apis.SupplyKeys.TestRow", Title: "渠道测试", Path: "/api/v1/nasub/keys/channel-test", Type: "SYS", Action: "POST"},
		}
		for i := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", apis[i].Id, &apis[i]); err != nil {
				return err
			}
		}

		// ---- 2. casbin 策略：两工作台角色 ----
		var roles []adminmodels.SysRole
		if err := tx.Where("role_key IN ?", []string{models.RoleKeyPortal, models.RoleKeyPortalSub}).
			Find(&roles).Error; err != nil {
			return err
		}
		for _, role := range roles {
			for i := range apis {
				if err := tx.Exec(
					"INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) SELECT 'p', ?, ?, ?, '', '', '' WHERE NOT EXISTS (SELECT 1 FROM casbin_rule WHERE ptype='p' AND v0=? AND v1=? AND v2=?)",
					role.RoleKey, apis[i].Path, apis[i].Action, role.RoleKey, apis[i].Path, apis[i].Action).Error; err != nil {
					return err
				}
			}
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}

// partitionKeyRequestLog 把 MySQL 上的明细表转成按天 RANGE 分区（从 30 天
// 前到明天，每天一桶）：保留期清理从整表 DELETE 变成删分区。幂等——已分
// 区的表跳过。非 MySQL（SQLite 测试库）原样返回。
func partitionKeyRequestLog(db *gorm.DB) error {
	if db.Dialector.Name() != "mysql" {
		return nil
	}
	var count int64
	if err := db.Raw("SELECT COUNT(*) FROM information_schema.PARTITIONS "+
		"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND PARTITION_NAME IS NOT NULL",
		(&models.KeyRequestLog{}).TableName()).Scan(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return nil // 已分区（重跑）
	}
	ddl := partitionDDL()
	return db.Exec(ddl).Error
}

// partitionDDL 拼明细表的分区 DDL：从 30 天前到明天逐天一桶。
func partitionDDL() string {
	table := (&models.KeyRequestLog{}).TableName()
	day := int64(24 * 3600)
	now := time.Now().Unix()
	var parts strings.Builder
	for d := now - 30*day - now%day; d <= now+day; d += day {
		if parts.Len() > 0 {
			parts.WriteString(", ")
		}
		fmt.Fprintf(&parts, "PARTITION `p%08d` VALUES LESS THAN (%d)", d/day, d+day)
	}
	return fmt.Sprintf("ALTER TABLE `%s` PARTITION BY RANGE (`created_at`) (%s)", table, parts.String())
}
