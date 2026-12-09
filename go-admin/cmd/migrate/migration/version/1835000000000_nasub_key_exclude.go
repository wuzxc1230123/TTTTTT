package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 逐钥摘除上线（聚批渠道的停用不再牵连同伴密钥）：AutoMigrate 带出渠道
// 子表的 excluded 列——true = 本钥已摘出站点钥串（停用=摘出，启用=接回，
// 渠道与其同伴不动）。存量行默认 false = 钥在串里，既有渠道级启停语义
// 原样保留；同批起启用语义补全「建成行已全部撤下时拨回 pending 重走建
// 渠道」（纯代码路径，无列变更）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1835000000000NasubKeyExclude)
}

func _1835000000000NasubKeyExclude(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&models.SupplyKeyChannel{}); err != nil {
		return err
	}
	return db.Create(&common.Migration{Version: version}).Error
}
