package models

import (
	"go-admin/common/models"
)

// 渠道预警台账（nasub_key_anomaly）：推送/回读/生命周期轮在检测点把「不能
// 对」的事写成台账行——一行 = 一个问题实例（指纹去重，复现只涨次数与最近
// 时间，台账不被同一问题每轮刷满）。快照列在发现时刻定格，渠道改名、迁移、
// 撤下后这行仍能独立回答「问题在哪里」。条件消失由恢复扫描置 resolved_at
// 销警（null = 活跃），历史行保留可查。
//
// 与失联渠道页（service.LostSourceExpr，live 对账）的关系：失联页答「现在
// 有什么不一致」——一切正常时为空；预警页答「什么时候开始、复现多少次、
// 是否平息」——检测点触发、worker 写入、页面只读。
type KeyAnomaly struct {
	models.Model
	// Kind 是预警类别的封闭集合（六档常量，见下方 KeyAnomaly*）：生命周期
	// 三档（站点已删 / 自动禁用 / 停用未生效）、推送两档（推送未收口 / 变更
	// 未送达）、站点一档（回读异常）。类别比 Kind 粗一档，由 Kind 派生不落库。
	Kind string `gorm:"size:32;index;comment:预警类别档位"`
	// Fingerprint 是去重键（kind|row|shape 哈希）：同渠道同类问题并成一行的
	// 历史——回读每 120s 一轮，不去重台账会被同一问题刷满。
	Fingerprint string `gorm:"size:64;uniqueIndex"`
	// ---- 快照列（发现时刻的定位信息）----
	RowId           int    `gorm:"index;comment:渠道子表行ID"`
	SupplyKeyId     int    `gorm:"index;comment:密钥ID"`
	SiteId          int    `gorm:"comment:站点ID"`
	SiteName        string `gorm:"size:128;comment:站点名快照"`
	ChannelName     string `gorm:"size:128;comment:推送名快照"`
	Label           string `gorm:"size:64;comment:提交标签快照"`
	ChannelType     string `gorm:"size:32;comment:渠道分类快照"`
	OwnerUserId     int    `gorm:"comment:归属供应商用户ID"`
	OwnerName       string `gorm:"size:128;comment:归属人用户名快照"`
	NewapiChannelId *int   `gorm:"comment:站点渠道ID快照"`
	// ---- 证据与计数 ----
	Detail string `gorm:"type:text;comment:JSON现场证据(last_error/attempts/意图与现状/阶梯档位)"`
	// Occurrences 是同指纹累计出现次数（首次 = 1）——推送 stuck 类的次数就
	// 是它挂了多少个扫描轮。
	Occurrences int
	FirstSeenAt int64 `gorm:"comment:首次发现(unix秒)"`
	LastSeenAt  int64 `gorm:"index;comment:最近复现(unix秒)"`
	ResolvedAt  int64 `gorm:"index;comment:销警时刻(unix秒,0=活跃)"`
	models.ModelTime
}

// 六档 kind（封闭集合）与类别派生：类别是页面的粗分组，由 Kind 派生不落库
// ——历史行无需回填，新增档位在 KeyAnomalyKindCategory 挂上类别即自动进过滤。
const (
	KeyAnomalyRemoteDeleted = "remote_deleted"  // 站点已删：回读完整翻完清单确认渠道行已不存在
	KeyAnomalyAutoDisabled  = "auto_disabled"   // 站点自动禁用：want=1 + 快照 3（上游测试失败）
	KeyAnomalyStillEnabled  = "still_enabled"   // 停用未生效：want=2 + 干净行快照仍启用（带外重开）
	KeyAnomalyPushStuck     = "push_stuck"      // 推送未收口：终态失败，或重试中超时（推送 stuck 阈值）
	KeyAnomalyDeliveryStuck = "delivery_stuck"  // 变更未送达：脏标志持续超时（送达 stuck 阈值）
	KeyAnomalySiteReadError = "site_read_error" // 站点回读异常：StateReadErrorSince 持续超时（problem 档）
	// KeyAnomalyPushAmbiguous 建渠道歧义：受理未回 id 且按名找回一直找不
	// 回，反复退避重试——可能已在站点建成（重试会建重复渠道），也可能真
	// 没建成；台账让人工去站点搜推送名裁决，而不是等无限重试自己收敛。
	KeyAnomalyPushAmbiguous = "push_ambiguous"
	// KeyAnomalySiteRetireResidual 换址残留：换址前旧站渠道删除失败（同实
	// 例换别名时旧渠道带着密钥继续服务、新地址的同步抄不回它的用量——静
	// 默漏账风险）。远端事实在换址后无法复核，本档位不进自动销警，人工
	// 核对旧站后显式处理。
	KeyAnomalySiteRetireResidual = "site_retire_residual"
)

// 类别（页面的粗分组）：生命周期 / 推送 / 站点。
const (
	KeyAnomalyCatLifecycle = "lifecycle"
	KeyAnomalyCatPush      = "push"
	KeyAnomalyCatSite      = "site"
)

// KeyAnomalyKindCategory 是 Kind → 类别的封闭映射；未知 Kind 读作 ""
// （页面显示 —，类别过滤匹配不到它）。
var KeyAnomalyKindCategory = map[string]string{
	KeyAnomalyRemoteDeleted:      KeyAnomalyCatLifecycle,
	KeyAnomalyAutoDisabled:       KeyAnomalyCatLifecycle,
	KeyAnomalyStillEnabled:       KeyAnomalyCatLifecycle,
	KeyAnomalyPushStuck:          KeyAnomalyCatPush,
	KeyAnomalyDeliveryStuck:      KeyAnomalyCatPush,
	KeyAnomalyPushAmbiguous:      KeyAnomalyCatPush,
	KeyAnomalySiteReadError:      KeyAnomalyCatSite,
	KeyAnomalySiteRetireResidual: KeyAnomalyCatSite,
}

func (*KeyAnomaly) TableName() string    { return "nasub_key_anomaly" }
func (e *KeyAnomaly) GetId() interface{} { return e.Id }
