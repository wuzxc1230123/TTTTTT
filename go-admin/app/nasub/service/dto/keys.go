package dto

// SupplyKeyCreateReq 上传密钥的表单：channelType 须在启用目录内；key 是
// 原始文本（single 整段一把，batch 逐行拆；awsb_proxy 行内联
// 「APIKey<空格|逗号>BaseURL」，BaseURL 走官方域白名单）；label 留空 =
// 服务端自动生成；group 是分组过滤（空 = 该分类全部接收分组，非空须在命
// 中规则的分组名单内）；models 是必填模型范围（至少一项，逐项须在
// 分类启用名单内——只能从启用站点启用的渠道的可推模型里选）；tpm/rpm 是
// TPM/RPM 速率保护上限（0 = 不限，随渠道 setting 冻结下发）；region 是
// 部署地区（仅 Vertex 分类接受：纯区域字符串 = 全模型默认，或 JSON 形态
// {"default":...,"模型":"区域"} = 按模型专用区域，随渠道 other 冻结下发）；
// proxy 是渠道外呼代理（可选，textarea 多行口径）：填 1 行 = 所有密钥共
// 用；填多行 = 与密钥逐行对应（行数须与密钥一致）；每行 http(s):// 或
// socks5(h)://host[:port]（可含账号密码），随渠道 setting 的 proxy 键冻结
// 下发，空 = 不带；remark 是
// 提交级元数据（落本系统，不进站点渠道）；requestId 是客户端幂
// 等键（UUID），重试重发靠它挡重复建行。
type SupplyKeyCreateReq struct {
	ChannelType string   `json:"channelType"`
	Label       string   `json:"label"`
	Group       string   `json:"group"`
	Models      []string `json:"models"`
	Tpm         int      `json:"tpm"`
	Rpm         int      `json:"rpm"`
	Region      string   `json:"region"`
	Proxy       string   `json:"proxy"`
	Remark      string   `json:"remark"`
	Mode        string   `json:"mode"` // single / batch
	Key         string   `json:"key"`
	RequestID   string   `json:"requestId"`
}

// SupplyKeyUploadOption 上号选项：一个「有启用站点 × 启用规则 × 有可推模
// 型」的 分类——上传页只显示接得了单的分类。groups 是全部命中规则的接收
// 分组并集（规则的逗号分组拆开、保序去重），models 是可推模型并集（目录
// 启用名单剔除各规则明细停用行，按目录序）。
type SupplyKeyUploadOption struct {
	Value  string   `json:"value"`
	Name   string   `json:"name"`
	Groups []string `json:"groups"`
	Models []string `json:"models"`
}

// SupplyKeyMatch 回执里一个命中的站点规则：keys 把密钥将在这个站点上按
// split 聚批建渠道，models 是冻结的推送模型数（名单 JSON 的行数）。
type SupplyKeyMatch struct {
	SiteId   int    `json:"siteId"`
	SiteName string `json:"siteName"`
	Group    string `json:"group"`
	Split    int    `json:"split"`
	Models   int    `json:"models"`
	Keys     int    `json:"keys"`
}

// SupplyKeySkip 回执里一个被排除的站点：该分类下有规则行但没接单——
// 规则未启用 / 模型明细为空。站点本身停用的不在此列（它从来不在目标里）。
type SupplyKeySkip struct {
	SiteId   int    `json:"siteId"`
	SiteName string `json:"siteName"`
	Reason   string `json:"reason"`
}

// SupplyKeyCreateResult 上传回执：提交口径 + 计划命中。推送是异步的——
// 本回执只说明「已排了哪些渠道任务」，渠道在各站点陆续建成后可见（本页
// 仅上传，不展示后续状态）。
type SupplyKeyCreateResult struct {
	Label    string           `json:"label"`
	Replayed bool             `json:"replayed"`
	KeyCount int              `json:"keyCount"`
	Tasks    int              `json:"tasks"`
	Matches  []SupplyKeyMatch `json:"matches"`
	Skipped  []SupplyKeySkip  `json:"skipped"`
}

// ---- 查询（列表与渠道子表明细）：只查自己的提交，密钥明文永不回显 ----

// SupplyKeyGetPageReq 密钥清单搜索（服务端分页）：默认只查自己的提交；
// family=true 放开到家族（自己 + 名下子供应商——子供应商管理弹窗用），
// owner 提交人 user id 在家族内精确收窄（0 = 全部），ownerName 提交人用
// 户名在家族内模糊收窄（后台供应商弹窗的委托查询用）。
type SupplyKeyGetPageReq struct {
	Pagination  `search:"-"`
	ChannelType string `form:"channelType"`
	Label       string `form:"label"`
	Owner       int    `form:"owner"`
	OwnerName   string `form:"ownerName"`
	Family      bool   `form:"family"`
	Status      int    `form:"status" binding:"omitempty,oneof=1 2"`
	TimeDesc    bool   `form:"timeDesc"`
	// start/end 时间范围（unix 秒，左闭右开，均可省）：批次「最后更新时
	// 间」窗口——密钥行与渠道子表行取大，与列表时间列同源
	Start int64 `form:"start"`
	End   int64 `form:"end"`
}

// AdminSupplyKeyGetPageReq 后台「密钥管理」清单搜索：工作台口径之上加
// 提交人用户名模糊过滤（owner）与状态过滤（1 启用 / 2 停用，批内任一密
// 钥停用即整批算停用；空 = 全部）；start/end 时间范围同工作台口径（unix
// 秒，左闭右开，落在批次最后更新时间上）；可见域在路由层（SupplierGuard
// 挡供应商）。
type AdminSupplyKeyGetPageReq struct {
	IncludeChildren bool `form:"includeChildren"`
	OwnerId         int  `form:"ownerId" binding:"omitempty,min=1"`
	Pagination      `search:"-"`
	ChannelType     string `form:"channelType"`
	Label           string `form:"label"`
	Owner           string `form:"owner"`
	Status          int    `form:"status" binding:"omitempty,oneof=1 2"`
	Start           int64  `form:"start"`
	End             int64  `form:"end"`
}

// SupplyKeyItem 一行提交（按 submit_id 聚合）：标签、分类、密钥数、渠道
// 任务的推进计数与用量聚合（同步抄回的消费日志汇总）。
type SupplyKeyItem struct {
	KeysMasked   []string `json:"keysMasked"`
	PushModels   []string `json:"pushModels"`
	SubmitId     string   `json:"submitId"`
	Label        string   `json:"label"`
	ChannelType  string   `json:"channelType"`
	KeyCount     int      `json:"keyCount"`
	Tasks        int      `json:"tasks"`
	Pending      int      `json:"pending"`
	Pushed       int      `json:"created"`
	Failed       int      `json:"failed"`
	CreatedAt    int64    `json:"createdAt"`    // 首把密钥的落库时间（unix 秒）
	KeyUpdatedAt int64    `json:"keyUpdatedAt"` // 换钥时间（0 = 未换过）
	// UpdatedAt 是本批的最后更新时间（密钥主表行与渠道子表行取大，unix
	// 秒）——批次任何一动（停启/换钥/推进/对账）都算，清单的时间列按它
	// 说话
	UpdatedAt int64 `json:"updatedAt"`
	Status    int   `json:"status"` // 1 启用 / 2 停用（聚合口径：全批启用才算启用）
	// KeyIds 是本批密钥主表行的 id（生命周期操作定位用——一行一把密钥，
	// 停用/撤下等批量操作由前端按 ids 逐把下发）
	KeyIds []int `json:"keyIds"`

	LogCount             int64 `json:"logCount"`
	UsedPromptTokens     int64 `json:"usedPromptTokens"`
	UsedCompletionTokens int64 `json:"usedCompletionTokens"`
	UsedQuota            int64 `json:"usedQuota"` // 站点原始配额合计
	// ChannelUsedUsd 是名下渠道消耗的汇总（日志口径，与结算账单同源：
	// 请求日志按站点折美元后合计，180 秒同步一轮）。聚批渠道的用量在日志
	// 里按渠道归属，不会按行重复累计；日志保留 30 天，口径即近 30 天累计
	ChannelUsedUsd float64 `json:"channelUsedUsd"`

	OwnerUserId int    `json:"ownerUserId"` // 提交者用户 id（工作台恒为调用者家族，后台随行）
	OwnerName   string `json:"ownerName"`   // 提交人用户名（用户已删给 u<id>）
}

// AdminSupplyKeyItem 后台「密钥管理」一行：工作台聚合行的同款（提交人
// id/用户名已并入 SupplyKeyItem——两面清单同一份行形，这里保留类型名
// 供 handler 与前端各留自己的口径）。
type AdminSupplyKeyItem struct {
	SupplyKeyItem
}

// SupplyKeyChannelGetReq 定位一次提交的渠道子表明细：submitId 定位，
// state 过滤（pending/pushing/created/failed；空 = 全部），channelName/
// siteName/owner 模糊过滤，status 站点侧现状口径（1 启用 / 2 禁用，
// 与渠道管理同款；空 = 全部），start/end 时间范围（unix 秒，左闭右开，
// 落在渠道行 updated_at 上；0 = 不限）。
type SupplyKeyChannelGetReq struct {
	SubmitId    string `uri:"submitId"`
	State       string `form:"state"`
	ChannelName string `form:"channelName"`
	SiteName    string `form:"siteName"`
	Owner       string `form:"owner"`
	Status      string `form:"status"`
	Start       int64  `form:"start"`
	End         int64  `form:"end"`
	Pagination  `search:"-"`
}

// SupplyKeyChannelItem 一行渠道子表（一个密钥任务在一个站点上的现状）：
// 站点名实时 join，models 是冻结名单的模型个数；错误列已打码。
// cachedStatus 是站点侧现状快照（0 未知/1 启用/2 手动禁用/3 自动禁用），
// remoteDeleted = 站点侧已删除——本地意图与站点现状不一致即页面点名。
type SupplyKeyChannelItem struct {
	Id          int    `json:"id"`
	SupplyKeyId int    `json:"supplyKeyId"`
	SiteId      int    `json:"siteId"`
	SiteName    string `json:"siteName"`
	State       string `json:"state"`
	GroupName   string `json:"groupName"`
	Models      int    `json:"models"`
	// ModelNames 是冻结名单的模型名（模型测试弹窗的清单源；Models 是个数）
	ModelNames      []string `json:"modelNames,omitempty"`
	Split           int      `json:"split"`
	NewapiChannelId *int     `json:"newapiChannelId"`
	ChannelName     string   `json:"channelName"`
	Attempts        int      `json:"attempts"`
	LastError       string   `json:"lastError"`
	UpdatedAt       int64    `json:"updatedAt"` // unix 秒

	// KeyMasked 是本行密钥的脱敏展示（首 4 + **** + 尾 4）：明细弹窗给人
	// 对行用的，明文永不回显——解封失败留空（展示列不让坏数据炸掉清单）
	KeyMasked string `json:"keyMasked"`
	// ReqSuccess/ReqFailed 是本行站点渠道的请求成败计数（日志口径：消费
	// 日志数成功、错误日志数失败，保留期 30 天即统计窗口）；SuccessRate
	// 是百分数 0~100（两计数都为 0 时为 0，前端按总数显示 —）。聚批渠
	// 道共享站点渠道，行上的数与同伴行同值
	ReqSuccess  int64   `json:"reqSuccess"`
	ReqFailed   int64   `json:"reqFailed"`
	SuccessRate float64 `json:"successRate"`

	WantStatus      int    `json:"wantStatus"`
	StatusDirty     bool   `json:"statusDirty"`
	Excluded        bool   `json:"excluded"` // 已摘出站点钥串（聚批渠道的逐钥停用）
	KeysDirty       bool   `json:"keysDirty"`
	ConfigDirty     bool   `json:"configDirty"`
	CachedStatus    int    `json:"cachedStatus"`
	CachedUsedQuota int64  `json:"cachedUsedQuota"`
	StateReadStatus string `json:"stateReadStatus"`
	// UsedUsd 是该站点渠道的消耗折美元（日志口径：请求日志按 (站点, 渠道)
	// 聚合折算——日志同步每 180 秒一轮、与结算账单同源，本地账与站点日志
	// 逐行一致，消耗列因此永远对得上账单；站点自报的 channels.used_quota
	// 不被所有 new-api 版本维护，不作口径）。聚批渠道共享同一站点渠道，
	// 行上的数是整渠道的消耗（与同伴行同值）；日志保留 30 天，口径即近
	// 30 天累计
	UsedUsd       float64 `json:"usedUsd"`
	RemoteDeleted bool    `json:"remoteDeleted"`
}

// AdminSupplyKeyChannelGetReq 后台「渠道管理」的全局渠道搜索（服务端分
// 页）：跨提交跨站点的所有渠道行。state 过滤（五态；空 = 全部）、站点、
// 分类精确，渠道名/提交标签/站点名/供应商用户名模糊，status 站点侧现状
// 口径（1 启用 / 2 禁用 / 3 自动禁用），start/end 时间范围（unix 秒，左
// 闭右开，落在渠道行 updated_at 上；0 = 不限）。
type AdminSupplyKeyChannelGetReq struct {
	Status      string `form:"status"`
	SiteName    string `form:"siteName"`
	Identifier  string `form:"identifier"`
	State       string `form:"state"`
	SiteId      int    `form:"siteId"`
	ChannelType string `form:"channelType"`
	Label       string `form:"label"`
	ChannelName string `form:"channelName"`
	Owner       string `form:"owner"`
	Start       int64  `form:"start"`
	End         int64  `form:"end"`
	Pagination  `search:"-"`
}

// AdminSupplyKeyChannelItem 一行渠道 + 所属提交的定位：全局清单里每一行
// 都要能指回密钥管理页的那次提交（提交标签/提交人）。
type AdminSupplyKeyChannelItem struct {
	SupplyKeyChannelItem
	SubmitId  string `json:"submitId"`
	Label     string `json:"label"`     // 提交标签（批次名）
	OwnerName string `json:"ownerName"` // 提交人用户名（用户已删给 u<id>）
}

// AdminLostChannelGetReq 后台「失联渠道」的清单请求：筛选面与渠道管理
// 同族（供应商/标签/渠道名/站点名模糊、分类精确、时间范围落在渠道行
// updated_at），「状态」位由失联来源取代——页面上全部行都是异常行，
// 来源才是有意义的分面（空 = 全部来源）。
type AdminLostChannelGetReq struct {
	Source      string `form:"source"`
	SiteName    string `form:"siteName"`
	ChannelType string `form:"channelType"`
	Label       string `form:"label"`
	ChannelName string `form:"channelName"`
	Owner       string `form:"owner"`
	Start       int64  `form:"start"`
	End         int64  `form:"end"`
	Pagination  `search:"-"`
}

// AdminLostChannelItem 失联渠道行：渠道管理行形态 + 失联来源与快照
// 时间（站点现状列的判读依据——下发成功即时写快照，快照滞后只发生在
// 站点侧带外改动场景，正是本页要抓的东西）。
type AdminLostChannelItem struct {
	AdminSupplyKeyChannelItem
	// ChannelType 渠道分类冻结值（渠道管理页不展示，失联页分面用）
	ChannelType string `json:"channelType"`
	// LostSource 失联来源（六类，service 侧 LostSourceExpr 的归类）：
	// push_failed / push_retrying / remote_deleted / delivery_pending /
	// site_disabled / still_enabled
	LostSource string `json:"lostSource"`
	// CachedUpdatedAt 站点侧快照时间（unix 秒；0 = 从未回读到）
	CachedUpdatedAt int64 `json:"cachedUpdatedAt"`
}

// SupplyKeyLogGetReq 一次提交的请求日志搜索（服务端分页）：submitId 定位
// （提交须属于调用者），可选模型名过滤、站点过滤。
type SupplyKeyLogGetReq struct {
	SubmitId   string `uri:"submitId"`
	ModelName  string `form:"modelName"`
	SiteId     int    `form:"siteId"`
	Pagination `search:"-"`
}

// SupplyKeyLogItem 一行请求日志（一次成功请求的用量）：配额是站点原始
// 整数，quotaUsd 按站点的换算单位折算（站点未取过单位按 new-api 默认
// 500000）；聚批（split>1）的渠道整批记在批次首行——站点日志分不到单
// 把密钥。
type SupplyKeyLogItem struct {
	SiteName         string  `json:"siteName"`
	ModelName        string  `json:"modelName"`
	PromptTokens     int64   `json:"promptTokens"`
	CompletionTokens int64   `json:"completionTokens"`
	Quota            int64   `json:"quota"`
	QuotaUsd         float64 `json:"quotaUsd"`
	UseTime          int64   `json:"useTime"`
	CreatedAt        int64   `json:"createdAt"` // 站点请求时间（unix 秒）
}

// ---- 请求日志（全局平铺明细，续页游标）：与 SupplyKeyLogGetReq 的
// 分页形态刻意不同——日志表不给总数（数大范围的行数正是日志表不该跑的
// 查询），续页靠游标三件套。----

// AdminLogGetReq 全局请求日志搜索（两个入口共用：后台「请求日志」
// 与工作台「请求日志」）：start/end 必填（unix 秒，左闭右开），单次最多
// 30 天（同保留期）；label/channelName/siteName 模糊（批次标签/站点推送
// 名/站点名）、modelName 精确、channelType 分类（值或名称模糊）、owner
// 提交人 user id 精确（0 = 全部——工作台面在家族可见集内收窄，后台面全
// 库）；limit 默认 20、上限 200。
type AdminLogGetReq struct {
	FamilyOwner int    `form:"familyOwner"`
	ChannelType string `form:"channelType"`
	ChannelName string `form:"channelName"`
	SiteName    string `form:"siteName"`
	Supplier    string `form:"supplier"`
	Start       int64  `form:"start"`
	End         int64  `form:"end"`
	Label       string `form:"label"`
	ModelName   string `form:"modelName"`
	Owner       int    `form:"owner"`

	// 游标三件套 = 上一页最后一行的排序键（created_at/log_id/site_id 均
	// 倒序），第一页不带（0 值）。
	CursorAt     int64 `form:"cursorAt"`
	CursorLogId  int64 `form:"cursorLogId"`
	CursorSiteId int64 `form:"cursorSiteId"`

	Limit int `form:"limit"`
}

// AdminLogCursor 续页游标：排序键原样带回。
type AdminLogCursor struct {
	CreatedAt int64 `json:"createdAt"`
	LogId     int64 `json:"logId"`
	SiteId    int64 `json:"siteId"`
}

// AdminLogItem 一行有归属的消费日志（全局清单）：批次（标签/主表行）与
// 提交人随行——比密钥管理页按提交收窄的明细多了「这行属于谁」的定位；
// 渠道名/站点/分类随行——行上说得清这次请求打到了哪个站点的哪个渠道。
type AdminLogItem struct {
	PushModels         []string `json:"pushModels"`
	ChannelType        string   `json:"channelType"`
	ChannelTypeName    string   `json:"channelTypeName"`
	ChannelName        string   `json:"channelName"` // 站点侧推送名（渠道行不在了给空）
	OwnerIsSubSupplier bool     `json:"ownerIsSubSupplier"`
	SiteId             int64    `json:"siteId"`
	SiteName           string   `json:"siteName"`
	LogId              int64    `json:"logId"` // 站点日志 id（行身份，与 siteId/createdAt 构成幂等键）
	SupplyKeyId        int      `json:"supplyKeyId"`
	SupplyLabel        string   `json:"supplyLabel"`
	OwnerUserId        int      `json:"ownerUserId"`
	OwnerName          string   `json:"ownerName"` // 提交人用户名（用户已删给 u<id>）
	ModelName          string   `json:"modelName"`
	PromptTokens       int64    `json:"promptTokens"`
	CompletionTokens   int64    `json:"completionTokens"`
	Quota              int64    `json:"quota"` // 站点原始配额（不换算）
	QuotaUsd           float64  `json:"quotaUsd"`
	UseTime            int64    `json:"useTime"`
	CreatedAt          int64    `json:"createdAt"` // 站点请求时间（unix 秒）
}

// AdminLogPage 一页明细：时间倒序；next 为下一页游标（null = 没有了）。
type AdminLogPage struct {
	List []AdminLogItem  `json:"list"`
	Next *AdminLogCursor `json:"next"`
}

// FamilyMember 工作台调用者家族的一员：自己排首位，其后是名下子供应商。
// 「请求日志」「密钥管理」两页的提交人筛选项由它供给（子供应商的家族只
// 有自己，页面按此隐藏筛选项）。
type FamilyMember struct {
	UserId   int    `json:"userId"`
	Username string `json:"username"`
	Level    int    `json:"level"` // 1 供应商 / 3 子供应商（同 PortalProfile 的口径）
}

// ---- 生命周期（停用/启用、换钥、撤下、配置重推、渠道测试）：body 定
// 位（gin 同层只能有一个通配符——查询面已占 :submitId）----

// SupplyKeyStatusReq 停用/启用一把密钥：站点渠道同步 SetStatus（对账轮下发）。
type SupplyKeyStatusReq struct {
	Id      int  `json:"id"`
	Enabled bool `json:"enabled"`
}

// SupplyKeyChannelStatusReq 渠道管理页的行级停用/启用：一把密钥在一个站点
// 上的那一行（聚批渠道有同伴走摘钥/接回，独占渠道走渠道级 SetStatus，对
// 账轮下发）。
type SupplyKeyChannelStatusReq struct {
	Id      int  `json:"id"`
	Enabled bool `json:"enabled"`
}

// SupplyKeyContentReq 换钥：本地重封新钥 + 换钥时间，站点渠道 SetKey（对
// 账轮下发，聚批渠道整串重写）。
type SupplyKeyContentReq struct {
	Id  int    `json:"id"`
	Key string `json:"key"`
}

// SupplyKeyRowTestReq 测一个渠道子行（new-api 渠道测试，真实模型调用）。
// model 空 = 站点自选测试模型；指定则测指定模型（模型测试弹窗逐模型调用）。
type SupplyKeyRowTestReq struct {
	ChannelRowId int    `json:"channelRowId"`
	Model        string `json:"model"`
}

// SubmitTestStartReq 发起一轮提交级渠道测试（后台异步跑，start/status
// 两段式——单次调用最坏 120s，请求不等结果）。
type SubmitTestStartReq struct {
	SubmitId string `json:"submitId"`
}

// SubmitTestReport 一轮提交级测试的快照：只报成败——start 立即回骨架
// （Done=false 无结果），status 轮询到 Done=true 出结论，Ok=false 时 Msg
// 是失败原因（站点理由或传输错，失败是结果不是错误）。Target 是被挑中的
// 测试目标（站点名+脱敏钥，后端挑冻结名单最多的建成行），Seconds 是站点
// 报回的耗时（Done 前恒 0）。
type SubmitTestReport struct {
	TestId   string  `json:"testId"`
	SubmitId string  `json:"submitId"`
	Target   string  `json:"target"`
	Done     bool    `json:"done"`
	Ok       bool    `json:"ok"`
	Msg      string  `json:"msg"`
	Seconds  float64 `json:"seconds"`
}

// SupplyKeyItem 补充：状态与密钥行 id 清单（生命周期操作定位用——一行一
// 把密钥，批量操作由前端按 ids 逐把下发）。
