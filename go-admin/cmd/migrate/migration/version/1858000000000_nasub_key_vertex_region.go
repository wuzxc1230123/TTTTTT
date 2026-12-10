package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// Vertex 分类补部署地区：nasub_supply_key_channel 加 VertexRegion 列
// （AutoMigrate 幂等，只加列不删列）。上传页对 vertexai/vertexai_claude
// 出「部署地区」配置（默认区域 + 模型专用区域，tokenrio 同款），请求契约
// SupplyKeyCreateReq 加 region；冻结进渠道子表随 other 下发——new-api 的
// vertex 适配器按 GetModelRegion(other, model) 解析：纯字符串 = 全模型
// 默认区域，JSON 形态 {"default":...,"模型":...} = 按模型专用区域。
//
// 幂等：AutoMigrate。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1858000000000NasubKeyVertexRegion)
}

func _1858000000000NasubKeyVertexRegion(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&models.SupplyKeyChannel{}); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
