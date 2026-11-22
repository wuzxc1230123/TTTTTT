package dial

// DialectInfo is one entry of the pool-type registry: what the pool form's
// type dropdown offers and what it says about the dialect's capabilities.
// Adding a dialect = adding an entry here (plus its preset/driver) — the
// form fills itself from this list, the frontend never hardcodes types.
type DialectInfo struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Note  string `json:"note"`
}

// dialectRegistry is the source of truth for the pool-type dropdown, in
// display order. Exactly two dialects are supported: new-api (the native
// one) and sub2api (the subscription gateway). Anything else is refused at
// save time — an unknown shape without a preset cannot be served.
var dialectRegistry = []DialectInfo{
	{
		ID:    "newapi",
		Label: "NewAPI",
		Note:  "完整能力：上号 / 测试 / 日志同步 / 多密钥；凭据为 登录用户名:密码（管理员账号）或 nap_ 个人访问令牌",
	},
	{
		ID:    "sub2api",
		Label: "Sub2API",
		Note:  "登录流 JWT（账号密码）；渠道 = 订阅账号；支持日志同步与美元消耗（美元原生计费）；密钥为 {\"username\",\"password\"} JSON",
	},
}

// Dialects is the registry snapshot for the pool form's dropdown.
func Dialects() []DialectInfo {
	return append([]DialectInfo(nil), dialectRegistry...)
}

// KnownDialect reports the id is in the registry. Pools saved with an unknown
// dialect are refused at save time.
func KnownDialect(id string) bool { return knownDialect(id) }

// knownDialect reports the id is in the registry.
func knownDialect(id string) bool {
	for _, d := range dialectRegistry {
		if d.ID == id {
			return true
		}
	}
	return false
}
