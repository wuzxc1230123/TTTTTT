package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 上传契约补 RPM 与 awsb_proxy Base URL，两件事一次做全（AutoMigrate 幂等，
// 只加列不删列）：
//
//  1. nasub_supply_key 与 nasub_supply_key_channel 的 Rpm 列：高级选项速率
//     保护在 TPM 旁补 RPM（tokenrio「启用 RPM 保护」块两输入的口径），
//     请求契约 SupplyKeyCreateReq 加 rpm；推送 setting 随冻结值下发
//     {"tpm":n,"rpm":m}（keys_push）。
//  2. nasub_supply_key_channel 的 BaseURL 列：awsb_proxy「Claude 代理
//     (api.aws) · 新版」的密钥行内联 API Key + Base URL（tokenrio 同款
//     格式），BaseURL 冻结进子表随渠道下发；该分类 split 强制 1（一把一
//     渠道一地址），其余分类留空 = 站点按自身主机调用。
//
// 幂等：AutoMigrate。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1856000000000NasubKeyRpmBaseurl)
}

func _1856000000000NasubKeyRpmBaseurl(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&models.SupplyKey{}, &models.SupplyKeyChannel{}); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
