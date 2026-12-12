// api.go 是 SiteAPI 能力接口——平台在用的全部站点接口收敛于这一个定义
// （2026-12-11 多平台骨架，用户口径「所有需要的接口放在一起」）。service
// 各 worker 只面向本接口编程；新增平台 = 实现 SiteAPI + 注册一份
// PlatformDescriptor，service 面零改动。
//
// 语义约定（实现者须知）：
//   - UpdateChannel/SetKey 的 PUT 是 patch 语义，省略字段保持原值；不要携
//     带 name（部分站点 fork 禁改渠道名）与 status（上游要求走独立路由）
//   - ChannelPage 的 total 为 -1 表示站点未报总数（调用方按「不满页」判窗尽）
//   - StreamLogs 遇到站点未提供导出接口时返回 ErrExportUnsupported（调用
//     方降级为 LogPage 分页清单）
//   - DeleteChannel 幂等：站点对不存在的 id 不报错
package platform

import "context"

// SiteAPI is one platform's site-facing API surface: every call the NASUB
// workers, syncs, board and probes make against a connected site. *newapi.
// Client is the first implementation; a new platform ships its own adapter
// implementing this interface.
type SiteAPI interface {
	// ---- 认证 / 会话 / 传输 ----

	// Ping verifies the credential can read channels — the minimal live
	// check used when saving/updating a site. 站点勾选了渠道读取模块时的
	// 保存探测；未勾选走 PingAuth（读渠道不在启用范围）。
	Ping(ctx context.Context) error
	// PingAuth verifies the credential authenticates via the lightest authed
	// profile read — the save-time live check for sites whose optional
	// modules exclude channel reads.
	PingAuth(ctx context.Context) error
	// SetProxy routes this client's calls through an egress proxy
	// (http/https CONNECT or socks5(h)).
	SetProxy(raw string) error
	// SessionJSON exports the login session for persistence (seal-at-rest);
	// ok=false for platforms/credentials without a session chain.
	SessionJSON() (string, bool)
	// SetSessionStore wires session persistence (login platforms only).
	SetSessionStore(s SessionStore)

	// ---- 推送写链路（keys_push worker 的真实闭环）----

	// CreateChannel adds a channel and returns its new id(s). No ids with a
	// nil error means the site accepted the request without reporting ids —
	// the caller recovers them via FindChannelByName.
	CreateChannel(ctx context.Context, req CreateRequest) ([]int, error)
	// FindChannelByName finds a channel by its (unique) push name — the
	// read-back that turns an ambiguous push into success or confirmed failure.
	FindChannelByName(ctx context.Context, name string) (id int, found bool, err error)
	// UpdateChannel patches models/priority (config re-push path).
	UpdateChannel(ctx context.Context, id int, name, models string, priority *int) error
	// SetKey patches a channel's key (key rotation path).
	SetKey(ctx context.Context, id int, key, name, models, tag string) error
	// SetStatus sets 1 (enabled) / 2 (manually disabled); changed is false
	// when the site reports nothing changed — callers read back via Channel.
	SetStatus(ctx context.Context, id, status int) (changed bool, err error)
	// DeleteChannel removes a channel; idempotent on missing ids.
	DeleteChannel(ctx context.Context, id int) error
	// Channel reads one channel's actual state (reconciliation read-back).
	Channel(ctx context.Context, id int) (ListedChannelRow, error)
	// ChannelPage reads one page of the admin channel list, newest id first,
	// with the window's total (-1 when the site does not report one).
	ChannelPage(ctx context.Context, page, pageSize int) ([]ListedChannelRow, int64, error)
	// TestChannel runs the site's own channel connectivity test. A failed
	// test (ok=false) is a result, not an error.
	TestChannel(ctx context.Context, id int, opts TestOptions) (ok bool, msg string, secs float64, err error)

	// ---- 日志读取（key_logs 同步：主备两路）----

	// StreamLogs streams the site's log rows in [start, end] via the export
	// endpoint, handing every row to fn. ErrExportUnsupported signals the
	// caller to fall back to LogPage.
	StreamLogs(ctx context.Context, start, end int64, fn func(LogRow) error) (ExportStat, error)
	// LogPage reads one page of the admin log list over [start, end]; total
	// is -1 when the site does not report one.
	LogPage(ctx context.Context, q LogQuery) ([]LogRow, int64, error)

	// ---- 统计 / 看板 / 结算对账 ----

	// LogStat sums a channel's consumed quota over the window, plus the
	// site's rpm/tpm.
	LogStat(ctx context.Context, channelID int, q LogQuery) (LogStat, error)
	// SiteStat is LogStat over the whole site (no channel filter).
	SiteStat(ctx context.Context, q LogQuery) (LogStat, error)
	// QuotaData reads the site's hour×model usage rows over a closed window.
	QuotaData(ctx context.Context, start, end int64) ([]QuotaDataRow, error)
	// SiteStatus reads the site's public status: quota_per_unit converts the
	// site's quota numbers into USD; version is informational.
	SiteStatus(ctx context.Context) (quotaPerUnit float64, version string, err error)

	// ---- 推送目录 ----

	// Groups lists the group names channels may be attached to（上游分组选
	// 项来源）。实现应自带降级链（如全量分组接口被 scope 拒绝时降级到账号
	// 可用分组）。
	Groups(ctx context.Context) ([]string, error)
	// UserModels lists the model names the account can use（模型明细与折扣
	// 的取数来源）。调用方在空名单时回退本地模型目录。
	UserModels(ctx context.Context) ([]string, error)

	// ---- 探针（每平台必须提供：探测=保证对接可运行）----

	// StreamProbe runs the platform's full probe, emitting each interface's
	// result row as it completes (async polling reads the progressive view)
	// and answering the whole report with per-group verdicts. modules 是站点
	// 勾选的可选模块键集（与探针能力组同字面）：勾了的组一定逐行探测（勾
	// 了就一定调用），未勾的组不进计划、不产生行、不调接口；nil = 全开
	// （存量路径与测试的缺省口径）。必要组（status/auth/pushWrite）不受
	// 影响，始终探测。
	StreamProbe(ctx context.Context, modules []string, emit func(ProbeResult)) *ProbeReport
	// ProbeSkeleton is the all-pending initial report the async start
	// answers immediately (rows in execution order), filtered by the same
	// module set as StreamProbe.
	ProbeSkeleton(modules []string) *ProbeReport
}
