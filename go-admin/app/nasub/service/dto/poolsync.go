package dto

import "go-admin/app/nasub/models"

// SyncControlReq 是号池同步的设置体；BackfillDays 只在"从未跑过、现在
// 打开"时决定起点（poolsync.Set 的语义）。
type SyncControlReq struct {
	Id           int64 `uri:"id"`
	Enabled      bool  `json:"enabled"`
	IntervalS    int   `json:"interval_s"`
	WindowS      int   `json:"window_s"`
	MaxWindows   int   `json:"max_windows"`
	BackfillDays *int  `json:"backfill_days,omitempty"`
}

// SyncResetReq 清空并重新同步。
type SyncResetReq struct {
	Id           int64 `uri:"id"`
	BackfillDays *int  `json:"backfill_days,omitempty"`
}

// PoolSyncView 是同步面板看到的全部。
type PoolSyncView struct {
	models.PoolSync
	OpenConflicts int64 `json:"open_conflicts"`
}

// ConflictView 是一条同步冲突（open 优先，最新在前）。
type ConflictView = models.SyncConflict

// ConflictResolveReq 处理一条冲突。
type ConflictResolveReq struct {
	PoolId int64 `uri:"id"`
	Id     int64 `json:"id"`
}
