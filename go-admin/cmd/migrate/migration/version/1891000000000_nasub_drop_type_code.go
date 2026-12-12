package version

import (
	"fmt"
	"runtime"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
	"gorm.io/gorm"
)

// type_code 列退役：new-api 数字渠道类型码随多平台改造移出平台无关的渠道
// 分类目录——类型映射收敛为 newapi adapter 内的代码表（value→类型号，值即
// 1831 种子的 new-api 主线渠道类型），service 层只传中立的分类 value。上传
// 门禁（未配码整单拒绝）与推送门禁（未配码整块暂停）一并拆除：启用分类即
// 可上传，未收录分类在建渠道入口拿到可读的确认拒绝。
//
// 本迁移是 1826500000000（fresh install 的建列生命线）的收口：两边走完，
// 终态都无 type_code 列。列缺席（垫片未跑/已 drop）幂等通过。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1891000000000NasubDropTypeCode)
}

// nasubChannelTypeDropTypeCode 是退役列的列形状引用：仅为本迁移服务。
type nasubChannelTypeDropTypeCode struct {
	models.ChannelType
	TypeCode int `gorm:"column:type_code"`
}

func _1891000000000NasubDropTypeCode(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&models.ChannelType{}); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if tx.Migrator().HasTable(&models.ChannelType{}) &&
			tx.Migrator().HasColumn(&nasubChannelTypeDropTypeCode{}, "TypeCode") {
			if err := tx.Migrator().DropColumn(&nasubChannelTypeDropTypeCode{}, "TypeCode"); err != nil {
				return err
			}
			// sqlite 驱动的 DropColumn 走「按 DDL 重建表」，列定义不命中其正
			// 则时静默跳过——复查一遍，别让退役列悄悄活下来。
			if tx.Migrator().HasColumn(&nasubChannelTypeDropTypeCode{}, "TypeCode") {
				return fmt.Errorf("type_code 列未能删除")
			}
		}
		return tx.Where(common.Migration{Version: version}).FirstOrCreate(&common.Migration{Version: version}).Error
	})
}
