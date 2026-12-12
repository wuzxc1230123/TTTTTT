package dto

// SiteGetPageReq 站点列表搜索（服务端分页）：name 对站点名称模糊匹配；
// status 过滤启用状态（enabled/disabled），空 = 全部——页面默认传
// enabled（进页面先看在推送的站点）。
type SiteGetPageReq struct {
	Pagination `search:"-"`
	Name       string `form:"name"`
	Status     string `form:"status"` // enabled / disabled；空 = 全部
}

// SiteControl 新增/修改站点的表单。凭据按 platform 收敛：newapi_token 收
// Token（站点侧生成的访问令牌）；newapi_login 收 Username + Password（密码
// 可含冒号等任意字符）。修改时 Token/Username/Password 留空 = 保持原凭据；
// platform 落库即定——修改带与现值不同的 platform 会被拒绝。
type SiteControl struct {
	Name     string `json:"name"`
	BaseUrl  string `json:"baseUrl"`
	Platform string `json:"platform"`
	Token    string `json:"token"`
	Username string `json:"username"`
	Password string `json:"password"`
	// Modules 是可选模块 API 的启用键集（models.SiteModule* 白名单）：探针
	// 只测启用组、运行时只调启用模块；空 = 全开。结算方式有硬约束——
	// log 必含 logRead、quota_daily 必含 stateRead（保存时复核）。
	Modules []string `json:"modules"`
	// SettleMode 结算方式（models.SettleMode*）：建站选定，修改带不同值
	// 会被拒绝——换方式须删站重加，基线才能落在添加时刻。
	SettleMode string `json:"settleMode"`
}

// SiteIdReq 定位一个站点（修改/启停/测试）。
type SiteIdReq struct {
	Id int `uri:"id"`
}

// SiteStatusReq 启停一个站点：enabled=false 立即退出推送目标清单。
type SiteStatusReq struct {
	Id      int  `uri:"id"`
	Enabled bool `json:"enabled"`
}

// SiteLogBackfillReq 站点日志回补：把同步欠账水位手工压回 from（unix 秒）
// ——同步窗口（[游标−重叠, now]）之外的迟到行（站点时钟回拨/备份恢复/
// 补录的历史用量）借现成的追账机制捞回。from 必须严格早于当前游标。
type SiteLogBackfillReq struct {
	Id   int   `uri:"id"`
	From int64 `json:"from"`
}

// SiteView 一行站点。凭据只报「已设置」，永不回显；updatedAt 是 unix 秒
// （前端 DateCell 渲染），updatedName 是写路径冗余的最近修改人。
type SiteView struct {
	Id            int      `json:"id"`
	Name          string   `json:"name"`
	BaseUrl       string   `json:"baseUrl"`
	Platform      string   `json:"platform"`
	Enabled       bool     `json:"enabled"`
	CredentialSet bool     `json:"credentialSet"`
	SettleMode    string   `json:"settleMode"`
	Modules       []string `json:"modules"` // 启用的可选模块键（展示用）
	UpdatedAt     int64    `json:"updatedAt"` // unix 秒
	UpdatedName   string   `json:"updatedName"`
}

// ---- 推送规则（每站点按渠道分类至多一条；表格按需添加，没添加的不显示）----

// SiteRuleModel 模型明细里的一行：逐模型折扣与启停的唯一定义处。enabled =
// 推送该模型并按 rate 结算；disabled = 不推送（原「不推模型」黑名单由它
// 接管）；不在明细里的模型按面值正常推送。
type SiteRuleModel struct {
	Model   string  `json:"model"`
	Rate    float64 `json:"rate"`
	Enabled bool    `json:"enabled"`
}

// SitePushRuleItem 一行已添加的推送规则。models 是模型明细（0~2，0.1 =
// 一折，1 = 面值），逐模型折扣与启停的唯一来源。
type SitePushRuleItem struct {
	Id          int             `json:"id"`
	ChannelType string          `json:"channelType"`
	GroupName   string          `json:"groupName"`
	Split       int             `json:"split"`
	Models      []SiteRuleModel `json:"models"`
	Enabled     bool            `json:"enabled"`
}

// SitePushRuleFields 添加与修改共用的字段包（分组/分流/模型明细），校验
// 口径一处收口。
type SitePushRuleFields struct {
	GroupName string          `json:"groupName"`
	Split     int             `json:"split"`
	Models    []SiteRuleModel `json:"models"`
}

// SitePushRuleAddReq 添加一条规则：channelType 须在启用目录内，且该站点
// 尚未添加过同分类（重复显式拒绝）；启用状态出厂为关闭。
type SitePushRuleAddReq struct {
	Id          int    `uri:"id"`
	ChannelType string `json:"channelType"`
	SitePushRuleFields
}

// SitePushRuleUpdateReq 修改一条已添加规则的字段（分类落库即定，不在表
// 单里）：按 (site_id, rid) 定位。
type SitePushRuleUpdateReq struct {
	Id  int `uri:"id"`
	Rid int `uri:"rid"`
	SitePushRuleFields
}

// SitePushRuleTypeStatusReq 启停某站点下一个分类的规则（channelType 定位，
// 行须已添加）。
type SitePushRuleTypeStatusReq struct {
	Id          int    `uri:"id"`
	ChannelType string `json:"channelType"`
	Enabled     bool   `json:"enabled"`
}

// SiteGroupsView 站点的上游分组（每次经站点凭据现场拉取）。
type SiteGroupsView struct {
	Groups []string `json:"groups"`
}

// SiteModelsView 站点登录账号可用的模型清单（实时拉取）。
type SiteModelsView struct {
	Models []string `json:"models"`
}
