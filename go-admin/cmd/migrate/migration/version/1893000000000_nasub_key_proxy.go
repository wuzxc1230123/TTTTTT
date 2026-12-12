package version

import (
	"runtime"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
	"gorm.io/gorm"
)

// 渠道外呼代理上线（上传密钥「渠道配置」的可选代理，SOCKS5/HTTP）：密钥
// 主表与渠道子表各补 proxy 列——提交级元数据随渠道子表进 setting 的 proxy
// 键下发（new-api 渠道级出口代理，站点侧 ValidateSettings 严格校验），空 =
// 不带（站点默认直连）。AutoMigrate 幂等；两表其余列一字不动。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1893000000000NasubKeyProxy)
}

func _1893000000000NasubKeyProxy(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&models.SupplyKey{}, &models.SupplyKeyChannel{}); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where(common.Migration{Version: version}).FirstOrCreate(&common.Migration{Version: version}).Error; err != nil {
			return err
		}
		return nil
	})
}
