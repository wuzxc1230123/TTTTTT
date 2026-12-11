// site_api.go 是 newapi 平台的接入点：Client 实现 platform.SiteAPI 能力
// 接口（编译期断言盯住方法集），并注册两份平台描述符（newapi_token /
// newapi_login 的凭据槽 schema 与 adapter 构造器）。
//
// 新增一个对接平台的接入点（2026-12-11 多平台骨架，详见
// docs/07-站点对接.md 的「新增平台接入 SOP」）：
//  1. models/site.go 加平台常量并加入白名单；
//  2. service 层 buildCredential 加凭据形态校验（siteCredential 的 JSON
//     多字段可并存——FlowLink 式双凭据槽天然支持，密封格式零迁移）；
//  3. 在平台 adapter 包实现 platform.SiteAPI（端点语义不同的能力如实返
//     回不支持类错误），init 里 platform.Register 一份描述符（凭据槽
//     schema + 能力组声明 + Build 构造器）；
//  4. 前端站点表单加平台形态 + token 权限需求清单（group:read/log:read/
//     profile:read/渠道 CRUD——tokensupply 教训）。
//
// service 各 worker 只面向 platform.SiteAPI 编程——以上之外零改动。
package newapi

import (
	"strings"

	"go-admin/app/nasub/service/platform"
)

// Client 实现 SiteAPI 全部能力（编译期断言：方法集不一致立刻编译失败）。
var _ platform.SiteAPI = (*Client)(nil)

// 方法本体分布（接口锚点索引）：
//   Ping/Groups/UserModels/SessionJSON/SetSessionStore → client.go
//   UpdateChannel/SetKey/DeleteChannel/SetStatus/TestChannel/Channel/
//     ChannelPage/SetProxy → client_manage.go
//   CreateChannel/FindChannelByName → client_channel.go
//   StreamLogs/LogPage → logs.go
//   LogStat/QuotaData/SiteStatus → stats.go
//   StreamProbe/ProbeSkeleton/ProbeAll → probe.go

func init() {
	platform.Register(platform.PlatformDescriptor{
		Key: "newapi_token",
		Slots: []platform.CredentialSlot{
			{Key: "token", Required: true, Secret: true},
		},
		Capabilities: probeGroupKeys,
		Build: func(baseURL string, creds map[string]string, hooks platform.PlatformHooks) (platform.SiteAPI, error) {
			return NewTokenClient(baseURL, strings.TrimSpace(creds["token"])), nil
		},
	})
	platform.Register(platform.PlatformDescriptor{
		Key: "newapi_login",
		Slots: []platform.CredentialSlot{
			{Key: "username", Required: true},
			{Key: "password", Required: true, Secret: true},
		},
		Capabilities: probeGroupKeys,
		SessionStore: true,
		Build: func(baseURL string, creds map[string]string, hooks platform.PlatformHooks) (platform.SiteAPI, error) {
			cl := NewLoginClient(baseURL, creds["username"], creds["password"])
			// 登录类平台接会话持久化：探测/worker 建立的会话跨重启续链，
			// 不再每 15 分钟烧一个新登录会话。
			cl.SetSessionStore(hooks.SessionStore)
			return cl, nil
		},
	})
}
