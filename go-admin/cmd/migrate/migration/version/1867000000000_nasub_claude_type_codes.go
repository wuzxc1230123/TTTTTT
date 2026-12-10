package version

import (
	"runtime"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
	"gorm.io/gorm"
)

// 渠道分类类型码补全：azure_claude / vertexai_claude 两个变体在 1831 播种
// 类型码时「类型号随站点版本而异，留 0 由管理员在分类页补」，现按既定口径
// 补齐——Azure Claude 走 Azure OpenAI 同一入口类型（3），Vertex AI Claude 走
// Vertex AI 同一入口类型（41），与 1831 六类的取值口径一致（new-api 主线渠
// 道类型）。只补 0 行——管理员已在分类页改过的码不动；两行若缺（迁移链未
// 跑全）零行更新幂等通过。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1867000000000NasubClaudeTypeCodes)
}

// nasubClaudeTypeCodeSeed 两个变体的类型码：与各自上游入口同码
// （Azure OpenAI 3 / Vertex AI 41，见 1831 的 nasubTypeCodeSeed）。
var nasubClaudeTypeCodeSeed = []struct {
	Value string
	Code  int
}{
	{Value: "azure_claude", Code: 3},
	{Value: "vertexai_claude", Code: 41},
}

func _1867000000000NasubClaudeTypeCodes(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		for i := range nasubClaudeTypeCodeSeed {
			if err := tx.Model(&models.ChannelType{}).
				Where("value = ? AND (type_code IS NULL OR type_code = 0)", nasubClaudeTypeCodeSeed[i].Value).
				Update("type_code", nasubClaudeTypeCodeSeed[i].Code).Error; err != nil {
				return err
			}
		}
		return tx.Where(common.Migration{Version: version}).FirstOrCreate(&common.Migration{Version: version}).Error
	})
}
