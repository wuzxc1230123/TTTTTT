package version

import (
	"errors"
	"fmt"
	"runtime"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
	"gorm.io/gorm"
)

func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1866000000000NasubMergeAwsbProxy)
}

// 合并目录及所有持久引用，保留行 ID（包括历史任务的 rule_id）。重复配置或
// 不同下游类型码不能静默覆盖；事务回滚并要求先处理冲突。
func _1866000000000NasubMergeAwsbProxy(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var legacy models.ChannelType
		err := tx.Where("value = ?", "awsb_proxy").First(&legacy).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return tx.Where(common.Migration{Version: version}).FirstOrCreate(&common.Migration{Version: version}).Error
		}
		if err != nil {
			return err
		}
		var target models.ChannelType
		if err := tx.Where("value = ?", "awsb").First(&target).Error; err != nil {
			return fmt.Errorf("merge awsb_proxy: missing awsb: %w", err)
		}
		// 类型码不在 models.ChannelType 上（2026-12-12 起模型已删字段，列由
		// 1827 垫片维持到 1891 drop 为止，本迁移执行时列必然存在）——裸列读。
		var legacyCode, targetCode int
		if err := tx.Raw("SELECT type_code FROM nasub_channel_types WHERE value = ?", "awsb_proxy").Scan(&legacyCode).Error; err != nil {
			return err
		}
		if err := tx.Raw("SELECT type_code FROM nasub_channel_types WHERE value = ?", "awsb").Scan(&targetCode).Error; err != nil {
			return err
		}
		if legacyCode > 0 && legacyCode != targetCode {
			return fmt.Errorf("merge awsb_proxy: conflicting downstream type codes (%d / %d)", legacyCode, targetCode)
		}
		for _, spec := range []struct{ table, identity string }{
			{"nasub_type_models", "a.model = b.model"},
			{"nasub_site_push_rule", "a.site_id = b.site_id"},
			{"nasub_discount_group_item", "a.group_id = b.group_id AND a.model = b.model"},
		} {
			var conflicts int64
			query := "SELECT COUNT(*) FROM " + spec.table + " a JOIN " + spec.table + " b ON " + spec.identity + " WHERE a.channel_type = ? AND b.channel_type = ?"
			if err := tx.Raw(query, "awsb_proxy", "awsb").Scan(&conflicts).Error; err != nil {
				return err
			}
			if conflicts > 0 {
				return fmt.Errorf("merge awsb_proxy: %s has %d conflicting configurations; consolidate before retrying", spec.table, conflicts)
			}
		}
		for _, table := range []string{"nasub_type_models", "nasub_site_push_rule", "nasub_discount_group_item", "nasub_supply_key", "nasub_supply_key_channel"} {
			if err := tx.Table(table).Where("channel_type = ?", "awsb_proxy").Update("channel_type", "awsb").Error; err != nil {
				return err
			}
		}
		if err := tx.Where("value = ?", "awsb_proxy").Delete(&models.ChannelType{}).Error; err != nil {
			return err
		}
		return tx.Where(common.Migration{Version: version}).FirstOrCreate(&common.Migration{Version: version}).Error
	})
}
