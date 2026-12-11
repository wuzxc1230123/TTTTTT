package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 站点「测试连接」改异步两段式（2026-12-11）：POST /:id/test 变为立即启动
// 后台探测任务，新增 GET /:id/test/status 轮询任务快照（页面不再同步干等
// 十几秒）。本迁移只做一件事：sys_api 9681 登记轮询接口（9680 是渠道预警
// 台账，这是下一个空闲号）。无页面、无菜单——站点管理页既有按钮的新
// 数据通道，admin 在 AuthCheckRole 豁免 Enforce，路由层 SupplierGuard 挡
// 供应商。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1884000000000NasubSiteProbeStatusApi)
}

const nasubSiteProbeStatusApiId = 9681 // sys_api id

func _1884000000000NasubSiteProbeStatusApi(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		api := adminmodels.SysApi{
			Id: nasubSiteProbeStatusApiId, Handle: "go-admin/app/nasub/apis.Sites.TestStatus",
			Title: "站点探测任务轮询", Path: "/api/v1/nasub/sites/:id/test/status", Type: "SYS", Action: "GET",
		}
		if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", api.Id, &api); err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
