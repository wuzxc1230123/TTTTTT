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

// 上传密钥上线（供应商工作台「渠道 · 上传密钥」页），五件事一次做全：
//
//  1. nasub_supply_key / nasub_supply_key_channel AutoMigrate（密钥主表与
//     渠道子表；AutoMigrate 幂等）；
//  2. nasub_channel_types 补 type_code 列（new-api 数字渠道类型码，推送
//     建渠道取它；0 = 未配置），六类既有映射播种（两个 *_claude 变体的
//     类型号随站点版本而异，留 0 由管理员在分类页补）；
//  3. sys_api 9636 登记（POST /api/v1/nasub/keys 上传端点——9626-9635
//     已被渠道分类与供应商取走）；
//  4. 菜单「渠道 9584（目录）→ 上传密钥 9585 + 按钮位 9586」播种——
//     nasub 菜单段 9500-9546 与 9552-9563 已占，9584 起是第一个空闲段
//     （9577-9583 是渠道分类与供应商的按钮位）；
//  5. sys_role_menu 授权「供应商」「子供应商」两角色（本页的需求口径：
//     只有供应商与子供应商可见——admin 不授，也不走 1827 的「角色管理页
//     配」留白）；两角色若未播种（迁移链未跑全），NOT EXISTS 插入零行
//     幂等通过，角色管理页可后补。
//
// 幂等：AutoMigrate、类型码 WHERE type_code=0 条件更新、upsert、NOT EXISTS 授权。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1831000000000NasubUploadKeys)
}

const (
	nasubChannelDir      = 9584 // 渠道目录（M）
	nasubUploadKeysMenu  = 9585 // 上传密钥（页面）
	nasubUploadKeysBtn   = 9586 // 上传按钮位
	nasubSupplyKeysApi   = 9636 // sys_api id：上传端点
)

// nasubTypeCodeSeed 六类既有分类的类型码：值与 new-api 主线渠道类型一致
// （OpenAI 1 / Azure OpenAI 3 / Anthropic 14 / Gemini(AI Studio) 24 /
// AWS 33 / Vertex AI 41）。只补 0 行——管理员改过的码不动。
var nasubTypeCodeSeed = []struct {
	Value string
	Code  int
}{
	{Value: "openai", Code: 1},
	{Value: "azure", Code: 3},
	{Value: "anthropic", Code: 14},
	{Value: "ai_studio", Code: 24},
	{Value: "awsb", Code: 33},
	{Value: "vertexai", Code: 41},
}

func _1831000000000NasubUploadKeys(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(
		&models.SupplyKey{}, &models.SupplyKeyChannel{}, &models.ChannelType{},
	); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		// ---- 1. 类型码播种（只补 0 行，管理员改过的不动）----
		for i := range nasubTypeCodeSeed {
			if err := tx.Model(&models.ChannelType{}).
				Where("value = ? AND (type_code IS NULL OR type_code = 0)", nasubTypeCodeSeed[i].Value).
				Update("type_code", nasubTypeCodeSeed[i].Code).Error; err != nil {
				return err
			}
		}

		// ---- 2. 接口登记 ----
		apis := []adminmodels.SysApi{
			{Id: nasubSupplyKeysApi, Handle: "go-admin/app/nasub/apis.SupplyKeys.Create", Title: "上传密钥", Path: "/api/v1/nasub/keys", Type: "SYS", Action: "POST"},
		}
		for i := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", apis[i].Id, &apis[i]); err != nil {
				return err
			}
		}

		// ---- 3. 菜单：渠道目录 → 上传密钥 + 按钮位 ----
		dir := adminmodels.SysMenu{MenuId: nasubChannelDir, MenuName: "NaSubChannelDir",
			Title: "渠道", Icon: "swap", Path: "/nasub-channel",
			Paths:    "/0/" + strconv.Itoa(nasubChannelDir),
			MenuType: "M", ParentId: 0, Component: "Layout",
			Sort: 116, Visible: "0", IsFrame: "1"}
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", dir.MenuId, &dir); err != nil {
			return err
		}
		page := adminmodels.SysMenu{MenuId: nasubUploadKeysMenu, MenuName: "NaSubPortalUploadKeys",
			Title: "上传密钥", Icon: "key", Path: "/nasub/portal/upload-keys",
			Paths:    dir.Paths + "/" + strconv.Itoa(nasubUploadKeysMenu),
			MenuType: "C", ParentId: nasubChannelDir, Component: "/nasub/portal/upload-keys/index",
			Sort: 1, Visible: "0", IsFrame: "1"}
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", page.MenuId, &page); err != nil {
			return err
		}
		button := adminmodels.SysMenu{MenuId: nasubUploadKeysBtn, MenuName: "NaSubSupplyKeysAdd",
			Title: "上传", MenuType: "F", ParentId: nasubUploadKeysMenu,
			Permission: "nasub:supplyKeys:add", Sort: 1, Visible: "0", IsFrame: "1"}
		button.Paths = page.Paths + "/" + strconv.Itoa(button.MenuId)
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", button.MenuId, &button); err != nil {
			return err
		}

		// ---- 4. 授权：菜单与按钮位授「供应商」「子供应商」两角色 ----
		// （admin 不授：本页只有供应商与子供应商可查看——需求的硬口径，
		// 后台管理侧看不到这棵菜单。）
		var roles []adminmodels.SysRole
		if err := tx.Where("role_key IN ?", []string{models.RoleKeyPortal, models.RoleKeyPortalSub}).
			Find(&roles).Error; err != nil {
			return err
		}
		for _, role := range roles {
			for _, id := range []int{dir.MenuId, page.MenuId, button.MenuId} {
				if err := tx.Exec(
					"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
					role.RoleId, id, role.RoleId, id).Error; err != nil {
					return err
				}
			}
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
