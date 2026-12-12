package models

import (
	"go-admin/common/models"
)

// 渠道子表的状态机与调度边界：pending（待推/待重试）→ pushing（已认领，
// 租约靠 NextAttemptAt 兜底回收）→ created（站点已建成，NewapiChannelId
// 落值）/ failed（终态：确认被拒或重试耗尽）→ removed（已从站点撤下——
// 建成行走对账轮 DeleteChannel 后归入，撤下时还没建成的行就地归入；保留
// 行供日志归属与历史查询）。重试走 NextAttemptAt 的指数退避（1 分钟
// 起步封顶 1 小时），歧义结果保留冻结批次持续找回。ChannelName 是推送名「标签-
// 日期-时间-随机码」——随机段是站点侧按名找回的唯一锚。
//
// 生命周期四条脏标记（建站后的变更都靠它们驱动对账轮下发站点）：
// StatusDirty（停用/启用 → 渠道级 SetStatus，或聚批渠道上的逐钥摘出/
// 接回——见 Excluded）、KeysDirty（换钥 → SetKey）、ConfigDirty（配置
// 重推 → UpdateChannel）、WantDelete（撤下 → DeleteChannel）。回读面：
// CachedStatus/CachedUsedQuota/CachedUpdatedAt 是站点现状的快照
// （AutoDisabled/RemoteDeleted 是异常检测的结果），与本地意图
// （WantStatus）不一致即页面上点名。
const (
	SupplyKeyChannelPending = "pending"
	SupplyKeyChannelPushing = "pushing"
	SupplyKeyChannelCreated = "created"
	SupplyKeyChannelFailed  = "failed"
	SupplyKeyChannelRemoved = "removed"

	SupplyKeyChannelAttemptMax = 8   // 重试计数封顶，歧义创建仍保留恢复
	SupplyKeyChannelLeaseSec   = 300 // 认领租约：超时未归即由 sweep 收回
	SupplyKeyChannelBackoffMin = 60  // 退避基数（秒）
	SupplyKeyChannelBackoffMax = 3600

	// 站点渠道状态（new-api 口径）：1 启用 / 2 手动禁用 / 3 自动禁用。
	SiteChannelStatusEnabled  = 1
	SiteChannelStatusDisabled = 2
	SiteChannelStatusAuto     = 3

	StateReadHealthy  = "healthy"
	StateReadIdle     = "idle"
	StateReadDeepIdle = "deep_idle"
	StateReadProblem  = "problem"
	StateReadMoribund = "moribund"
	StateReadDead     = "dead"
)

// SupplyKeyChannel 是一把密钥在一个站点规则上的渠道任务（nasub_supply_key_
// channel，渠道子表）：主表一把密钥 × 上传时命中的每条「启用站点 × 启用
// 推送规则」一行。Group/Split/Models 在上传那一刻从规则冻结——规则之后
// 改动不追溯已排队的任务，与「折扣当场查、配置冻结推」的整体口径一致。
//
// Split 的计数单位是命中该规则的密钥（每把记 1，跨提交攒批，与一次提交
// 含几把无关）：(站点,规则) 下凑满冻结阈值的一整块才推——N 行合成站点上
// 一个多钥渠道（multi_to_single），同块各行共享 NewapiChannelId 与块首行
// 的 ChannelName（块配置整包沿用块首）；不足阈值的尾块留在 pending 攒着
// 等下一次钥匙到达凑满再冲。Split=1 一行一个单钥渠道，块即行本身。
type SupplyKeyChannel struct {
	Tpm int `gorm:"default:0"`
	Rpm int `gorm:"default:0"`
	// BaseURL 是该渠道的站点外呼地址冻结值（仅 awsb_proxy 这类「密钥行内
	// 带 Base URL」的分类落值；split 强制 1 保证一行一渠道一地址），其余
	// 分类留空 = 站点按自身主机调用。
	BaseURL string `gorm:"size:255;comment:冻结站点外呼地址(空=站点本机)"`
	// VertexRegion 是部署地区冻结值（仅 vertexai/vertexai_claude 落值，随
	// 渠道 other 下发）：纯区域字符串（全模型默认）或 JSON 形态
	// {"default":"global","模型":"区域"}（按模型专用区域），与 new-api
	// vertex 适配器 GetModelRegion 的口径一致。
	VertexRegion string `gorm:"size:512;comment:冻结部署地区(区域名或JSON,仅Vertex分类)"`
	// Proxy 是渠道外呼代理冻结值（提交级，可选）：随渠道 setting 的 proxy
	// 键下发，站点侧按它给该渠道出网；空 = 不带（站点默认直连）。
	Proxy string `gorm:"size:255;comment:冻结渠道外呼代理(空=不带)"`
	models.Model
	SupplyKeyId     int    `gorm:"index;comment:密钥ID"`
	SiteId          int    `gorm:"index;comment:站点ID"`
	RuleId          int    `gorm:"comment:推送规则ID"`
	ChannelType     string `gorm:"size:32;index;comment:渠道分类"`
	GroupName       string `gorm:"size:255;comment:冻结上游分组"`
	Priority        *int   `gorm:"comment:冻结渠道优先级(旧记录未采集)"`
	Weight          *int   `gorm:"comment:冻结渠道权重(旧记录未采集)"`
	Models          string `gorm:"type:text;comment:冻结推送模型JSON"`
	Split           int    `gorm:"default:1;comment:冻结分流阈值(每N把密钥一条渠道,跨提交攒批)"`
	State           string `gorm:"size:16;index;default:pending;comment:pending/pushing/created/failed/removed"`
	NewapiChannelId *int   `gorm:"comment:站点渠道ID"`
	ChannelName     string `gorm:"size:128;index;comment:站点侧推送名(唯一)"`
	Remark          string `gorm:"size:64;comment:站点侧备注 portal:u<id>:<rand>"`
	Attempts        int    `gorm:"default:0;comment:已试次数"`
	NextAttemptAt   int64  `gorm:"index;comment:下次可试时间(兼作租约)"`
	PushLeaseToken  string `gorm:"size:64;comment:推送认领令牌(防同秒双认领)"`
	PushBatchName   string `gorm:"size:128;not null;default:'';index;comment:外呼前冻结的批次名，重试不可重组"`
	StateScanToken  string `gorm:"size:64;not null;default:'';comment:最近已见的渠道扫描代际"`
	LastError       string `gorm:"size:512;comment:最近一次失败原因"`

	// ---- 生命周期对账（建站后的变更与站点现状）----
	WantStatus  int  `gorm:"default:1;comment:意图状态1启用/2停用"`
	StatusDirty bool `gorm:"index;comment:状态待下发"`
	// Excluded 是逐钥摘除标：true = 本钥已不在站点钥串里（聚批渠道的逐钥
	// 停用——停用=摘出，渠道与同伴密钥不受牵连；启用=接回）。对账轮按它
	// 重写钥串；换钥脏标记不落已摘行（钥不在站点，重推经接回时带上）。
	Excluded    bool `gorm:"default:false;comment:已摘出站点钥串(逐钥停用)"`
	KeysDirty   bool `gorm:"index;comment:换钥待下发"`
	ConfigDirty bool `gorm:"index;comment:配置待下发"`
	WantDelete  bool `gorm:"index;comment:待撤下"`
	// UpdateNextAt 是生命周期对账的认领租约/退避（与推送的 NextAttemptAt
	// 分列——两条流水线互不挤占）
	UpdateNextAt           int64  `gorm:"index;comment:生命周期对账租约/退避"`
	UpdateLeaseToken       string `gorm:"size:64;comment:生命周期对账认领令牌"`
	CachedStatus           int    `gorm:"default:0;comment:站点侧状态快照0未知/1/2/3"`
	CachedUsedQuota        int64  `gorm:"comment:站点侧用量快照"`
	CachedUpdatedAt        int64  `gorm:"comment:站点侧快照时间"`
	RemoteDeleted          bool   `gorm:"comment:站点侧已删除"`
	StateReadStatus        string `gorm:"size:16;not null;default:healthy;index;comment:渠道状态回读阶梯状态"`
	StateReadChangedAt     int64  `gorm:"not null;default:0;comment:回读阶梯状态进入时间"`
	StateSnapshotChangedAt int64  `gorm:"not null;default:0;comment:最近一次远端快照变化时间"`
	StateReadErrorSince    int64  `gorm:"not null;default:0;comment:连续回读错误开始时间"`
	Abandoned              bool   `gorm:"comment:已撤下(行保留供日志归属)"`
	models.ModelTime
}

func (*SupplyKeyChannel) TableName() string    { return "nasub_supply_key_channel" }
func (e *SupplyKeyChannel) GetId() interface{} { return e.Id }

// ChannelStateScanSeen is the durable per-site channel-ID set observed in the
// current full readback generation. Keeping scan membership outside channel
// rows lets unchanged snapshots avoid database writes while still allowing a
// completed scan to prove remote deletion.
type ChannelStateScanSeen struct {
	SiteId    int64  `gorm:"primaryKey;autoIncrement:false;type:int"`
	ChannelId int    `gorm:"primaryKey;autoIncrement:false;type:int"`
	ScanToken string `gorm:"size:64;not null;index"`
	SeenAt    int64  `gorm:"not null"`
}

func (*ChannelStateScanSeen) TableName() string { return "nasub_channel_state_scan_seen" }
