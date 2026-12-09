package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 平台数据看板恢复（控制台页）：两件事一次做全——
//
//  1. nasub_board_cache 建表（AutoMigrate 幂等）——看板 worker 的缓存包
//     单行（id=1），旧表随 1809000000000 清场 DROP，这里干净重建；
//  2. sys_api 9615 登记 GET /api/v1/nasub/board（9615 起无人占用——push-rules
//     已取 9604-9607；本迁移曾在 1813000000000 与 push-rules 撞号被其覆盖，
//     `DELETE sys_api WHERE id >= 9500` 之后，号位已腾空；admin 账号在
//     AuthCheckRole 里豁免 Enforce，读侧页面菜单 9501 已由
//     1812000000000 播种并授权）。
//
// 幂等：AutoMigrate、upsert。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1815000000000BoardRestore)
}

const boardApiId = 9615 // sys_api id：看板读端点

func _1815000000000BoardRestore(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&models.BoardCache{}); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		api := adminmodels.SysApi{
			Id: boardApiId, Handle: "go-admin/app/nasub/apis.Board.Get",
			Title: "平台数据看板", Path: "/api/v1/nasub/board", Type: "SYS", Action: "GET",
		}
		if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", api.Id, &api); err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
