package version

import (
	"encoding/json"
	"maps"
	"runtime"
	"slices"
	"strings"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 模型明细上线：「不推模型」黑名单与「逐模型折扣」合并成一张模型明细表
// （models JSON 数组 [{model, rate, enabled}]）——enabled = 推送并按 rate
// 结算，disabled = 不推送（黑名单由停用开关接管）。迁移把存量数据折进新
// 列：model_rates 的键 → 启用行（折扣原样），exclude_models 的名字 → 停用
// 行（折扣面值 1，重新启用时即面值结算）——旧字段数据不丢语义；随后两列
// 退场。折扣取值口径仍在 EffectiveRate 一处。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1830000000000NasubSiteRuleModels)
}

// legacyModelLine 与新明细同形，迁移内自用（不依赖 service/dto）。
type legacyModelLine struct {
	Model   string  `json:"model"`
	Rate    float64 `json:"rate"`
	Enabled bool    `json:"enabled"`
}

func _1830000000000NasubSiteRuleModels(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&models.SitePushRule{}); err != nil {
		return err
	}
	// 存量库才有旧两列；逐行把旧数据折成模型明细后让两列退场。重放与
	// 全新库（没有旧列）都自然跳过。
	if db.Migrator().HasColumn(&models.SitePushRule{}, "model_rates") ||
		db.Migrator().HasColumn(&models.SitePushRule{}, "exclude_models") {
		if err := convertSiteRuleModels(db); err != nil {
			return err
		}
	}
	for _, col := range []string{"model_rates", "exclude_models"} {
		if db.Migrator().HasColumn(&models.SitePushRule{}, col) {
			if err := db.Migrator().DropColumn(&models.SitePushRule{}, col); err != nil {
				return err
			}
		}
	}
	return db.Transaction(func(tx *gorm.DB) error {
		return tx.Create(&common.Migration{Version: version}).Error
	})
}

// convertSiteRuleModels 逐行转换：折扣键（按名字序）→ 启用行，黑名单名字
// → 停用行（折扣面值 1）；同名以折扣行为准。含软删行——历史行也该有一致
// 的数据形态。
func convertSiteRuleModels(db *gorm.DB) error {
	var rows []struct {
		Id            int
		ModelRates    string
		ExcludeModels string
	}
	if err := db.Model(&models.SitePushRule{}).Unscoped().
		Select("id", "model_rates", "exclude_models").
		Find(&rows).Error; err != nil {
		return err
	}
	for _, row := range rows {
		lines := make([]legacyModelLine, 0, 8)
		var rates map[string]float64
		_ = json.Unmarshal([]byte(row.ModelRates), &rates)
		seen := map[string]bool{}
		for _, name := range slices.Sorted(maps.Keys(rates)) {
			if name = strings.TrimSpace(name); name != "" && !seen[name] {
				seen[name] = true
				lines = append(lines, legacyModelLine{Model: name, Rate: rates[name], Enabled: true})
			}
		}
		for _, name := range strings.Split(row.ExcludeModels, ",") {
			if name = strings.TrimSpace(name); name != "" && !seen[name] {
				seen[name] = true
				lines = append(lines, legacyModelLine{Model: name, Rate: 1, Enabled: false})
			}
		}
		raw, err := json.Marshal(lines)
		if err != nil {
			return err
		}
		if err := db.Model(&models.SitePushRule{}).Unscoped().
			Where("id = ?", row.Id).
			Update("models", string(raw)).Error; err != nil {
			return err
		}
	}
	return nil
}
