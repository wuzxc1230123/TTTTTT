package version

import (
	"fmt"
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 菜单细化分组（对照参考产品的四组式侧边栏）：此前后台「供货管理」9500
// 与工作台「供应商工作台」9600 各自平铺十几/六个页面，本迁移把两侧各拆成
// 三个顶层分组目录，页面所见与角色授权一个都不动——
//
//   - 页面（C）与其按钮位（F）的 menu_id、menu_name、component、sys_api、
//     casbin、sys_role_menu 全部原样，只改 parent_id / paths / sort；
//   - 9500/9600 原地改名复用（总览与账户 / 渠道管理），menu_name 不动
//     （keep-alive 与路由名不受影响）；
//   - 新目录按「持有其任一子页面的角色即持有目录」补 sys_role_menu，
//     NOT EXISTS 幂等，不新增任何页面对角色的可见性。
//
// 拆分后工作台不再是一个目录子树：门户各分组是顶层目录（9630/9631），
// MakeSupplier 的工作台边界改由 suppliers.workspaceSubtree 的根集合
// （9600/9630/9631）表达。同时注意：此后的「admin 全量固化」重放不得
// 再沿用 `paths NOT LIKE '/0/9600/%'` 这一个谓词圈定排除面——工作台页
// 已搬出该前缀，需按根集合排除（1800700000000/1801300000000 的写法
// 只在本次迁移之前的历史上成立）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1807000000000NasubMenuRegroup)
}

// 新分组目录。9545-9547 后台侧、9630/9631 工作台侧，均取空闲段
// （checksilent 的 menu-id-collision 按跨文件字面量计数，这些 id 此前
// 无任何文件播种）。
const (
	nasubAdminChannelDir  = 9545 // 渠道管理（后台）
	nasubAdminBillingDir  = 9546 // 消费与结算（后台）
	nasubAdminOpsDir      = 9547 // 配置与运维（后台）
	nasubPortalBillingDir = 9630 // 消费与结算（工作台）
	nasubPortalAccountDir = 9631 // 总览与账户（工作台）
)

func _1807000000000NasubMenuRegroup(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		dir := func(m adminmodels.SysMenu) error {
			return upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", m.MenuId, &m)
		}

		// ---- 1. 两个既有目录原地改名复用 ----
		// 9500「供货管理」→「总览与账户」，9600「供应商工作台」→「渠道管理」。
		// menu_name（NaSubAdmin/NaSubPortal）不动。
		renames := []struct {
			id    int
			title string
			icon  string
		}{
			{nasubAdminDirId, "总览与账户", "guide"},
			{workspaceDir, "渠道管理", "component"},
		}
		for _, r := range renames {
			if err := tx.Model(&adminmodels.SysMenu{}).Where("menu_id = ?", r.id).
				Updates(map[string]interface{}{"title": r.title, "icon": r.icon}).Error; err != nil {
				return err
			}
		}

		// ---- 2. 五个新分组目录 ----
		// sort 接在两个老目录（111/112）之后，后台 113-115、工作台 116/117；
		// 每侧的先后即参考稿的组序：总览与账户 → 渠道管理 → 消费与结算 → 配置与运维。
		if err := dir(adminmodels.SysMenu{MenuId: nasubAdminChannelDir, MenuName: "NaSubAdminChannelDir",
			Title: "渠道管理", Icon: "component", Path: "/nasub-channels", Paths: "/0/9545",
			MenuType: "M", ParentId: 0, Component: "Layout", Sort: 113, Visible: "0", IsFrame: "1"}); err != nil {
			return err
		}
		if err := dir(adminmodels.SysMenu{MenuId: nasubAdminBillingDir, MenuName: "NaSubAdminBillingDir",
			Title: "消费与结算", Icon: "money", Path: "/nasub-billing", Paths: "/0/9546",
			MenuType: "M", ParentId: 0, Component: "Layout", Sort: 114, Visible: "0", IsFrame: "1"}); err != nil {
			return err
		}
		if err := dir(adminmodels.SysMenu{MenuId: nasubAdminOpsDir, MenuName: "NaSubAdminOpsDir",
			Title: "配置与运维", Icon: "tool", Path: "/nasub-ops", Paths: "/0/9547",
			MenuType: "M", ParentId: 0, Component: "Layout", Sort: 115, Visible: "0", IsFrame: "1"}); err != nil {
			return err
		}
		if err := dir(adminmodels.SysMenu{MenuId: nasubPortalBillingDir, MenuName: "NaSubPortalBillingDir",
			Title: "消费与结算", Icon: "money", Path: "/portal-billing", Paths: "/0/9630",
			MenuType: "M", ParentId: 0, Component: "Layout", Sort: 116, Visible: "0", IsFrame: "1"}); err != nil {
			return err
		}
		if err := dir(adminmodels.SysMenu{MenuId: nasubPortalAccountDir, MenuName: "NaSubPortalAccountDir",
			Title: "总览与账户", Icon: "peoples", Path: "/portal-account", Paths: "/0/9631",
			MenuType: "M", ParentId: 0, Component: "Layout", Sort: 117, Visible: "0", IsFrame: "1"}); err != nil {
			return err
		}

		// ---- 3. 页面搬组：只动 parent_id / paths / sort ----
		// 组内排序从 1 起，沿旧 sort 的相对次序（站点管理曾与渠道管理分属
		// sort 1/2，此处按「配置与运维」内新次序重排）。
		pages := []struct {
			id, parent, sort int
		}{
			// 渠道管理（后台）：渠道本体、上号、分组；隐藏的渠道模板随行
			{9510, nasubAdminChannelDir, 1},
			{9534, nasubAdminChannelDir, 2},
			{9538, nasubAdminChannelDir, 3},
			{9522, nasubAdminChannelDir, 4}, // 渠道模板，visible=1 不显示
			// 消费与结算（后台）：结账日志、折扣审批、请求日志（使用明细）
			{9520, nasubAdminBillingDir, 1},
			{9532, nasubAdminBillingDir, 2},
			{9541, nasubAdminBillingDir, 3},
			// 配置与运维（后台）：模型配置、站点（NewAPI 实例）、代理池、
			// 失联渠道、同步异常、操作日志
			{9528, nasubAdminOpsDir, 1},
			{9501, nasubAdminOpsDir, 2},
			{9540, nasubAdminOpsDir, 3},
			{9536, nasubAdminOpsDir, 4},
			{9543, nasubAdminOpsDir, 5},
			{9531, nasubAdminOpsDir, 6},
			// 工作台：结账记录、折扣申请、请求日志 → 消费与结算
			{9609, nasubPortalBillingDir, 1},
			{9613, nasubPortalBillingDir, 2},
			{9615, nasubPortalBillingDir, 3},
			// 工作台：子供应商管理 → 总览与账户
			{9620, nasubPortalAccountDir, 1},
		}
		for _, p := range pages {
			if err := tx.Model(&adminmodels.SysMenu{}).Where("menu_id = ?", p.id).
				Updates(map[string]interface{}{
					"parent_id": p.parent,
					"paths":     fmt.Sprintf("/0/%d/%d", p.parent, p.id),
					"sort":      p.sort,
				}).Error; err != nil {
				return err
			}
		}

		// 搬动页面的按钮位：parent 不变（仍挂在各自页面下），只重写 paths
		// （物化路径里嵌着旧目录段）。
		buttons := []struct {
			id, page, parent int
		}{
			{9511, 9510, nasubAdminChannelDir},
			{9535, 9534, nasubAdminChannelDir},
			{9539, 9538, nasubAdminChannelDir},
			{9523, 9522, nasubAdminChannelDir},
			{9524, 9522, nasubAdminChannelDir},
			{9525, 9522, nasubAdminChannelDir},
			{9533, 9532, nasubAdminBillingDir},
			{9529, 9528, nasubAdminOpsDir},
			{9502, 9501, nasubAdminOpsDir},
			{9503, 9501, nasubAdminOpsDir},
			{9504, 9501, nasubAdminOpsDir},
			{9505, 9501, nasubAdminOpsDir},
			{9614, 9613, nasubPortalBillingDir},
			{9621, 9620, nasubPortalAccountDir},
		}
		for _, b := range buttons {
			if err := tx.Model(&adminmodels.SysMenu{}).Where("menu_id = ?", b.id).
				Update("paths", fmt.Sprintf("/0/%d/%d/%d", b.parent, b.page, b.id)).Error; err != nil {
				return err
			}
		}

		// 留在 9600 的两页重排组内次序（原 sort 0/1 的 0 起点收成 1/2），
		// 供应商管理与工作台两页的组内 sort 同步收拢。
		resorts := []struct {
			id, sort int
		}{
			{9610, 1}, // 添加供货
			{9601, 2}, // 我的渠道
			{9516, 1}, // 供应商管理（总览与账户）
		}
		for _, r := range resorts {
			if err := tx.Model(&adminmodels.SysMenu{}).Where("menu_id = ?", r.id).
				Update("sort", r.sort).Error; err != nil {
				return err
			}
		}

		// ---- 4. 新目录的角色授权：持有其任一子页面（C）的角色即持有目录 ----
		// 页面授权一行不动，目录跟着子页面走：admin 拿 9545-9547（重同步
		// 固化面里的页面都在）；工作台侧 9630 按 9609/9613/9615 的持有者
		// 落到三个角色，9631 只被总代拿到——子供应商管理（9620）自种子起
		// 就只授了 nasub_portal_master，普通供应商与子供应商的可见页面
		// 集合与分组前完全一致。
		dirGrants := []struct {
			dir   int
			pages []int
		}{
			{nasubAdminChannelDir, []int{9510, 9534, 9538, 9522}},
			{nasubAdminBillingDir, []int{9520, 9532, 9541}},
			{nasubAdminOpsDir, []int{9528, 9501, 9540, 9536, 9543, 9531}},
			{nasubPortalBillingDir, []int{9609, 9613, 9615}},
			{nasubPortalAccountDir, []int{9620}},
		}
		for _, g := range dirGrants {
			if err := tx.Exec(
				"INSERT INTO sys_role_menu (role_id, menu_id) "+
					"SELECT DISTINCT rm.role_id, ? FROM sys_role_menu rm "+
					"WHERE rm.menu_id IN (?) "+
					"AND NOT EXISTS (SELECT 1 FROM sys_role_menu x WHERE x.role_id = rm.role_id AND x.menu_id = ?)",
				g.dir, g.pages, g.dir).Error; err != nil {
				return err
			}
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
