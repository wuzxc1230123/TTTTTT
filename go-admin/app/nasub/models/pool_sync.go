package models

import (
	"encoding/json"

	"go-admin/common/models"
)

// PoolSync is the log-sync control row and cursor of one pool: the only log
// channel there is (D6). WindowS/MaxWindows bound one run; Cursor is advanced
// by compare-and-swap only after the windows are stored. Paused holds why the
// sync stopped (a conflict kind, or an operator); empty means running.
// Everything timestamped is Unix seconds.
type PoolSync struct {
	PoolId       int64 `gorm:"primaryKey"`
	Enabled      bool
	IntervalS    int   `` // 30-3600
	WindowS      int   `` // 60-3600
	MaxWindows   int   `` // 1-60
	Cursor       int64 // Unix seconds
	MaxLogId     int64 // id-regression detector
	MaxLogAt     int64
	Paused       string `gorm:"size:32"`
	Failures     int    ``
	BackoffUntil int64
	LastRunAt    int64
	LastOkAt     int64
	LastError    string `gorm:"size:512"`
	LastRows     int    ``
	LastMs       int64
	RowsTotal    int64
	NewestLogAt  int64
	Groups       json.RawMessage `gorm:"type:json"` // group list cached off the management API
	ChannelsAt   int64           // when the channel cache was last refreshed
	models.ControlBy
	models.ModelTime
}

func (*PoolSync) TableName() string { return "nasub_pool_sync" }

// SyncConflict is one log the sync found it cannot place: the pool already
// has that log id with another fingerprint, or the ids went backwards, or the
// same request id turned up on another pool. The sync pauses the pool until
// somebody resolves this row. Resolved is the MySQL stand-in for the partial
// index "unresolved only" (B-level of the design's dialect notes).
type SyncConflict struct {
	models.Model
	PoolId     int64  `gorm:"index:idx_nasub_conflict_open,priority:1"`
	Kind       string `gorm:"size:32;index:idx_nasub_conflict_open,priority:2"`
	LogId      int64
	Detail     json.RawMessage `gorm:"type:json"`
	Count      int             ``
	FirstSeen  int64
	LastSeen   int64
	ResolvedBy int   // 0 = open
	ResolvedAt int64 // 0 = open
	Resolved   bool  `gorm:"index:idx_nasub_conflict_open,priority:3"`
	models.ControlBy
	models.ModelTime
}

func (*SyncConflict) TableName() string    { return "nasub_sync_conflict" }
func (e *SyncConflict) GetId() interface{} { return e.Id }
