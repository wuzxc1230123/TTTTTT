package requestlog

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"go-admin/app/nasub/models"
)

const hourSec = 3600

// rollupHours rewrites the rollup rows of the hours [from, to) of one pool
// from its detail rows: every (batch, channel) with rows in an hour gets its
// row replaced whole. Rewriting is what makes a round safe to run again —
// the current hour is rewritten every round — and what keeps the numbers
// exact under the sync's re-read overlaps: a counter fed from the stream
// would count those twice. An hour without rows writes nothing.
func rollupHours(ctx context.Context, orm *gorm.DB, poolID, from, to int64) error {
	for h := from; h < to; h += hourSec {
		var rows []models.RequestLogHour
		// The range is a primary-key range of the detail table (pool, time),
		// pruned to the hour's partition on MySQL.
		err := orm.WithContext(ctx).Model(&models.RequestLog{}).
			Select(`supply_id, channel_id, MAX(owner_user_id) AS owner_user_id,
				COUNT(*) AS requests,
				SUM(quota) AS quota, SUM(prompt_tokens) AS prompt_tokens,
				SUM(completion_tokens) AS completion_tokens,
				SUM(use_time) AS use_time_sum, MAX(use_time) AS use_time_max,
				MIN(created_at) AS first_at, MAX(created_at) AS last_at`).
			Where("pool_id = ? AND created_at >= ? AND created_at < ?", poolID, h, h+hourSec).
			Group("supply_id, channel_id").
			Scan(&rows).Error
		if err != nil {
			return fmt.Errorf("roll up the request logs of pool %d, hour %d: %w", poolID, h, err)
		}
		if len(rows) == 0 {
			continue
		}
		for i := range rows {
			rows[i].Hour = h
		}
		if err := orm.WithContext(ctx).Clauses(clause.OnConflict{UpdateAll: true}).Create(&rows).Error; err != nil {
			return fmt.Errorf("store the request log rollup of pool %d, hour %d: %w", poolID, h, err)
		}
	}
	return nil
}

// RollupRound brings every pool's rollup up to now: the hours since the
// pool's last finalized hour are rewritten once and marked, and the current
// hour — still filling up — is rewritten without being marked, so the main
// table lags at most one round behind the sync. The pools are the ones the
// sync ever wrote a cursor for; a restart resumes from the marked hour,
// however long the writer was down.
func RollupRound(ctx context.Context, orm *gorm.DB, now int64, keep time.Duration) error {
	cur := now - now%hourSec
	var poolIDs []int64
	if err := orm.WithContext(ctx).Model(&models.RequestLogCursor{}).
		Order("pool_id").Pluck("pool_id", &poolIDs).Error; err != nil {
		return fmt.Errorf("list the request log pools: %w", err)
	}
	var first error
	for _, id := range poolIDs {
		if err := rollupPool(ctx, orm, id, cur, keep); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// rollupPool finalizes one pool's hours up to cur and refreshes the current
// one. Catching up never reaches before the retention: those detail rows are
// gone, and a pool never marked starts at its oldest row.
func rollupPool(ctx context.Context, orm *gorm.DB, poolID, cur int64, keep time.Duration) error {
	var c models.RequestLogCursor
	if err := orm.WithContext(ctx).Where("pool_id = ?", poolID).First(&c).Error; err != nil {
		return fmt.Errorf("read the request log cursor of pool %d: %w", poolID, err)
	}
	floor := cur - int64(keep.Seconds())
	from := max(c.RolledUntil, floor)
	if c.RolledUntil == 0 {
		var oldest sql.NullInt64
		if err := orm.WithContext(ctx).Model(&models.RequestLog{}).
			Where("pool_id = ?", poolID).
			Select("MIN(created_at)").Scan(&oldest).Error; err != nil {
			return fmt.Errorf("find the oldest request log of pool %d: %w", poolID, err)
		}
		if oldest.Valid && oldest.Int64 > floor {
			from = oldest.Int64 - oldest.Int64%hourSec
		}
	}
	if from < cur {
		if err := rollupHours(ctx, orm, poolID, from, cur); err != nil {
			return err
		}
		if err := note(ctx, orm, poolID, map[string]any{"rolled_until": cur}); err != nil {
			return fmt.Errorf("mark the request log rollup of pool %d: %w", poolID, err)
		}
	}
	return rollupHours(ctx, orm, poolID, cur, cur+hourSec)
}
