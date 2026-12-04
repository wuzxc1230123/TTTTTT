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
	SupplyId        *int            `gorm:"index"` // 上传主表 (nasub_supply)：按模型交集匹配产生的子记录；旧路径 (AddSupplyDialog) 为 NULL
	Label           string          `gorm:"size:64"`
	Name            string          `gorm:"size:128"`
	Spec            json.RawMessage `gorm:"type:json"`
	KeySealed       []byte          // deprecated (方案 B): always NULL
	WantStatus      int             `` // 1 enabled, 2 disabled
	DeletedBy       int             // who soft-deleted; 0 = not (the marker is DeletedAt)
	CachedStatus    *int            ``
	CachedUsedQuota *float64        `gorm:"type:decimal(18,6)"`
	CachedUpdatedAt *int64          // Unix seconds of the snapshot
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
	StateJson        json.RawMessage `gorm:"type:json"` // cached channel row of pools without a database — here, of every pool
	StateAt          int64           // Unix seconds of the cache
	models.ControlBy
	models.ModelTime
}

func (*ChannelPlacement) TableName() string { return "nasub_channel_placement" }

// ControlBy semantics on this table: CreateBy is who submitted the channel;
// the worker's system-side updates leave UpdateBy at 0.
