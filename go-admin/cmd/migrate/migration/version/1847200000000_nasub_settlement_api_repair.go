package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 修复 1847000000000 的 sys_api 误号：它把「结算账单清单」落在 9657——
// 该号位 1845000000000 已登记「我的家族成员」端点，upsert 直接覆盖了家族
// 登记（运行时无恙：鉴权走 casbin 的路径策略，金榜登记只是台账），但台账
// 从此说谎。此迁移把两行各归其位：
//
//  1. 9657 恢复为家族成员端点（1845000000000 的原值）；
//  2. 9660 登记结算账单清单（9658/9659 两行本来就落在空位上，不动）。
//
// 对首次部署（1847000000000 已是修正后内容）本迁移是幂等空转；对已按旧
// 内容跑过的库（9657 被占）在此收敛到同一终态。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1847200000000NasubSettlementApiRepair)
}

func _1847200000000NasubSettlementApiRepair(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		family := adminmodels.SysApi{
			Id: 9657, Handle: "go-admin/app/nasub/apis.SupplyKeys.Family",
			Title: "我的家族成员（提交人筛选项）", Path: "/api/v1/nasub/portal/family",
			Type: "SYS", Action: "GET",
		}
		if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", family.Id, &family); err != nil {
			return err
		}
		list := adminmodels.SysApi{
			Id: 9660, Handle: "go-admin/app/nasub/apis.Settlements.List",
			Title: "结算账单清单", Path: "/api/v1/nasub/settlements",
			Type: "SYS", Action: "GET",
		}
		if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", list.Id, &list); err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
