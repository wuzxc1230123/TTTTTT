package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// sys_api 台账补正（全量审计 2026-12-11 P2）：1826000000000 用
// nasubChannelTypeApiBase+4（9630）先登记了「站点可用模型」（Sites.
// SiteModels）又用同号登记「修改站点推送规则」（Sites.UpdateRule）——
// 循环 upsert 后者覆盖前者，SiteModels 的台账行从未存在。运行时鉴权走
// casbin 路径策略不受影响，但台账在说谎：非 admin 角色无法经角色页给它
// 授权，权限配置永久缺一角。本迁移把 SiteModels 补到 9631（9626-9630 已
// 占、9632 起归供应商段）。幂等：按 id upsert。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1879000000000NasubSiteModelsApi)
}

func _1879000000000NasubSiteModelsApi(db *gorm.DB, version string) error {
	api := adminmodels.SysApi{
		Id: 9631, Handle: "go-admin/app/nasub/apis.Sites.SiteModels", Title: "站点可用模型",
		Path: "/api/v1/nasub/sites/:id/models", Type: "SYS", Action: "GET",
	}
	if err := upsert(db, &adminmodels.SysApi{}, "id = ?", api.Id, &api); err != nil {
		return err
	}
	return db.Create(&common.Migration{Version: version}).Error
}
