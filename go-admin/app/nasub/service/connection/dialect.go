package connection

import (
	"fmt"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/newapi"
)

// DialectInfo is one entry of the pool-type registry: what the pool form's
// type dropdown offers, what it says about the dialect, and — the template
// side of the plug — which channel types its templates may pick. Adding a
// dialect = adding an entry here (plus the pieces buildPoolAPI documents).
type DialectInfo struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Note  string `json:"note"`
	// ChannelTypes 是该类型站点的模板可选渠道类型（new-api 渠道号）。
	// 模板表单据此按站点类型自动给出供应商清单（站点类型决定模板方式），
	// service 侧的模板校验也以这份为准。
	ChannelTypes []int `json:"channel_types"`
}

// dialectRegistry is the source of truth for the pool-type dropdown, in
// display order. newapi 是唯一内置方言：sub2api 与描述符框架已退役。
// Anything else is refused at save time — an unknown shape cannot be served.
var dialectRegistry = []DialectInfo{
	{
		ID:           "newapi",
		Label:        "NewAPI",
		Note:         "完整能力：上号 / 测试 / 多密钥；凭据为 登录用户名:密码（管理员账号）",
		ChannelTypes: models.AllowedChannelTypes,
	},
}

// Dialects is the registry snapshot for the pool form's dropdown.
func Dialects() []DialectInfo {
	return append([]DialectInfo(nil), dialectRegistry...)
}

// KnownDialect reports the id is in the registry. Pools saved with an unknown
// dialect are refused at save time.
func KnownDialect(id string) bool {
	for _, d := range dialectRegistry {
		if d.ID == id {
			return true
		}
	}
	return false
}

// TemplateTypesOf is the template policy of a dialect: the channel types its
// templates may offer, false when the dialect has no template mechanism at
// all (legacy rows of retired dialects). 渠道目标——推到哪个站点、用哪个
// 分组——随模板绑定的站点，经 PoolAPI.Groups 校验，方言无关。
func TemplateTypesOf(dialect string) ([]int, bool) {
	for _, d := range dialectRegistry {
		if d.ID == dialect {
			return d.ChannelTypes, true
		}
	}
	return nil, false
}

// buildPoolAPI is the dialect dispatch — the extension socket for pool types.
// new-api keeps the legacy client (byte-for-byte the behavior the business
// grew up with).
//
// 新增站点类型的完整步骤（扩展插口，四处各自独立、无隐藏耦合）：
//  1. 实现 newapi.PoolAPI（业务层只面向这个接口，15 个方法）；
//  2. 在 dialectRegistry 加一条（站点表单下拉 + 模板可选渠道类型）；
//  3. 视需要在 service 侧扩展模板策略（TemplateTypesOf 已随注册表生效）；
//  4. 前端在 CHANNEL_TYPE_CATALOG 补该类型的渠道 schema（go-admin-ui）。
func buildPoolAPI(base, secret string, c ConnConfig) (newapi.PoolAPI, error) {
	switch c.DialectName() {
	case "newapi":
		return newapi.NewClient(base, secret), nil
	default:
		return nil, fmt.Errorf("未知站点类型 %q（支持：NewAPI）", c.Dialect)
	}
}
