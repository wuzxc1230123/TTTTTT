// Package platform 是站点对接的平台抽象层：所有平台（newapi 及未来的
// fork/异构网关）共用的领域数据类型、SiteAPI 能力接口、平台描述符注册表
// 与探针裁决框架。service 各 worker 只面向本包的 SiteAPI 接口编程——新增
// 平台 = 在平台包里实现 SiteAPI + 注册一份 PlatformDescriptor，service 面
// 零改动。
//
// 领域类型自 newapi 包迁入（2026-12-11 多平台骨架），newapi 侧以类型别名
// （type LogRow = platform.LogRow）保持全部既有引用点零改动；两者是同一
// 类型，errors.As / JSON 序列化完全等价。
package platform

// ---- 日志域 ----

// LogRow is one log row of the site's admin list. ID 缺席的部署（如放
// ClickHouse 的）读作 0——同步侧用负的 content 哈希顶替。ChannelID 是站点
// 自己的渠道 id（JSON 键是 "channel"）。
type LogRow struct {
	ID               int64  `json:"id"`
	CreatedAt        int64  `json:"created_at"`
	Type             int    `json:"type"`
	Content          string `json:"content"`
	TokenName        string `json:"token_name"`
	ModelName        string `json:"model_name"`
	Quota            int64  `json:"quota"`
	PromptTokens     int64  `json:"prompt_tokens"`
	CompletionTokens int64  `json:"completion_tokens"`
	UseTime          int64  `json:"use_time"`
	IsStream         bool   `json:"is_stream"`
	ChannelID        int    `json:"channel"`
}

// LogQuery is one log search: Start/End are Unix seconds (End 0 = now),
// Type is the site's log type (0 = all, 2 = consume), Page is from 1.
type LogQuery struct {
	Type      int
	Start     int64
	End       int64
	ModelName string
	Page      int
	PageSize  int
}

// LogStat is the log-stat endpoint's answer: the summed consumed quota of the
// filter (consume logs only — failures cost nothing) and the site's rpm/tpm.
type LogStat struct {
	Quota int64 `json:"quota"`
	Rpm   int   `json:"rpm"`
	Tpm   int   `json:"tpm"`
}

// ExportStat is what a finished export says about itself. Lines is how many
// log lines were read; Reported is the count the final envelope claims, -1
// when the envelope carried none.
type ExportStat struct {
	Lines    int
	Reported int
}

// ---- 渠道域 ----

// ListedChannel is the one row the by-name lookups need: id and name.
type ListedChannel struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// ListedChannelRow is one row of the admin channel list with the fields the
// state reconciliation reads: id, name, status (1 enabled / 2 manually
// disabled / 3 automatically disabled) and the site's own used-quota counter.
type ListedChannelRow struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	Status    int    `json:"status"`
	UsedQuota int64  `json:"used_quota"`
}

// Extra is the passthrough channel fields of the channel create/update call.
// Tag 是上传标签（一次提交一枚，站点渠道的索引把手）。
type Extra struct {
	Tag string `json:"tag,omitempty"`
}

// ChannelInput is the channel object of the channel create call.
type ChannelInput struct {
	Setting string `json:"setting,omitempty"`
	// Other 是渠道的杂项配置：vertex 分类上是部署地区（纯区域字符串或
	// {"default":...,"模型":...} JSON，站点侧 GetModelRegion 解析）。
	Other string `json:"other,omitempty"`
	// ChannelType 是 nasub 渠道分类的 value（anthropic/openai/…）——平台
	// 中立词汇，service 层填充；各平台 adapter 在建渠道入口把它翻译成自
	// 家的原生渠道类型（newapi 是数字类型号，见 newapi 包的映射表）。
	ChannelType string `json:"-"`
	// Type 是 newapi 平台线上的数字渠道类型号：由 newapi adapter 查表填
	// 充，service 层不填；不上报时 omitempty 掉。
	Type     int    `json:"type,omitempty"`
	Key      string `json:"key"`
	Name     string `json:"name"`
	BaseURL  string `json:"base_url"`
	Models   string `json:"models"`
	Group    string `json:"group"`
	Priority int64  `json:"priority"`
	Weight   int    `json:"weight"`
	Status   int    `json:"status"`
	Remark   string `json:"remark"`
	Extra
}

// CreateRequest is the body of the channel create call. Mode is single (one
// channel, one key) or multi_to_single (one channel holding every key line,
// split by MultiKeyMode).
type CreateRequest struct {
	Mode         string       `json:"mode"`
	MultiKeyMode string       `json:"multi_key_mode,omitempty"`
	Channel      ChannelInput `json:"channel"`
}

// TestOptions are the optional parameters of a channel test.
type TestOptions struct {
	Model        string `json:"model"`
	EndpointType string `json:"endpoint_type"`
	Stream       bool   `json:"stream"`
}

// ---- 统计域 ----

// QuotaDataRow is one hour×model row of the site's usage aggregate:
// CreatedAt is the hour bucket's Unix seconds, the rest are that hour's sums.
type QuotaDataRow struct {
	CreatedAt           int64  `json:"created_at"`
	ModelName           string `json:"model_name"`
	Count               int64  `json:"count"`
	Quota               int64  `json:"quota"`
	TokenUsed           int64  `json:"token_used"`
	CacheReadTokens     int64  `json:"cache_read_tokens"`
	CacheCreationTokens int64  `json:"cache_creation_tokens"`
}

// ---- 会话持久化 ----

// SessionStore persists a login session outside the process. JSON in, JSON
// out — the transport stays dumb; the caller seals at rest. The site caps
// concurrent login sessions per user, so every full login is permanent for a
// month: a persistent session keeps process restarts on the same session via
// the refresh chain.
type SessionStore struct {
	Load func() (string, bool) // the stored session JSON; ok=false = none yet
	Save func(json string) error
}
