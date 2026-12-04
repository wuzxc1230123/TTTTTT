package version

import (
	"runtime"
	"strconv"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 折扣与模板脱钩：折扣按渠道类型配置（「折扣模板」页）。四件事：
// 1) 新表 nasub_type_rates（一行一个渠道类型的默认结算折扣，无行 = 面额 1，
//    种子全部置 1——管理员页面可改，改折扣只影响下一张账，历史账已冻结）；
// 2) nasub_rate_apply 换键：template_id → channel_type（特殊折扣申请改为按
//    渠道类型；存量行经模板表回填其类型，悬挂引用落 0），随后删 template_id；
// 3) 删除 nasub_template.settle_rate 列——折扣不再落在模板上，生效价 =
//    最新通过的 (owner, 渠道类型) 特殊折扣 > 类型默认折扣 > 1；
// 4) 后台菜单 9538「折扣模板」+ 按钮位 9539（nasub:type-rates:edit），
//    sys_api 9579-9580 登记 + casbin 策略，只授 nasub_super（配置影响全部
//    类型定价，同「模型配置」口径）；接口 9576（工作台折扣信息）换 Handle
//    与标题——服务端已改按类型出行，路由路径不变。
//
// 幂等：AutoMigrate 建表补列、HasColumn 守卫删列与回填、菜单/接口 upsert、
// 种子与授权 NOT EXISTS。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1801200000000NasubTypeRates)
}

const (
	nasubTypeRatesMenu   = 9538 // 折扣模板（后台，9537 之后）
	nasubTypeRatesBtn    = 9539 // 保存按钮位
	nasubTypeRatesApiBse = 9579 // sys_api id 段（9578 之后）
)

func _1801200000000NasubTypeRates(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// 1) 新表 + 申请表补 channel_type 列
		if err := tx.AutoMigrate(&models.TypeRate{}, &models.RateApply{}); err != nil {
			return err
		}

		// 2) 申请换键：经模板回填渠道类型后删 template_id（老库才有该列）
		if tx.Migrator().HasColumn(&models.RateApply{}, "template_id") {
			if err := tx.Exec(`UPDATE nasub_rate_apply SET channel_type = COALESCE(
					(SELECT t.channel_type FROM nasub_template t WHERE t.id = nasub_rate_apply.template_id), 0)
				WHERE channel_type = 0`).Error; err != nil {
				return err
			}
			if err := tx.Migrator().DropColumn(&models.RateApply{}, "template_id"); err != nil {
				return err
			}
		}

		// 3) 模板折扣列下线（gorm Migrator 跨方言安全；老库删列、新链本就无列）
		if tx.Migrator().HasColumn(&models.Template{}, "settle_rate") {
			if err := tx.Migrator().DropColumn(&models.Template{}, "settle_rate"); err != nil {
				return err
			}
		}

		// 种子：全部类型各一行 1（面额）。insert-if-absent：管理员先在页面
		// 配过的类型保持原样；重跑也不会改回种子值——它是初始默认，不是同步源。
		for _, t := range models.AllowedChannelTypes {
			var have int64
			if err := tx.Model(&models.TypeRate{}).Where("channel_type = ?", t).Count(&have).Error; err != nil {
				return err
			}
			if have > 0 {
				continue
			}
			if err := tx.Create(&models.TypeRate{ChannelType: t, SettleRate: 1}).Error; err != nil {
				return err
			}
		}

		// 4) 菜单：后台「折扣模板」+ 按钮位
		menu := func(m adminmodels.SysMenu) error {
			return upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", m.MenuId, &m)
		}
		if err := menu(adminmodels.SysMenu{MenuId: nasubTypeRatesMenu, MenuName: "NaSubTypeRates",
			Title: "折扣模板", Icon: "money", Path: "/nasub/type-rates", Paths: "/0/9500/" + strconv.Itoa(nasubTypeRatesMenu),
			MenuType: "C", ParentId: nasubAdminDirId, Component: "/nasub/type-rates/index", Sort: 10,
			Visible: "0", IsFrame: "1"}); err != nil {
			return err
		}
		button := adminmodels.SysMenu{MenuId: nasubTypeRatesBtn, MenuName: "NaSubTypeRatesEdit", Title: "保存",
			MenuType: "F", ParentId: nasubTypeRatesMenu, Permission: "nasub:type-rates:edit", Sort: 1,
			Visible: "0", IsFrame: "1", Paths: "/0/9500/" + strconv.Itoa(nasubTypeRatesMenu) + "/" + strconv.Itoa(nasubTypeRatesBtn)}
		if err := menu(button); err != nil {
			return err
		}

		// 接口：type-rates 两条 + 工作台折扣信息（9576）换 Handle/标题
		apis := []adminmodels.SysApi{
			{Id: nasubTypeRatesApiBse, Handle: "go-admin/app/nasub/apis.TypeRates.List", Title: "类型默认折扣清单",
				Path: "/api/v1/nasub/type-rates", Type: "SYS", Action: "GET"},
			{Id: nasubTypeRatesApiBse + 1, Handle: "go-admin/app/nasub/apis.TypeRates.Save", Title: "保存类型默认折扣",
				Path: "/api/v1/nasub/type-rates/:channel_type", Type: "SYS", Action: "PUT"},
			{Id: nasubRateTemplatesApiId, Handle: "go-admin/app/nasub/apis.RateApplies.ListOwnRateTypes",
				Title: "启用渠道类型的折扣信息", Path: "/api/v1/nasub/portal/rate-applies/templates", Type: "SYS", Action: "GET"},
		}
		for i := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", apis[i].Id, &apis[i]); err != nil {
				return err
			}
		}

		// 授权：只授 nasub_super（折扣是全局定价，不该落在「仅名下」角色手里）
		roleID := func(key string) int {
			var r adminmodels.SysRole
			if err := tx.Where("role_key = ?", key).First(&r).Error; err != nil {
				return 0
			}
			return r.RoleId
		}
		for _, key := range []string{roleNasubSuper} {
			id := roleID(key)
			if id == 0 {
				continue
			}
			for _, menuID := range []int{nasubTypeRatesMenu, nasubTypeRatesBtn} {
				if err := tx.Exec(
					"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
					id, menuID, id, menuID).Error; err != nil {
					return err
				}
			}
			for _, a := range apis[:2] { // 9576 的 casbin 策略（path 未变）早已存在
				if err := tx.Exec(
					"INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) SELECT 'p', ?, ?, ?, '', '', '' WHERE NOT EXISTS (SELECT 1 FROM casbin_rule WHERE ptype='p' AND v0=? AND v1=? AND v2=?)",
					key, a.Path, a.Action, key, a.Path, a.Action).Error; err != nil {
					return err
				}
			}
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
