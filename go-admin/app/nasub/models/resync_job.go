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
	State string `gorm:"size:16;index" json:"state"` // running | done | failed
	// Pools/Pages 是开始时的预估（站点数与远端总页数）；DonePages/
	// FailedPages/Refreshed 随每页落库一次，进度条轮询读的就是它们。
	// JSON 标签与前端 ResyncJob 接口（api/nasub/index.ts）对齐——历史版本
	// 无标签时接口吐 Go 风格字段名（DonePages），前端根本读不到进度。
	Pools       int   `json:"pools"`
	Pages       int   `json:"pages"`
	DonePages   int   `json:"done_pages"`
	FailedPages int   `json:"failed_pages"`
	// refreshed 避开 MySQL 8 的保留字 ROWS：已刷新的远端渠道行数（含未
	// 命中本地的）。
	Refreshed int64 `json:"refreshed"`
	// SkippedPages：预算耗尽等暂时性原因主动放弃的页——不是失败，下一轮
	// 定期刷新自然补上；与 FailedPages（读了但报错）分开计数。
	SkippedPages int `json:"skipped_pages"`
	Error        string `gorm:"size:512" json:"error"`
	// Orphans 是本轮清点出的站点孤儿（远端有、本地无归属，remark 带本系统
	// 创建标记）：JSON 数组 [{pool_id,id,name}]，OrphanCount 是未截断总数。
	// 明细不放 Error——那是 512 字符的列，孤儿一多写入即溢出（MySQL 严格
	// 模式直接报错，行卡 running）。前端失联渠道页读这两列展示。
	Orphans      string `gorm:"type:text" json:"orphans,omitempty"`
	OrphanCount  int    `json:"orphan_count"`
	RequestedBy  int    `json:"requested_by"`
	RequestedByN string `gorm:"column:requested_by_name;size:128" json:"requested_by_name"`
	StartedAt    int64  `json:"started_at"`  // Unix 秒：也是 stale-running 的判定基准
	FinishedAt   int64  `json:"finished_at"` // 0 = 未结束
	models.ModelTime
}

func (*ResyncJob) TableName() string    { return "nasub_resync_job" }
func (e *ResyncJob) GetId() interface{} { return e.Id }
