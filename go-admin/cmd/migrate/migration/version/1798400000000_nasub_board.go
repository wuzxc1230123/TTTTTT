package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 平台数据看板（首页）：看板缓存包的表（单行，id 固定 1，worker 每轮整包
// 重写，读接口只读这一行）+ 接口登记与角色授权。所有登录用户可见：三个
// nasub 角色授予（admin 角色框架层绕过 casbin）；复用 9119 种子、9121 已
// 释放的 sys_api id 段 +29。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1798400000000NasubBoard)
}

func _1798400000000NasubBoard(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.AutoMigrate(&models.BoardCache{}); err != nil {
			return err
		}
		row := adminmodels.SysApi{Id: nasubApiP2Base + 29, Handle: "go-admin/app/nasub/apis.ReadSide.Board",
			Title: "平台数据看板", Path: "/api/v1/nasub/board", Type: "SYS", Action: "GET"}
		if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", row.Id, &row); err != nil {
			return err
		}
		for _, key := range []string{roleNasubSuper, roleNasubAdmin, roleNasubPortal} {
			if err := tx.Exec(
				"INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) SELECT 'p', ?, ?, ?, '', '', '' WHERE NOT EXISTS (SELECT 1 FROM casbin_rule WHERE ptype='p' AND v0=? AND v1=? AND v2=?)",
				key, row.Path, row.Action, key, row.Path, row.Action).Error; err != nil {
				return err
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
