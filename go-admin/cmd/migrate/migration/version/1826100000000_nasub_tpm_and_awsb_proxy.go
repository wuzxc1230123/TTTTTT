package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 上传契约换 TPM + AWS 子类型胶囊落地，两件事一次做全：
//
//  1. nasub_supply_key 与 nasub_supply_key_channel 的 Tpm 列（AutoMigrate
//     幂等）：高级选项从「RPM 保护 + 号况」换成「TPM 保护」，请求契约
//     SupplyKeyCreateReq 同步换字段——旧 rpm/condition 列不删，历史数据
//     原样保留可查（AutoMigrate 只加列不删列）；推送 setting 随冻结值
//     下发 {"tpm":n}（keys_push）。
//  2. 渠道分类目录播种 awsb_proxy（幂等 upsert）：AWS 分类下的第二枚子
//     类型胶囊「Claude 代理 (api.aws) · 新版」——供应商在上传页二选一，
//     管理员给 api.aws 代理站按此分类配推送规则；类型码（0 = 未配置）
//     与站点规则由管理页后续补配，补配前该分类不进 upload-options、
//     上传页不出胶囊（与既有目录口径一致）。
//
// 幂等：AutoMigrate、upsert。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1826100000000NasubTpmAndAwsbProxy)
}

func _1826100000000NasubTpmAndAwsbProxy(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&models.SupplyKey{}, &models.SupplyKeyChannel{}); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		// ---- 1. 渠道分类目录播种 awsb_proxy（value 幂等 upsert，管理页可再改名/补码）----
		proxy := models.ChannelType{Value: "awsb_proxy", Name: "Claude 代理 (api.aws) · 新版", Sort: 9, Enabled: true}
		var count int64
		if err := tx.Model(&models.ChannelType{}).
			Where("value = ?", proxy.Value).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			if err := tx.Model(&models.ChannelType{}).
				Where("value = ?", proxy.Value).
				Updates(map[string]interface{}{"name": proxy.Name, "sort": proxy.Sort}).Error; err != nil {
				return err
			}
		} else if err := tx.Create(&proxy).Error; err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
