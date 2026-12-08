package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 失联渠道页的两个裁决动作（以站点为准 / 以本系统为准）从上线起就挂在路由
// 上，却从没在 sys_api 登记。没有这一行，角色管理的接口树里看不到它们，
// 除 admin 账号（豁免 Enforce）以外的任何角色都授不了权——页面一直点得动，
// 只是因为后台只有 admin 在用（1805000000000 之后后台角色只剩它一个）。
//
// 这里只补登记，不发任何策略：谁能裁决失联渠道，由管理员在角色管理里明确
// 勾选。幂等：接口 upsert。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1807900000000NasubLostActionsApi)
}

const (
	nasubLostActionApiBase = 9552 // sys_api 段的空闲号（9551 与 9559 之间的空档）
	nasubAdoptRemotePath   = "/api/v1/nasub/channels/:id/adopt-remote"
	nasubReassertPath      = "/api/v1/nasub/channels/:id/reassert"
)

func _1807900000000NasubLostActionsApi(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		apis := []adminmodels.SysApi{
			{Id: nasubLostActionApiBase, Handle: "go-admin/app/nasub/apis.Channels.AdoptRemote",
				Title: "失联渠道以站点为准", Path: nasubAdoptRemotePath, Type: "SYS", Action: "POST"},
			{Id: nasubLostActionApiBase + 1, Handle: "go-admin/app/nasub/apis.Channels.ReassertStatus",
				Title: "失联渠道以本系统为准", Path: nasubReassertPath, Type: "SYS", Action: "POST"},
		}
		for i := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", apis[i].Id, &apis[i]); err != nil {
				return err
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
