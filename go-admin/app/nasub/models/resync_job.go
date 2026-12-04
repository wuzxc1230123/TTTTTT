package models

import (
	"go-admin/common/models"
)

// ResyncJob is one 全量复刻 run: an operator-triggered, one-shot bulk refresh
// of every created placement's remote row (status + used quota) into the
// snapshot columns and placement caches. The row is the job's ledger — the
// pages poll it for progress, and a writer that died mid-run leaves it
// stale-running for the service to reclaim. One at a time (the walker shares
// the push worker's per-site read budget; two concurrent resyncs would fight
// the same sites twice).
type ResyncJob struct {
	models.Model
	State string `gorm:"size:16;index"` // running | done | failed
	// Pools/Pages 是开始时的预估（站点数与远端总页数）；DonePages/
	// FailedPages/Refreshed 随每页落库一次，进度条轮询读的就是它们。
	Pools       int
	Pages       int
	DonePages   int
	FailedPages int
	// refreshed 避开 MySQL 8 的保留字 ROWS：已刷新的远端渠道行数（含未
	// 命中本地的）。
	Refreshed int64
	// SkippedPages：预算耗尽等暂时性原因主动放弃的页——不是失败，下一轮
	// 定期刷新自然补上；与 FailedPages（读了但报错）分开计数。
	SkippedPages int
	Error        string `gorm:"size:512"`
	RequestedBy  int
	RequestedByN string `gorm:"column:requested_by_name;size:128"`
	StartedAt    int64  // Unix 秒：也是 stale-running 的判定基准
	FinishedAt   int64
	models.ModelTime
}

func (*ResyncJob) TableName() string    { return "nasub_resync_job" }
func (e *ResyncJob) GetId() interface{} { return e.Id }
