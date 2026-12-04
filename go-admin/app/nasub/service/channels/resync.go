package channels

import (
	"context"
	"errors"
	"net/http"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/audit"
)

// 全量复刻（一次性批量回读）：管理员触发，worker 的复刻执行器按站点×页
// 批量把远端渠道行（状态 + 消耗）刷进快照列与投放缓存。这一层只管任务
// 台账（nasub_resync_job）——同一时刻一个任务，写入进程中断的残行到龄
// 作废，页级进度由执行器随时写回。

// ResyncStaleAfter 是一条 running 任务无执行器认领的宽限期：超过即视为
// 写入者中途死亡，任务作废（页级幂等，重跑无害）。
const ResyncStaleAfter = 30 * time.Minute

// ErrResyncBusy means a resync is already running (or a fresh one sits
// unclaimed): the caller surfaces 409 instead of queuing a second walker.
var ErrResyncBusy = errors.New("resync busy")

// RunningResyncJob answers the open job row, nil when none. The walker's
// ledger poll reads this.
func RunningResyncJob(ctx context.Context, orm *gorm.DB) (*models.ResyncJob, error) {
	var row models.ResyncJob
	if err := orm.WithContext(ctx).Where("state = ?", "running").Order("id DESC").First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &row, nil
}

// LatestResyncJob answers the newest job row (any state): the status poll
// shows the last run even after it finished.
func LatestResyncJob(ctx context.Context, orm *gorm.DB) (*models.ResyncJob, error) {
	var row models.ResyncJob
	if err := orm.WithContext(ctx).Order("id DESC").First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &row, nil
}

// StartResyncJob opens the one allowed running row. A stale running row (the
// writer died mid-run) is failed first so the next trigger can proceed; a
// fresh one refuses with ErrResyncBusy. The NOT EXISTS insert is the race
// guard: two admins clicking together yield one row.
func StartResyncJob(ctx context.Context, orm *gorm.DB, by int, byName string) (models.ResyncJob, error) {
	var job models.ResyncJob
	err := orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now := time.Now()
		if err := tx.Model(&models.ResyncJob{}).
			Where("state = ? AND started_at < ?", "running", now.Add(-ResyncStaleAfter).Unix()).
			Updates(map[string]any{"state": "failed", "error": "写入进程中断，任务作废（可重新触发）",
				"finished_at": now.Unix()}).Error; err != nil {
			return err
		}
		db := tx.Exec(`INSERT INTO nasub_resync_job (state, requested_by, requested_by_name, started_at, created_at, updated_at)
			SELECT ?, ?, ?, ?, ?, ? WHERE NOT EXISTS
			  (SELECT 1 FROM nasub_resync_job WHERE state = ? AND started_at >= ?)`,
			"running", by, byName, now.Unix(), now, now, "running", now.Add(-ResyncStaleAfter).Unix())
		if db.Error != nil {
			return db.Error
		}
		if db.RowsAffected == 0 {
			return ErrResyncBusy
		}
		return tx.Where("state = ? AND requested_by = ?", "running", by).Order("id DESC").First(&job).Error
	})
	return job, err
}

// ResyncProgress folds one finished page into the job row: the pool count
// (written once the walker knows it), the pages discovered so far, the
// tallies and the rows they carried. Best effort — progress is a display,
// not a fact the pipeline reads.
func ResyncProgress(ctx context.Context, orm *gorm.DB, jobID, pools, pages, done, failed, skipped int, refreshed int64) {
	if jobID <= 0 {
		return
	}
	_ = orm.WithContext(ctx).Exec(`UPDATE nasub_resync_job SET pools = ?, pages = ?, done_pages = ?, failed_pages = ?,
		skipped_pages = ?, refreshed = ?, updated_at = ? WHERE id = ?`,
		pools, pages, done, failed, skipped, refreshed, time.Now(), jobID).Error
}

// FinishResyncJob closes the row: done, or failed when nothing applied. Any
// other still-running row is garbage (Start refuses while one runs; a
// leftover can only be a lost race or a dead writer) — failed on the spot.
func FinishResyncJob(ctx context.Context, orm *gorm.DB, jobID int, state, errMsg string) {
	if jobID <= 0 {
		return
	}
	_ = orm.WithContext(ctx).Model(&models.ResyncJob{}).Where("id = ?", jobID).
		Updates(map[string]any{"state": state, "error": errMsg, "finished_at": time.Now().Unix()}).Error
	_ = orm.WithContext(ctx).Exec(`UPDATE nasub_resync_job SET state = 'failed', error = '被其他复刻任务覆盖',
		finished_at = ? WHERE state = 'running' AND id <> ?`, time.Now().Unix(), jobID).Error
}

// ResyncStart opens a run. Resync is site-wide infrastructure, not a data
// read: suppliers never see it, and only the all-data admin triggers.
func (s Service) ResyncStart(ctx context.Context, c Caller, by int, byName string) (models.ResyncJob, error) {
	if c.Supplier || !c.AllData {
		return models.ResyncJob{}, errf(http.StatusForbidden, "仅全部数据管理员可触发全量复刻")
	}
	job, err := StartResyncJob(ctx, runtime.Orm(), by, byName)
	if errors.Is(err, ErrResyncBusy) {
		return job, errf(http.StatusConflict, "已有全量复刻在进行中")
	}
	if err != nil {
		return job, err
	}
	s.audit(ctx, by, byName, "channel.resync", 0, audit.Detail{"job_id": job.Id})
	return job, nil
}

// ResyncStatus answers the newest job row for the progress poll.
func (s Service) ResyncStatus(ctx context.Context, c Caller) (*models.ResyncJob, error) {
	if c.Supplier {
		return nil, errf(http.StatusForbidden, "无权查看全量复刻")
	}
	return LatestResyncJob(ctx, runtime.Orm())
}
