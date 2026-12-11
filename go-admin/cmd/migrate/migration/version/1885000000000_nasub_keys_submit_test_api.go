package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 密钥入口「测试连接」改异步两段式（2026-12-12）：不再弹逐模型清单，点
// 按钮后台直接对提交下冻结模型名单最多的一个建成渠道测一次，前端轮询拿
// 成败。新增四个端点（工作台/后台各 start+status），本迁移只做一件事：
// sys_api 9682–9685 登记（9681 是站点探测轮询，这是之后的空闲号）。无页
// 面、无菜单——既有按钮的新数据通道，admin 在 AuthCheckRole 豁免 Enforce，
// 路由层 SupplierGuard / WorkbenchGuard 各挡各的。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1885000000000NasubKeysSubmitTestApi)
}

// sys_api id：9682 admin start、9683 admin status、9684 portal start、9685 portal status
const (
	nasubAdminKeysTestStartApiId  = 9682
	nasubAdminKeysTestStatusApiId = 9683
	nasubKeysTestStartApiId       = 9684
	nasubKeysTestStatusApiId      = 9685
)

func _1885000000000NasubKeysSubmitTestApi(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		apis := []adminmodels.SysApi{
			{Id: nasubAdminKeysTestStartApiId, Handle: "go-admin/app/nasub/apis.AdminSupplyKeys.TestStart",
				Title: "后台发起提交级渠道测试", Path: "/api/v1/nasub/admin/keys/channel-test/start", Type: "SYS", Action: "POST"},
			{Id: nasubAdminKeysTestStatusApiId, Handle: "go-admin/app/nasub/apis.AdminSupplyKeys.TestStatus",
				Title: "后台轮询提交级渠道测试", Path: "/api/v1/nasub/admin/keys/channel-test/status", Type: "SYS", Action: "GET"},
			{Id: nasubKeysTestStartApiId, Handle: "go-admin/app/nasub/apis.SupplyKeys.TestStart",
				Title: "工作台发起提交级渠道测试", Path: "/api/v1/nasub/keys/channel-test/start", Type: "SYS", Action: "POST"},
			{Id: nasubKeysTestStatusApiId, Handle: "go-admin/app/nasub/apis.SupplyKeys.TestStatus",
				Title: "工作台轮询提交级渠道测试", Path: "/api/v1/nasub/keys/channel-test/status", Type: "SYS", Action: "GET"},
		}
		for i := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", apis[i].Id, &apis[i]); err != nil {
				return err
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
