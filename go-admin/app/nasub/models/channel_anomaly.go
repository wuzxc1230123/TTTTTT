package models

import (
	"go-admin/common/models"
)

// ChannelAnomaly is one 同步异常台账 row (nasub_channel_anomaly): the sync
// rounds watch every channel they touch and record what cannot be right —
// the site reporting less consumption than our last reading (消耗变少, the
// counter was reset or the channel was rebuilt out of band), or the site's
// model list holding models our configuration never granted (实际模型超出
// 配置范围). One row per distinct issue instance (the fingerprint pins
// channel+pool+kind+shape): a repeat round bumps Occurrences and LastSeenAt
// instead of spamming new rows.
//
// The name/group/pool/owner columns are snapshots taken at detection time —
// the row must stay self-contained (需要能找到问题在哪里) even after the
// channel is renamed, moved, or deleted; ChannelId/PoolId stay for joins.
// Detail is a JSON blob with the evidence: old/new quota, configured vs
// actual models and the extra set.
type ChannelAnomaly struct {
	models.Model
	ChannelId int `gorm:"index:idx_nasub_anomaly_chan_pool,priority:1"`
	PoolId    int64
	// Kind is the anomaly class — the closed set lives in the service
	// (channels.AnomalyQuotaDrop … AnomalyKeyStale: 消耗变少 / 站点模型超出
	// 配置 / 远端已删 / 换钥未送达)。同渠道同站点同类问题按指纹并成一行的历史。
	Kind string `gorm:"size:32;index:idx_nasub_anomaly_chan_pool,priority:2"`
	// Fingerprint is the dedup key (kind|channel|pool|shape, hashed): the
	// sync rounds run every few minutes and the same mismatch persists until
	// fixed — without it the台账 would grow one row per round.
	Fingerprint string `gorm:"size:64;uniqueIndex"`
	// ---- 快照列（发现时刻的定位信息，渠道改名/迁移/删除后仍可读）----
	ChannelName  string `gorm:"size:128"` // 站点上的推送名（标识-日期-时间-随机码）
	ChannelLabel string `gorm:"size:64"`  // 批次标识（提交时的种子）
	GroupName    string `gorm:"size:128"` // 渠道分组（spec 冻结）
	PoolName     string `gorm:"size:128"` // 站点名
	OwnerUserId  int    `gorm:"index"`    // 归属供应商（对应的人）
	OwnerName    string `gorm:"size:128"` // 归属人用户名快照
	AdminId      int    `gorm:"index"`    // 归属链管理员
	AdminName    string `gorm:"size:128"` // 管理员用户名快照
	// ---- 证据与计数 ----
	Detail      string `gorm:"type:text"` // JSON：old/new 消耗、configured/actual/extras 模型
	Occurrences int    // 同指纹累计出现次数（首次 = 1）
	FirstSeenAt int64  // 首次发现（unix 秒）
	LastSeenAt  int64  // 最近一次复现（unix 秒）
	models.ControlBy
	models.ModelTime
}

func (*ChannelAnomaly) TableName() string    { return "nasub_channel_anomaly" }
func (e *ChannelAnomaly) GetId() interface{} { return e.Id }
