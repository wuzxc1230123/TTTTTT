package version

import (
	"runtime"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
	"gorm.io/gorm"
)

// type_code 列的生命线：1831/1867 两段历史迁移以裸列名 Update("type_code")
// 播种，且依赖当时的 AutoMigrate(models.ChannelType) 建出该列——列定义随
// 模型走，而模型字段在 2026-12-12 多平台改造中删除（类型码映射移入 newapi
// adapter，见 1891 的 drop）。本迁移把「建列」从模型里解耦出来，插在 1831
// 之前，fresh install 才能跑通整条链。
//
// 为什么版本号回填在 1826 与 1831 之间（1826500000000）：迁移只追加不改
// 历史——1831/1867 一字不动，存量库的已应用记录全部有效；本文件对它们是
// 新增的 pending 版本，HasColumn 命中即跳过，零副作用。链路收口在 1891
// （drop 列）：fresh install 走本迁移建列 → 1831/1867 播种 → … → 1891 移
// 除，终态无 type_code；存量库走 HasColumn 跳过 → … → 1891 移除，终态相同。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1826500000000NasubTypeCodeColumn)
}

// nasubChannelTypeAddTypeCode 是 2026-12-12 之前 models.ChannelType 的列形
// 状（TypeCode 列部分）：只为本迁移服务，勿在业务代码复用。
type nasubChannelTypeAddTypeCode struct {
	models.ChannelType
	TypeCode int `gorm:"column:type_code;default:0;comment:new-api渠道类型码"`
}

func _1826500000000NasubTypeCodeColumn(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&models.ChannelType{}); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if !tx.Migrator().HasTable(&models.ChannelType{}) {
			// 目录表缺席（迁移链未跑全）：零操作幂等通过，1826 建表后重跑可补。
			return tx.Where(common.Migration{Version: version}).FirstOrCreate(&common.Migration{Version: version}).Error
		}
		if tx.Migrator().HasColumn(&nasubChannelTypeAddTypeCode{}, "TypeCode") {
			return tx.Where(common.Migration{Version: version}).FirstOrCreate(&common.Migration{Version: version}).Error
		}
		if err := tx.Migrator().AddColumn(&nasubChannelTypeAddTypeCode{}, "TypeCode"); err != nil {
			return err
		}
		return tx.Where(common.Migration{Version: version}).FirstOrCreate(&common.Migration{Version: version}).Error
	})
}
