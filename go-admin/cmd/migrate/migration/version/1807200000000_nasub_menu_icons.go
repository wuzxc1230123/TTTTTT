package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 菜单路标修正：侧边栏每个菜单的图标两两不同。1807000000000 分组后，后台
// 与工作台的同名分组互抄了图标（component/money/peoples 各两份），页面侧
// money 一对五，component/upload/chart/peoples 也各自成对——「总览与账户→
// 渠道管理→消费与结算」的分组路标立起来之后，同名图标让「我在哪一栏」反而
// 无法一眼分辨。
//
// 取向：分组目录沿用在用图标，重复的一方换成语义贴切的另一个；工作台
// 「渠道管理」9600 恢复种子原图标 shopping（1794997549100，regroup 时改抄
// 了后台的 component）。新图标全部取自 go-admin-ui/src/icons/svg 的既有
// 集合，并避开框架菜单在用的 api-server/user/tree-table/peoples/api-doc/
// system-tools 与固定路由「控制台」的 dashboard——换完后包括框架菜单在内
// 全部 M/C 图标不重复（1807200000000_test 里对整表做 GROUP BY 断言）。
//
// 只改 icon 列：menu_id、menu_name、title、path、component、visible 与
// sys_role_menu/casbin 授权面全部不动。幂等：等值 Updates，重放无差异。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1807200000000NasubMenuIcons)
}

// menuIconFixes 是 (menu_id → 新图标)。不在表里即沿用：9500 guide、
// 9545 component、9546 money、9547 tool、9501 international、9528 skill、
// 9531 clipboard、9536 link、9541 chart、9543 warning、9610 upload——
// 这些是各自图标当前的唯一持有者。
var menuIconFixes = []struct {
	id   int
	icon string
}{
	// 工作台侧分组：与后台同名分组错开
	{workspaceDir, "shopping"},            // 渠道管理：恢复种子原图标，component 让给后台 9545
	{nasubPortalBillingDir, "statistics"}, // 消费与结算：money 让给后台 9546
	{nasubPortalAccountDir, "eye-open"},   // 总览与账户：peoples 让给供应商管理侧

	// 后台页面
	{9510, "table"},         // 渠道管理：component 是 9545 目录的
	{9516, "people"},        // 供应商管理：与框架「角色管理」的 peoples 也错开
	{9520, "date-range"},    // 结账日志：按日流水
	{9522, "documentation"}, // 渠道模板（隐藏页）：list 让给 9601
	{9532, "signature"},     // 折扣审批：签批
	{9534, "add-db"},        // 上号：批量入库，upload 让给工作台 9610
	{9538, "tree"},          // 渠道分组：层级
	{9540, "network"},       // 代理池：guide 是 9500 目录的

	// 工作台页面
	{9601, "list"},       // 我的渠道：component 是 9545 的
	{9609, "time-range"}, // 结账记录：money 是 9546 的
	{9613, "form"},       // 折扣申请：申请单
	{9615, "monitor"},    // 请求日志：chart 让给后台 9541
	{9620, "vip"},        // 子供应商管理：总代名下管理的账号
}

func _1807200000000NasubMenuIcons(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		for _, f := range menuIconFixes {
			if err := tx.Model(&adminmodels.SysMenu{}).Where("menu_id = ?", f.id).
				Update("icon", f.icon).Error; err != nil {
				return err
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
