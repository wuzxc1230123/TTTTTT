package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 「示例模块」下线:菜单 9000(Demo)/9001(DemoProduct)/9002-9004(按钮)、
// demo-product 接口与 casbin、tb_demo/demo_product 表。示例页与处理器已在
// 此前重构中删除,这里清存量;1786700001000 仍会先种后删(其 upsert 被
// 多个 nasub 迁移引用,历史迁移不改),新库最终 schema 一致。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1796900000000DropDemoModule)
}

// demoMenuIDs 是示例模块的目录、页面与按钮全集。
var demoMenuIDs = []int{9000, 9001, 9002, 9003, 9004}

// demoAPIPaths 是已无路由对应的示例接口登记。
var demoAPIPaths = []string{"/api/v1/demo-product", "/api/v1/demo-product/:id"}

func _1796900000000DropDemoModule(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// 先删 sys_menu_api_rule 子行,否则 FK 会阻止 sys_api 与 sys_menu 的删除
		tx.Exec("DELETE FROM sys_menu_api_rule WHERE sys_menu_menu_id IN (?)", demoMenuIDs)
		tx.Exec("DELETE FROM sys_menu_api_rule WHERE sys_api_id IN (SELECT id FROM sys_api WHERE path IN (?))", demoAPIPaths)
		tx.Exec("DELETE FROM sys_api WHERE path IN (?)", demoAPIPaths)
		tx.Exec("DELETE FROM casbin_rule WHERE v1 IN (?)", demoAPIPaths)
		tx.Exec("DELETE FROM sys_role_menu WHERE menu_id IN (?)", demoMenuIDs)
		tx.Exec("DELETE FROM sys_menu WHERE menu_id IN (?)", demoMenuIDs)
		// tb_demo 由 1599 迁移建;demo_product 是旧运行时模型的表,缺表安全
		_ = tx.Migrator().DropTable("tb_demo", "demo_product")
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
