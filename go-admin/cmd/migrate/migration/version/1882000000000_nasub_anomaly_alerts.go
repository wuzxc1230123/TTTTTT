package version

import (
	"runtime"
	"strconv"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 后台「渠道预警」（配置与运维目录）上线，三件事：
//
//  1. AutoMigrate 带出预警台账表 nasub_key_anomaly（worker 轮次写入的问题
//     实例台账——指纹去重/次数/首末时间/快照列/销警；从应用模型直建，天生
//     带软删标记列，无需转换）；
//  2. sys_api 9680 登记（9679 是失联渠道清单，这是下一个空闲号）；
//  3. 菜单「配置与运维 9547 → 渠道预警 9680」播种 + sys_role_menu 授权
//     admin（admin 账号在 AuthCheckRole 里豁免 Enforce）。
//
// 纯只读（无按钮位）：台账由 worker 的轮次写入，页面只看与筛。路由层
// SupplierGuard 挡供应商。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1882000000000NasubAnomalyAlerts)
}

const (
	nasubAnomaliesMenu  = 9680 // 渠道预警（页面）
	nasubAnomaliesApiId = 9680 // sys_api id
)

func _1882000000000NasubAnomalyAlerts(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&models.KeyAnomaly{}); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		// ---- 1. 接口登记 ----
		api := adminmodels.SysApi{
			Id: nasubAnomaliesApiId, Handle: "go-admin/app/nasub/apis.AdminSupplyKeys.Anomalies",
			Title: "渠道预警台账", Path: "/api/v1/nasub/admin/anomalies", Type: "SYS", Action: "GET",
		}
		if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", api.Id, &api); err != nil {
			return err
		}

		// ---- 2. 菜单：「配置与运维 9547 → 渠道预警 9680」（失联渠道 9676 后顺延）----
		menu := adminmodels.SysMenu{MenuId: nasubAnomaliesMenu, MenuName: "NaSubAdminAnomalies",
			Title: "渠道预警", Icon: "monitor", Path: "/nasub/admin/anomalies",
			Paths:    "/0/" + strconv.Itoa(nasubAdminOpsDir) + "/" + strconv.Itoa(nasubAnomaliesMenu),
			MenuType: "C", ParentId: nasubAdminOpsDir, Component: "/nasub/admin/anomalies/index",
			Sort: 90, Visible: "0", IsFrame: "1"}
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", menu.MenuId, &menu); err != nil {
			return err
		}

		// ---- 3. 授权：菜单授 admin ----
		var admin adminmodels.SysRole
		if err := tx.Where("role_key = ?", "admin").First(&admin).Error; err != nil {
			return err // 基础种子必然建 admin 角色；缺角色说明库未初始化
		}
		if err := tx.Exec(
			"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
			admin.RoleId, menu.MenuId, admin.RoleId, menu.MenuId).Error; err != nil {
			return err
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
