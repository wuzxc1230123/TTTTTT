// aliases.go 把平台无关的领域类型/裁决框架接到 platform 包（2026-12-11
// 多平台骨架：领域类型迁入 service/platform，这里用类型别名保持全部既有
// 引用点——service 各 worker、测试、JSON 序列化——零改动；别名与原类型是
// 同一类型，errors.As / 字面量构造完全等价）。
//
// newapi 包现在的角色：newapi 平台的 SiteAPI 实现（Client）+ 平台描述符
// 注册 + 平台无关类型的兼容别名。
package newapi

import "go-admin/app/nasub/service/platform"

// ---- 会话持久化 ----

type SessionStore = platform.SessionStore

// ---- 渠道域 ----

type Extra = platform.Extra
type ChannelInput = platform.ChannelInput
type CreateRequest = platform.CreateRequest
type ListedChannel = platform.ListedChannel
type ListedChannelRow = platform.ListedChannelRow
type TestOptions = platform.TestOptions

// ---- 日志域 ----

type LogRow = platform.LogRow
type LogQuery = platform.LogQuery
type ExportStat = platform.ExportStat

// ---- 统计域 ----

type LogStat = platform.LogStat
type QuotaDataRow = platform.QuotaDataRow

// ---- 探针框架 ----

type ProbeResult = platform.ProbeResult
type ProbeGroup = platform.ProbeGroup
type ProbeReport = platform.ProbeReport
type ProbeRowSpec = platform.ProbeRowSpec

// Verdicts 逐组裁决（平台无关框架，实现在 platform 包）。
var Verdicts = platform.Verdicts

// probeGroupKeys 是 newapi 平台声明的能力组（顺序即组徽章展示顺序）。
var probeGroupKeys = []string{
	platform.ProbeGroupStatus,
	platform.ProbeGroupAuth,
	platform.ProbeGroupLogRead,
	platform.ProbeGroupCatalog,
	platform.ProbeGroupStateRead,
	platform.ProbeGroupBoard,
	platform.ProbeGroupPushWrite,
}
