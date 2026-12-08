// Package models is the data layer of the nasub module, one file per table.
//
// Conventions (migration design doc §4.2): ordinary tables embed
// models.Model + ControlBy + ModelTime; the tables whose key is not a single
// auto-increment id (composite keys, a string key, the one-row brand) do not
// embed Model and are marked on each. JSON columns are json.RawMessage with
// type:json — the service layer validates before writing, because MySQL
// rejects an invalid JSON text outright. Money is decimal(18,6) read as
// float64: every figure is a quota-per-unit conversion, already an
// approximation in the source system. State-machine timestamps (leases,
// attempts, sync cursors) are Unix seconds rather than time.Time, so a zero
// value can mean "not set" on MySQL, which refuses a zero datetime.
package models

import (
	"encoding/json"

	"go-admin/common/models"
)

// Channel is one supplier-submitted channel. Id is the local id the whole
// system addresses a channel by, allocated from 10000 up so it can never be
// mistaken for a pool's own new-api id (the migration sets the
// AUTO_INCREMENT start; that is the red line, not a convention).
//
// Ownership (design doc A6): OwnerUserId is the one authority — the supplier
// who submitted it, or the admin who self-onboarded it (their own id; there
// is no "empty" owner). AdminId is the derived copy for the "own chain"
// queries: the owner's sys_user.create_by, or the owner themself when nobody
// created them. Transferring ownership is not supported.
//
// KeySealed is a relic of the pre-方案B storage: keys are no longer stored
// anywhere (they ride the submission to the pool and are gone), the column is
// kept only so the table shape is stable, always NULL — the worker nulls
// whatever an older build left behind. Spec is the channel's non-secret
// shape. Label is the supplier-chosen 标识 the pushed name is built from;
// Name is that generated name (label + timestamp + nonce) as new-api knows
// it. The Cached* columns are the merged snapshot the list page reads (D16),
// written by the worker's refresh pass — at most five minutes behind, nil
// before the first pass.
type Channel struct {
	models.Model
	OwnerUserId     int `gorm:"index"` // the supplier list's scope filter
	AdminId         int `gorm:"index"` // the admin "own chain" scope filter
	TemplateId      *int
	SupplyId        *int            `gorm:"index"` // 上传主表 (nasub_supply)：渠道必挂批次（无主表的存量已由迁移清理）；NULL 只在该批次行被硬删后出现
	Label           string          `gorm:"size:64"`
	Name            string          `gorm:"size:128"`
	Spec            json.RawMessage `gorm:"type:json"`
	KeySealed       []byte          // deprecated (方案 B): always NULL
	WantStatus      int             `` // 1 enabled, 2 disabled
	DeletedBy       int             // who soft-deleted; 0 = not (the marker is DeletedAt)
	CachedStatus    *int            ``
	CachedUsedQuota *float64        `gorm:"type:decimal(18,6)"`
	CachedUpdatedAt *int64          // Unix seconds of the snapshot
	// ModelsUpload 是上号时冻结的模型清单（请求模型 ∩ 命中模板模型的交集，
	// 模板顺序）：写入一次，SetKey 调整模型范围与同步链路都不碰它——「这条
	// 渠道上传了哪些模型」的权威答案。spec.models 与 models_synced 都是现值
	// 口径，会随编辑/同步走远；存量行（迁移前）为空，读侧回退 spec.models。
	ModelsUpload string `gorm:"type:text"`
	// ModelsSynced 是最近一次同步落库的模型现值（merged 口径，spec 优先）：
	// worker 快照轮与编辑后的 recache 刷新，空读保留旧值（与 cached_status
	// 的 0 同款语义）。空 = 从未同步过。
	ModelsSynced string `gorm:"type:text"`
	// 结算折扣不落在渠道/模板上：渠道按其模板绑定的「渠道分组」折扣计
	//（nasub_channel_group），供应商可按分组申请特殊折扣（nasub_rate_apply，管理
	// 员通过后生效）——生效价解析见 service/channels 的 EffectiveRates。
	// 旧 settle_rate 列由迁移删除。
	models.ControlBy
	models.ModelTime
}

func (*Channel) TableName() string    { return "nasub_channel" }
func (e *Channel) GetId() interface{} { return e.Id }

// PlacementState is where a channel stands on one pool. The pair
// (ChannelId, PoolId) is the key; there is no single-row id, hence no Model.
type PlacementState = string

const (
	PlacementPending = "pending"
	PlacementPushing = "pushing"
	PlacementCreated = "created"
	PlacementFailed  = "failed"
)

// ChannelPlacement is the push state machine of a channel on one pool
// (migrated unchanged in meaning from new-api-sub): State pending→pushing→
// created/failed, the three dirty flags mark a write that did not reach every
// pool yet, and NextAttemptAt doubles as the lease a pushing worker holds.
// Remark is the one-time marker the push looks the channel up by on the pool
// (idempotency: a lost response must not create the channel twice).
type ChannelPlacement struct {
	ChannelId        int    `gorm:"primaryKey"`
	PoolId           int64  `gorm:"primaryKey;index:idx_nasub_placement_pool_newapi,priority:1"`
	Seq              int    ``                                                        // template's pool order; lead pool = lowest live seq
	NewapiChannelId  *int   `gorm:"index:idx_nasub_placement_pool_newapi,priority:2"` // the pool's own id; set iff State is created
	State            string `gorm:"size:16;index"`
	Remark           string `gorm:"size:64"`
	Attempts         int    ``
	NextAttemptAt    int64  `gorm:"index"` // Unix seconds; also the 5-minute lease while pushing — the worker's claim scans on it
	AttemptStartedAt int64  // Unix seconds
	LastError        string `gorm:"size:512"`
	StatusDirty      bool
	ConfigDirty      bool
	KeysDirty        bool
	// KeyStaleAt 是「换钥未送达」的标记（Unix 秒，0 = 无）：带新密钥的修改没能
	// 送到这个站点，站点上跑的仍是上一把密钥。只由带密钥的修改写与清（送达
	// 即清）、创建成功清零——worker 的补推是不带密钥字段的 patch，补不上密钥，
	// 所以它永不动这一列，config_dirty 被补推清掉之后这个标记还在。方案 B 不
	// 存密钥，事后无法补推：处置只有重新提交密钥；若因泄露换钥，旧钥在这个
	// 站点一直有效——它是唯一同时是安全敞口的同步问题（StaleKeyHint）。
	KeyStaleAt int64
	// KeyStaleStopped 是「旧钥投放已停」的标记（Unix 秒，0 = 未停）：站点
	// 恢复可达后，带 key_stale_at 的投放不允许再带着旧密钥恢复服务——
	// 恢复轮把该投放停掉（worker 的 stopStaleKeys，方案决策点 D3C）并记下
	// 时刻。重新提交密钥送达该站（MarkKeyRotation fresh）即清零，并按
	// want_status 重新收敛启停。与 key_stale_at 一样，只由密钥链路写与清。
	KeyStaleStopped int64
	// Abandoned 是补推放弃的终态标记（GiveUpDirty 置位，MarkDirty 清零）：
	// 停泊投放的脏标志保留的是"与站点不一致"的事实，但不再代表一次在途
	// 的投递——派生口径（批次在途判据、承载判据、快照降级）必须把它排除，
	// 否则一个停泊渠道会永久钉死批次状态与快照（派生 SQL 把它当在途，批次
	// 翻不到终态、DemoteGoneStatuses 也不敢降级）。失联页照常展示
	// （LastError 与脏标志还在），运营 MarkDirty（重新编辑/启停）即清零再入队。
	Abandoned bool
	// ExternalNote 是最近一次站点带外改动的归因 JSON（操作人/动作/时间）：
	// 失联渠道页「来源」列的数据源；空 = 无带外改动记录。我方自己的推送
	// （审计操作者 == 池的 service_identity）不落此列。
	ExternalNote string          `gorm:"size:255"`
	StateJson    json.RawMessage `gorm:"type:json"` // cached channel row of pools without a database — here, of every pool
	StateAt      int64           // Unix seconds of the cache
	// StateHash 是 StateJson 的缓存指纹（CacheRowHash，FNV-64）：同步的
	// diff 落在这一列上——NULL = 从未缓存过（含迁移前的旧行），0 = 远端已
	// 消失（state_json 为 NULL），其余 = 行内容的哈希（按位重解释为有符号
	// int64 存储——sqlite 绑定不了高位为 1 的 uint64）。同步在事务里对着这
	// 列比对，重启后不重写、两个写者也不重复写同一份内容。
	StateHash *int64 `gorm:"type:bigint"`
	// cached_publication 是远端 other_info 里 supplier_publication 的单独留存：
	// 渠道被站点删除时同步会把 state_json 清 NULL（"gone"），最后一次上架状态
	// 靠这列在失联页明细继续显示。同步缓存时随 state_json 一并更新；消失时
	// 保留旧值。
	CachedPublication string `gorm:"type:text"`
	models.ControlBy
	models.ModelTime
}

func (*ChannelPlacement) TableName() string { return "nasub_channel_placement" }

// ControlBy semantics on this table: CreateBy is who submitted the channel;
// the worker's system-side updates leave UpdateBy at 0.
