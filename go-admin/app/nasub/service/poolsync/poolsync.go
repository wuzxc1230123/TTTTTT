// Package poolsync is the gorm side of the log sync: the cursor row of each
// pool and the conflict queue the sync pauses on. Migrated from
// new-api-sub internal/store/sync.go, with the PostgreSQL partial index of
// open conflicts replaced by an explicit lookup — MySQL has no partial index,
// and the queue is small enough that one query costs nothing.
//
// Times are Unix seconds, 0 for never.
package poolsync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
)

// ErrNoSync means the pool has no sync row: nobody ever set one.
var ErrNoSync = errors.New("该号池从未配置过日志同步")

// ErrConflict means the sync changed meanwhile (paused, reset or moved by
// another worker); the window that lost the race does not count.
var ErrConflict = errors.New("sync cursor moved")

// MaxBackfillDays is the most a sync reaches back: older logs are past the
// retention of the sync store.
const MaxBackfillDays = 30

// Control is what an admin sets of a pool's log sync.
type Control struct {
	Enabled    bool `json:"enabled"`
	IntervalS  int  `json:"interval_s"`  // 30-3600
	WindowS    int  `json:"window_s"`    // 60-3600
	MaxWindows int  `json:"max_windows"` // 1-60
}

func clampControl(c Control) (Control, error) {
	if c.IntervalS < 30 {
		c.IntervalS = 30
	}
	if c.IntervalS > 3600 {
		c.IntervalS = 3600
	}
	if c.WindowS < 60 {
		c.WindowS = 60
	}
	if c.WindowS > 3600 {
		c.WindowS = 3600
	}
	if c.MaxWindows < 1 {
		c.MaxWindows = 1
	}
	if c.MaxWindows > 60 {
		c.MaxWindows = 60
	}
	return c, nil
}

// Due lists the syncs to run now: on, not paused, past their backoff and
// their interval since the last run. The whole table is a handful of rows, so
// the filtering runs here rather than in a dialect-specific expression.
func Due(ctx context.Context, orm *gorm.DB) ([]models.PoolSync, error) {
	var rows []models.PoolSync
	if err := orm.WithContext(ctx).Where("enabled = ?", true).Order("pool_id").Find(&rows).Error; err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	var out []models.PoolSync
	for _, ps := range rows {
		if ps.Paused != "" || ps.BackoffUntil > now {
			continue
		}
		if ps.LastRunAt != 0 && ps.LastRunAt+int64(ps.IntervalS) > now {
			continue
		}
		out = append(out, ps)
	}
	return out, nil
}

// Set stores c. The cursor of a sync that never ran starts backfillDays back,
// once it is on; one that ran goes on from where it is. The backoff ends:
// what made the runs fail may be exactly what was changed.
func Set(ctx context.Context, orm *gorm.DB, poolID int64, c Control, backfillDays int) error {
	if backfillDays < 0 || backfillDays > MaxBackfillDays {
		return fmt.Errorf("回补天数须在 0-%d 之间", MaxBackfillDays)
	}
	c, err := clampControl(c)
	if err != nil {
		return err
	}
	return orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row models.PoolSync
		err := tx.Where("pool_id = ?", poolID).First(&row).Error
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			// A sync row for a pool that does not exist would be an orphan;
			// the caller checked the pool, the unique key enforces the rest.
			start := time.Now().Unix() - int64(backfillDays)*86400
			if !c.Enabled {
				start = 0
			}
			return tx.Create(&models.PoolSync{PoolId: poolID, Enabled: c.Enabled, IntervalS: c.IntervalS,
				WindowS: c.WindowS, MaxWindows: c.MaxWindows, Cursor: start}).Error
		case err != nil:
			return err
		}
		updates := map[string]any{"enabled": c.Enabled, "interval_s": c.IntervalS, "window_s": c.WindowS,
			"max_windows": c.MaxWindows, "failures": 0, "backoff_until": 0, "last_error": ""}
		if row.LastRunAt == 0 && c.Enabled {
			updates["`cursor`"] = time.Now().Unix() - int64(backfillDays)*86400
		}
		return tx.Model(&models.PoolSync{}).Where("pool_id = ?", poolID).Updates(updates).Error
	})
}

// Window is what one window of a sync read.
type Window struct {
	Cursor   int64 // the new cursor: the window's end
	MaxLogID int64 // the newest id and created_at it read, 0 for none
	MaxLogAt int64
	Rows     int // logs it stored that the sync store did not have
	MS       int
}

// Advance moves the cursor from from to w.Cursor (compare-and-swap).
func Advance(ctx context.Context, orm *gorm.DB, poolID, from int64, w Window) error {
	now := time.Now().Unix()
	db := orm.WithContext(ctx).Model(&models.PoolSync{}).
		Where("pool_id = ? AND `cursor` = ? AND paused = ''", poolID, from).
		Updates(map[string]any{
			"`cursor`": w.Cursor, "max_log_id": gorm.Expr("GREATEST(max_log_id, ?)", w.MaxLogID),
			"max_log_at":    gorm.Expr("GREATEST(max_log_at, ?)", w.MaxLogAt),
			"newest_log_at": gorm.Expr("GREATEST(newest_log_at, ?)", w.MaxLogAt),
			"last_rows":     w.Rows, "last_ms": w.MS, "rows_total": gorm.Expr("rows_total + ?", w.Rows),
			"failures": 0, "backoff_until": 0, "last_error": "", "last_run_at": now, "last_ok_at": now,
		})
	if db.Error != nil {
		return db.Error
	}
	if db.RowsAffected == 0 {
		return ErrConflict
	}
	return nil
}

// MarkRun notes a run that found nothing to read yet.
func MarkRun(ctx context.Context, orm *gorm.DB, poolID int64) error {
	return orm.WithContext(ctx).Model(&models.PoolSync{}).Where("pool_id = ?", poolID).
		Update("last_run_at", time.Now().Unix()).Error
}

// Fail notes a failed run under reason (a fixed text) and backs off for the
// interval doubled per failure in a row, half an hour at most.
func Fail(ctx context.Context, orm *gorm.DB, poolID int64, reason string) error {
	now := time.Now().Unix()
	return orm.WithContext(ctx).Model(&models.PoolSync{}).Where("pool_id = ?", poolID).Updates(map[string]any{
		"failures": gorm.Expr("failures + 1"), "last_error": reason, "last_run_at": now,
		"backoff_until": gorm.Expr("? + LEAST(interval_s * POW(2, LEAST(failures, 16)), 1800)", now),
	}).Error
}

// ClearFailures ends the failures and backoff of the syncs whose last run
// failed on reason, once what failed is back.
func ClearFailures(ctx context.Context, orm *gorm.DB, reason string) error {
	return orm.WithContext(ctx).Model(&models.PoolSync{}).Where("last_error = ?", reason).
		Updates(map[string]any{"failures": 0, "backoff_until": 0, "last_error": ""}).Error
}

// Pause stops the sync of a pool on a conflict of kind, until somebody
// resolves it or resets the sync.
func Pause(ctx context.Context, orm *gorm.DB, poolID int64, kind string) error {
	return orm.WithContext(ctx).Model(&models.PoolSync{}).Where("pool_id = ?", poolID).
		Updates(map[string]any{"paused": kind, "last_run_at": time.Now().Unix()}).Error
}

// Reset starts a pool's sync over from backfillDays back, for after its
// synced logs were deleted, and resolves its open conflicts as by.
func Reset(ctx context.Context, orm *gorm.DB, poolID int64, backfillDays int, by int) error {
	if backfillDays < 0 || backfillDays > MaxBackfillDays {
		return fmt.Errorf("回补天数须在 0-%d 之间", MaxBackfillDays)
	}
	return orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		db := tx.Model(&models.PoolSync{}).Where("pool_id = ?", poolID).Updates(map[string]any{
			"`cursor`": time.Now().Unix() - int64(backfillDays)*86400, "max_log_id": 0, "max_log_at": 0,
			"paused": "", "failures": 0, "backoff_until": 0, "last_error": "",
		})
		if db.Error != nil {
			return db.Error
		}
		if db.RowsAffected == 0 {
			return ErrNoSync
		}
		return tx.Model(&models.SyncConflict{}).Where("pool_id = ? AND resolved = 0", poolID).
			Updates(map[string]any{"resolved_by": by, "resolved_at": time.Now().Unix(), "resolved": true}).Error
	})
}

// Add records a conflict, or counts it again while it is open. A fingerprint
// or duplicate_source conflict accepted before is not recorded again: added is
// false, and it must not pause the sync.
func Add(ctx context.Context, orm *gorm.DB, poolID int64, kind string, logID int64, detail any) (bool, error) {
	raw, err := json.Marshal(detail)
	if err != nil {
		return false, err
	}
	var added bool
	err = orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if kind == "fingerprint" || kind == "duplicate_source" {
			var n int64
			if err := tx.Model(&models.SyncConflict{}).Where("pool_id = ? AND kind = ? AND log_id = ? AND resolved = 1",
				poolID, kind, logID).Count(&n).Error; err != nil {
				return err
			}
			if n > 0 {
				return nil // accepted before: not recorded, not pausing
			}
		}
		now := time.Now().Unix()
		db := tx.Model(&models.SyncConflict{}).Where("pool_id = ? AND kind = ? AND log_id = ? AND resolved = 0",
			poolID, kind, logID).Updates(map[string]any{"count": gorm.Expr("count + 1"), "last_seen": now, "detail": raw})
		if db.Error != nil {
			return db.Error
		}
		if db.RowsAffected > 0 {
			return nil // already open, counted again
		}
		added = true
		return tx.Create(&models.SyncConflict{PoolId: poolID, Kind: kind, LogId: logID, Detail: raw,
			Count: 1, FirstSeen: now, LastSeen: now}).Error
	})
	return added, err
}

// Conflicts lists up to limit conflicts of a pool, open ones first, then the
// latest.
func Conflicts(ctx context.Context, orm *gorm.DB, poolID int64, limit int) ([]models.SyncConflict, error) {
	var out []models.SyncConflict
	err := orm.WithContext(ctx).Where("pool_id = ?", poolID).
		Order("resolved ASC, last_seen DESC, id DESC").Limit(limit).Find(&out).Error
	return out, err
}

// Resolve marks an open conflict accepted by by. Once no conflict that pauses
// is open, the sync resumes — and after an id regression takes the ids it
// reads next as the new baseline.
func Resolve(ctx context.Context, orm *gorm.DB, poolID, id int64, by int) (resumed bool, err error) {
	err = orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		db := tx.Model(&models.SyncConflict{}).
			Where("id = ? AND pool_id = ? AND resolved = 0", id, poolID).
			Updates(map[string]any{"resolved_by": by, "resolved_at": time.Now().Unix(), "resolved": true})
		if db.Error != nil {
			return db.Error
		}
		if db.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		// The paused kind decides the id baseline, so it is read before the
		// update clears it — one statement in the original, two here, inside
		// the same transaction.
		var ps models.PoolSync
		if err := tx.Where("pool_id = ?", poolID).First(&ps).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		var open int64
		if err := tx.Model(&models.SyncConflict{}).Where("pool_id = ? AND resolved = 0 AND kind <> 'clock_skew'", poolID).
			Count(&open).Error; err != nil {
			return err
		}
		if ps.Paused == "" || open > 0 {
			return nil
		}
		updates := map[string]any{"paused": "", "failures": 0, "backoff_until": 0}
		if ps.Paused == "id_regression" {
			updates["max_log_id"], updates["max_log_at"] = 0, 0
		}
		db = tx.Model(&models.PoolSync{}).Where("pool_id = ?", poolID).Updates(updates)
		if db.Error != nil {
			return db.Error
		}
		resumed = db.RowsAffected > 0
		return nil
	})
	return resumed, err
}

// SetPoolGroups stores the groups the channels of a pool serve, as last read,
// and when they were read.
func SetPoolGroups(ctx context.Context, orm *gorm.DB, poolID int64, groups []string) error {
	raw, err := json.Marshal(groups)
	if err != nil {
		return err
	}
	now := time.Now().Unix()
	return orm.WithContext(ctx).Exec("UPDATE nasub_pool_sync SET `groups` = ?, channels_at = ? WHERE pool_id = ?", raw, now, poolID).Error
}
