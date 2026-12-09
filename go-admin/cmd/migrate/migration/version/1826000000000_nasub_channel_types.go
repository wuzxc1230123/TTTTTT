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

// 渠道分类目录（nasub_channel_types）上线，把「渠道分类」从硬编码白名单
// 换成数据库目录，四件事一次做全：
//
//  1. nasub_channel_types 建表（AutoMigrate 幂等）并播种既有 8 类——value
//     与旧白名单逐字一致，存量模型名单（nasub_type_models.channel_type）与
//     站点规则行（nasub_site_push_rule.channel_type）无需任何数据迁移即挂上
//     目录；显示名沿用原 i18n 文案（两类语言的值本就相同，品牌名）；
//  2. sys_api 9626-9629 登记（清单/新建/修改/启停四个端点，9626-9629 在
//     1809000000000 的清场删除清单里，号位已腾空）；
//  3. 菜单「配置与运维 9547 → 渠道分类 9576 + 按钮位 9577-9579」播种
//     （9576-9579 同在清场清单里，链序在其后）；
//  4. sys_role_menu 授权 admin。
//
// 推送规则的行数据不动：规则面改为目录驱动后，已有 8 行原样命中目录，
// 新加分类的行由保存/启停按需物化（见 service/site_rules.go）。
// 幂等：AutoMigrate、upsert、NOT EXISTS 授权。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1826000000000NasubChannelTypes)
}

const (
	nasubChannelTypeMenu    = 9576 // 渠道分类（页面）
	nasubChannelTypeBtnBase = 9577 // 渠道分类按钮位段
	nasubChannelTypeApiBase = 9626 // sys_api id 段
)

// nasubChannelTypeSeed 既有 8 类的播种清单：value 与旧白名单逐字一致，
// name 与原前端 i18n（nasub.modelConfig.types.*）逐字一致（zh/en 同值）。
var nasubChannelTypeSeed = []models.ChannelType{
	{Value: "anthropic", Name: "Anthropic", Sort: 1, Enabled: true},
	{Value: "openai", Name: "OpenAI", Sort: 2, Enabled: true},
	{Value: "ai_studio", Name: "Google AI Studio", Sort: 3, Enabled: true},
	{Value: "awsb", Name: "AWS Bedrock", Sort: 4, Enabled: true},
	{Value: "azure", Name: "Azure OpenAI", Sort: 5, Enabled: true},
	{Value: "azure_claude", Name: "Azure Claude", Sort: 6, Enabled: true},
	{Value: "vertexai", Name: "Vertex AI Gemini", Sort: 7, Enabled: true},
	{Value: "vertexai_claude", Name: "Vertex AI Claude", Sort: 8, Enabled: true},
}

func _1826000000000NasubChannelTypes(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&models.ChannelType{}); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		// ---- 1. 播种既有 8 类（value 幂等 upsert，管理页可再改名）----
		for i := range nasubChannelTypeSeed {
			var count int64
			if err := tx.Model(&models.ChannelType{}).
				Where("value = ?", nasubChannelTypeSeed[i].Value).Count(&count).Error; err != nil {
				return err
			}
			if count > 0 {
				if err := tx.Model(&models.ChannelType{}).
					Where("value = ?", nasubChannelTypeSeed[i].Value).
					Updates(map[string]interface{}{
						"name": nasubChannelTypeSeed[i].Name, "sort": nasubChannelTypeSeed[i].Sort,
					}).Error; err != nil {
					return err
				}
				continue
			}
			if err := tx.Create(&nasubChannelTypeSeed[i]).Error; err != nil {
				return err
			}
		}

		// ---- 2. 接口登记 ----
		apis := []adminmodels.SysApi{
			{Id: nasubChannelTypeApiBase, Handle: "go-admin/app/nasub/apis.ChannelTypes.List", Title: "渠道分类清单", Path: "/api/v1/nasub/channel-types", Type: "SYS", Action: "GET"},
			{Id: nasubChannelTypeApiBase + 1, Handle: "go-admin/app/nasub/apis.ChannelTypes.Add", Title: "新建渠道分类", Path: "/api/v1/nasub/channel-types", Type: "SYS", Action: "POST"},
			{Id: nasubChannelTypeApiBase + 2, Handle: "go-admin/app/nasub/apis.ChannelTypes.Update", Title: "修改渠道分类", Path: "/api/v1/nasub/channel-types/:id", Type: "SYS", Action: "PUT"},
			{Id: nasubChannelTypeApiBase + 3, Handle: "go-admin/app/nasub/apis.ChannelTypes.Status", Title: "渠道分类启停", Path: "/api/v1/nasub/channel-types/:id/status", Type: "SYS", Action: "POST"},
			// 推送规则启停改按 channelType 定位（行须已落库）：同 id 覆写
			// 1813000000000 播种的老路径
			{Id: 9605, Handle: "go-admin/app/nasub/apis.Sites.AddRule", Title: "添加站点推送规则", Path: "/api/v1/nasub/sites/:id/push-rules", Type: "SYS", Action: "POST"},
			{Id: 9606, Handle: "go-admin/app/nasub/apis.Sites.RuleStatus", Title: "推送规则启停", Path: "/api/v1/nasub/sites/:id/push-rules/status", Type: "SYS", Action: "POST"},
			{Id: nasubChannelTypeApiBase + 4, Handle: "go-admin/app/nasub/apis.Sites.SiteModels", Title: "站点可用模型", Path: "/api/v1/nasub/sites/:id/models", Type: "SYS", Action: "GET"},
			{Id: nasubChannelTypeApiBase + 4, Handle: "go-admin/app/nasub/apis.Sites.UpdateRule", Title: "修改站点推送规则", Path: "/api/v1/nasub/sites/:id/push-rules/:rid", Type: "SYS", Action: "PUT"},
		}
		for i := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", apis[i].Id, &apis[i]); err != nil {
				return err
			}
		}

		// ---- 3. 菜单：「配置与运维 9547 → 渠道分类 9576 + 按钮位」----
		menu := func(m adminmodels.SysMenu) error {
			return upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", m.MenuId, &m)
		}
		page := adminmodels.SysMenu{MenuId: nasubChannelTypeMenu, MenuName: "NaSubAdminChannelTypes",
			Title: "渠道分类", Icon: "tree-table", Path: "/nasub/admin/channel-types",
			Paths:    "/0/" + strconv.Itoa(nasubAdminOpsDir) + "/" + strconv.Itoa(nasubChannelTypeMenu),
			MenuType: "C", ParentId: nasubAdminOpsDir, Component: "/nasub/admin/channel-types/index",
			Sort: 11, Visible: "0", IsFrame: "1"}
		if err := menu(page); err != nil {
			return err
		}
		buttons := []adminmodels.SysMenu{
			{MenuId: nasubChannelTypeBtnBase, MenuName: "NaSubChannelTypesAdd", Title: "添加", MenuType: "F", ParentId: nasubChannelTypeMenu, Permission: "nasub:channelTypes:add", Sort: 1, Visible: "0", IsFrame: "1"},
			{MenuId: nasubChannelTypeBtnBase + 1, MenuName: "NaSubChannelTypesEdit", Title: "编辑", MenuType: "F", ParentId: nasubChannelTypeMenu, Permission: "nasub:channelTypes:edit", Sort: 2, Visible: "0", IsFrame: "1"},
			{MenuId: nasubChannelTypeBtnBase + 2, MenuName: "NaSubChannelTypesStatus", Title: "启停", MenuType: "F", ParentId: nasubChannelTypeMenu, Permission: "nasub:channelTypes:status", Sort: 3, Visible: "0", IsFrame: "1"},
		}
		for i := range buttons {
			buttons[i].Paths = page.Paths + "/" + strconv.Itoa(buttons[i].MenuId)
			if err := menu(buttons[i]); err != nil {
				return err
			}
		}

		// ---- 4. 授权：菜单与按钮位授 admin（admin 账号豁免 Enforce）----
		var admin adminmodels.SysRole
		if err := tx.Where("role_key = ?", "admin").First(&admin).Error; err != nil {
			return err // 基础种子必然建 admin 角色；缺角色说明库未初始化
		}
		menuIDs := []int{page.MenuId, buttons[0].MenuId, buttons[1].MenuId, buttons[2].MenuId}
		for _, id := range menuIDs {
			if err := tx.Exec(
				"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
				admin.RoleId, id, admin.RoleId, id).Error; err != nil {
				return err
			}
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
