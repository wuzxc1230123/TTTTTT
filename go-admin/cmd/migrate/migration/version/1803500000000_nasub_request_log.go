package version

import (
	"fmt"
	"runtime"
	"time"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 「供货管理 · 请求日志」：站点请求日志落库。
//
// 结构：nasub_request_log（明细）、nasub_request_log_cursor（每站点的同步
// 游标）。明细表先由 AutoMigrate 建好，MySQL 上再整表改成按天 RANGE 分区
// （此时表还是空的）：主键含分区列 created_at，条件满足；过期日靠删分区
// 丢弃，瞬时完成。其他数据库保留整表，worker 改为分批删除过期行。
// （小时汇总表 nasub_request_log_hour 曾在此一并创建，随批次汇总读侧
// 一起下线，由 1804000000000 回收。）
//
// 数据：菜单 9541（供货管理目录下，Sort 11）、接口 9585/9586。casbin 与
// 菜单授 nasub_super / nasub_admin 两角色，菜单另授 admin（1800700000000
// 起 admin 的可见面全靠 sys_role_menu，漏授的教训见 1803200000000）。
// 幂等：upsert + NOT EXISTS。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1803500000000NasubRequestLog)
}

func _1803500000000NasubRequestLog(db *gorm.DB, version string) error {
	// 结构变更：MySQL 的 DDL 隐式提交，不进事务。
	if err := db.AutoMigrate(&models.RequestLog{}, &models.RequestLogCursor{}); err != nil {
		return err
	}
	if err := partitionRequestLog(db, time.Now()); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		page := adminmodels.SysMenu{MenuId: 9541, MenuName: "NaSubAdminRequestLogs", Title: "请求日志",
			Icon: "chart", Path: "/nasub/admin/request-logs", MenuType: "C", ParentId: nasubAdminDirId,
			Component: "/nasub/admin/request-logs/index", Sort: 11, Visible: "0", IsFrame: "1"}
		page.Paths = "/0/" + fmt.Sprint(page.ParentId) + "/" + fmt.Sprint(page.MenuId)
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", page.MenuId, &page); err != nil {
			return err
		}

		// 只读页，无按钮位：两条 GET 接口。
		apis := []adminmodels.SysApi{
			{Id: nasubApiP2Base + 73, Handle: "go-admin/app/nasub/apis.RequestLogs.Supplies", Title: "请求日志主表",
				Path: "/api/v1/nasub/request-logs/supplies", Type: "SYS", Action: "GET"},
			{Id: nasubApiP2Base + 74, Handle: "go-admin/app/nasub/apis.RequestLogs.List", Title: "请求日志明细",
				Path: "/api/v1/nasub/request-logs", Type: "SYS", Action: "GET"},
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
		for _, role := range []struct {
			key string
			id  int
		}{
			{roleNasubSuper, roleID(roleNasubSuper)}, {roleNasubAdmin, roleID(roleNasubAdmin)},
			{"admin", roleID("admin")},
		} {
			if role.id == 0 {
				continue // 角色模板被删：授予跳过，代码不依赖角色
			}
			if err := tx.Exec(
				"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
				role.id, page.MenuId, role.id, page.MenuId).Error; err != nil {
				return err
			}
			if role.key == "admin" {
				continue // 平台 admin 账号在 AuthCheckRole 里豁免 Enforce，无需 casbin 行
			}
			for _, a := range apis {
				if err := tx.Exec(
					"INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) SELECT 'p', ?, ?, ?, '', '', '' WHERE NOT EXISTS (SELECT 1 FROM casbin_rule WHERE ptype='p' AND v0=? AND v1=? AND v2=?)",
					role.key, a.Path, a.Action, role.key, a.Path, a.Action).Error; err != nil {
					return err
				}
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}

// partitionRequestLog turns the detail table into day partitions on MySQL,
// from the retention's first day through three days ahead; the worker's
// maintenance extends the range from there. The retention here is a literal
// on purpose — a migration is a snapshot, not a reader of today's config.
func partitionRequestLog(db *gorm.DB, now time.Time) error {
	if db.Dialector.Name() != "mysql" {
		return nil
	}
	const keepDays, aheadDays = 15, 3
	day := int64(models.RequestLogDay)
	today := models.RequestLogDayStart(now.Unix())
	return db.Exec(models.RequestLogPartitionDDL(today-keepDays*day, today+aheadDays*day)).Error
}
