package version

import (
	"fmt"
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 同步异常台账（供货管理 · 后台专用）：同步轮在写快照前比对渠道现状，把
// 不能对的事记成台账——消耗变少（站点计数被清零/渠道带外重建）与站点模型
// 超出配置范围（远端 models 比我方 spec 多出模型）。一行 = 一个问题实例
// （指纹去重），复现只涨次数与最近时间，不刷行。
//
// 数据：表 nasub_channel_anomaly（AutoMigrate 补齐即幂等）；菜单 9543
// （供货管理目录下，Sort 12，接在请求日志 9541 之后）、接口 9589。菜单授
// admin 角色（1800700000000 起 admin 的可见面全靠 sys_role_menu，漏授的
// 教训见 1803200000000）；admin 账号豁免 Enforce，无需 casbin 行。
// 幂等：upsert + NOT EXISTS。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1805900000000NasubChannelAnomaly)
}

// nasubAnomaliesMenu 是「同步异常」页的菜单 id：9541（请求日志）之后的首个
// 未占用 id。9542 是供应商管理页的「折扣」按钮位（1804900000000）——
// menu_id 是主键、种子走 upsert，两个迁移撞号时后跑的会把先跑的那一行
// 整个改写掉。
const nasubAnomaliesMenu = 9543

func _1805900000000NasubChannelAnomaly(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&models.ChannelAnomaly{}); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		page := adminmodels.SysMenu{MenuId: nasubAnomaliesMenu, MenuName: "NaSubAdminAnomalies", Title: "同步异常",
			Icon: "warning", Path: "/nasub/admin/anomalies", MenuType: "C", ParentId: nasubAdminDirId,
			Component: "/nasub/admin/anomalies/index", Sort: 12, Visible: "0", IsFrame: "1"}
		page.Paths = "/0/" + fmt.Sprint(page.ParentId) + "/" + fmt.Sprint(page.MenuId)
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", page.MenuId, &page); err != nil {
			return err
		}
		// 只读页，无按钮位：一条 GET 接口。
		api := adminmodels.SysApi{Id: nasubApiP2Base + 77, Handle: "go-admin/app/nasub/apis.Anomalies.List",
			Title: "同步异常台账", Path: "/api/v1/nasub/channel-anomalies", Type: "SYS", Action: "GET"}
		if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", api.Id, &api); err != nil {
			return err
		}
		// 菜单授 admin 角色；平台 admin 账号在 AuthCheckRole 里豁免
		// Enforce，无需 casbin 行。
		var role adminmodels.SysRole
		if err := tx.Where("role_key = ?", "admin").First(&role).Error; err != nil {
			return err // 基础种子必然建 admin 角色；缺角色说明库未初始化
		}
		if err := tx.Exec(
			"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
			role.RoleId, page.MenuId, role.RoleId, page.MenuId).Error; err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
