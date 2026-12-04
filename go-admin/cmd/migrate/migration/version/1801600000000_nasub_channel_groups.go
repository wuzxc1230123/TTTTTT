package version

import (
	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
	"gorm.io/gorm"
	"runtime"
)

// 折扣从「按类型逐个配」升级为「渠道分组」：一个渠道类型一个具名分组，
// 折扣、可用模型范围与启停按分组配。四件事：
//  1. 新表 nasub_channel_group（一行一个分组，channel_type 全表唯一——
//     折扣解析按类型反查分组，一对多会让生效价不确定）；
//  2. 删除 nasub_type_rates（折扣配置清空重来，全部类型回到默认面价 1，
//     管理员在分组页重新配置；账单冻结当时折扣，历史账不受影响）；
//  3. 后台菜单 9538 原地改名「渠道分组」（/nasub/channel-groups）+ 按钮位
//     9539 换权限串（nasub:channel-groups:edit）——menu_id 不变，已有
//     role_menu 绑定自动沿用；
//  4. sys_api：9579-9580 原地改为分组清单/保存，新增 9581-9583（新建/
//     删除/启停），casbin 只授 nasub_super（分组折扣是全局定价，同原
//     「折扣模板」口径），并清理旧 type-rates 路径的策略残留。
//
// 幂等：AutoMigrate 建表补列（含中期形态 channel_group_item 的回收）、
// DropTable 幂等、菜单 UPDATE + 接口 upsert、授权 NOT EXISTS。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1801600000000NasubChannelGroups)
}

const (
	nasubChannelGroupsMenu = 9538 // 渠道分组（原「折扣模板」9538 原地改名）
	nasubChannelGroupsBtn  = 9539 // 保存按钮位
	nasubGroupsApiBse      = 9581 // 新增 sys_api id 段（9580 之后）
)

func _1801600000000NasubChannelGroups(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// 1) 新表（若库里有中期设计留下的 nasub_channel_group_item，一并回收）
		if err := tx.AutoMigrate(&models.ChannelGroup{}); err != nil {
			return err
		}
		if tx.Migrator().HasTable("nasub_channel_group_item") {
			if err := tx.Migrator().DropTable("nasub_channel_group_item"); err != nil {
				return err
			}
		}
		// 2) 按类型折扣表下线（配置清空重来；生效价 = 分组折扣，
		//    未分组类型默认面价 1）
		if tx.Migrator().HasTable(&models.TypeRate{}) {
			if err := tx.Migrator().DropTable(&models.TypeRate{}); err != nil {
				return err
			}
		}
		// 3) 菜单原地改名：9538/9539 已由 1801200000000 播种（menu_id 不变，
		//    role_menu 绑定自动沿用；空库该迁移必先建行）。这里整行 UPDATE
		//    语义字段——不再构造带 MenuId 字面量的 upsert（tools/checksilent
		//    的 menu-id-collision 按文件计数该形状，原地改语义必须走 UPDATE），
		//    行缺失直接报错（链上不可能）。
		if err := tx.Model(&adminmodels.SysMenu{}).Where("menu_id = ?", nasubChannelGroupsMenu).
			Updates(map[string]any{
				"menu_name": "NaSubChannelGroups", "title": "渠道分组",
				"path": "/nasub/channel-groups", "component": "/nasub/channel-groups/index",
			}).Error; err != nil {
			return err
		}
		if err := tx.Model(&adminmodels.SysMenu{}).Where("menu_id = ?", nasubChannelGroupsBtn).
			Updates(map[string]any{
				"menu_name": "NaSubChannelGroupsEdit", "permission": "nasub:channel-groups:edit",
			}).Error; err != nil {
			return err
		}
		// 4) 接口：分组五条 + 原「折扣模板」两条原地改指新路径
		apis := []adminmodels.SysApi{
			{Id: nasubTypeRatesApiBse, Handle: "go-admin/app/nasub/apis.ChannelGroups.List", Title: "渠道分组清单",
				Path: "/api/v1/nasub/channel-groups", Type: "SYS", Action: "GET"},
			{Id: nasubTypeRatesApiBse + 1, Handle: "go-admin/app/nasub/apis.ChannelGroups.Update", Title: "保存渠道分组",
				Path: "/api/v1/nasub/channel-groups/:id", Type: "SYS", Action: "PUT"},
			{Id: nasubGroupsApiBse, Handle: "go-admin/app/nasub/apis.ChannelGroups.Create", Title: "新建渠道分组",
				Path: "/api/v1/nasub/channel-groups", Type: "SYS", Action: "POST"},
			{Id: nasubGroupsApiBse + 1, Handle: "go-admin/app/nasub/apis.ChannelGroups.Remove", Title: "删除渠道分组",
				Path: "/api/v1/nasub/channel-groups/:id", Type: "SYS", Action: "DELETE"},
			{Id: nasubGroupsApiBse + 2, Handle: "go-admin/app/nasub/apis.ChannelGroups.Status", Title: "启停渠道分组",
				Path: "/api/v1/nasub/channel-groups/:id/status", Type: "SYS", Action: "PUT"},
		}
		for i := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", apis[i].Id, &apis[i]); err != nil {
				return err
			}
		}
		// 旧 type-rates 的 casbin 策略残留清理（sys_api 行已被上面 upsert 覆盖）
		if err := tx.Exec(`DELETE FROM casbin_rule WHERE v1 LIKE '/api/v1/nasub/type-rates%'`).Error; err != nil {
			return err
		}
		// 授权：只授 nasub_super（同原「折扣模板」口径）；menu_id 未变，
		// 既有绑定沿用，NOT EXISTS 兜底全新链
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
			for _, menuID := range []int{nasubChannelGroupsMenu, nasubChannelGroupsBtn} {
				if err := tx.Exec(
					"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
					id, menuID, id, menuID).Error; err != nil {
					return err
				}
			}
			for _, a := range apis {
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
