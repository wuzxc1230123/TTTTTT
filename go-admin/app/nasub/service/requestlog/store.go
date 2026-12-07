package requestlog

import (
	"context"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/syncinfra"
)

// ChannelRef is what a site channel id maps to: the local channel and, copied
// from it, the batch and the owner its log rows are keyed by.
type ChannelRef struct {
	ChannelID   int64
	SupplyID    int64
	OwnerUserID int64
}

// ChannelLookup answers what one site channel id of a pool maps to, ok=false
// when no placement of the pool carries it — a channel still being pushed
// has no site id to match a log against, and a channel of somebody else's was
// never placed here. A placement deleted since still counts: the channel
// removed from the site (or from this system) keeps its owner, and the logs
// the site wrote before that are still its owner's history; the live row wins
// where a site id was handed on. One indexed row, never the pool's whole
// mapping: the sync asks for a channel once and remembers it.
// A channel without a batch (a row older than the batch cutover) maps to 0.
func ChannelLookup(ctx context.Context, orm *gorm.DB, poolID int64, remoteID int) (ChannelRef, bool, error) {
	var rows []struct {
		ChannelID   int64
		SupplyID    int64
		OwnerUserID int64
	}
	err := orm.WithContext(ctx).Raw(`SELECT p.channel_id, COALESCE(c.supply_id, 0) AS supply_id, c.owner_user_id
		FROM nasub_channel_placement p
		JOIN nasub_channel c ON c.id = p.channel_id
		WHERE p.pool_id = ? AND p.newapi_channel_id = ?
		ORDER BY p.deleted_at, p.channel_id
		LIMIT 1`, poolID, remoteID).Scan(&rows).Error
	if err != nil {
		return ChannelRef{}, false, err
	}
	if len(rows) == 0 {
		return ChannelRef{}, false, nil
	}
	return ChannelRef{ChannelID: rows[0].ChannelID, SupplyID: rows[0].SupplyID, OwnerUserID: rows[0].OwnerUserID}, true, nil
}

// insertBatch is how many rows one INSERT carries. MySQL's max_allowed_packet
// is far above a batch of rows this narrow, and a shorter statement holds its
// locks for less time.
const insertBatch = 500

// commit stores rows and moves the pool's cursor to cursorAt in one
// transaction: either both happen or neither. debtLo/debtHi ride along: the
// window's outstanding debt ([debtLo, debtHi], 0/0 = none) lands in the same
// transaction as the rows it derives from, so a crash after this commit
// resumes the debt instead of skipping it. A row the key already has is left
// exactly as it is — that is a re-read of the overlap — so the answer counts
// what was new.
func commit(ctx context.Context, orm *gorm.DB, fence *syncinfra.LeaseGuard, poolID int64, rows []models.RequestLog, cursorAt, debtLo, debtHi int64) (int64, error) {
	var inserted int64
	err := orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Fencing: the transaction's first statement renews the writer lease —
		// on the transaction itself, so the renewal commits (or rolls back)
		// with the rows and the cursor it gates, and a successor's claim waits
		// on the lease row until they have. A writer that lost it (stalled
		// past its lock's death) commits nothing while the successor is
		// already writing.
		if fence != nil && !fence.FenceOn(ctx, tx) {
			return syncinfra.ErrLeaseLost
		}
		for len(rows) > 0 {
			n := min(len(rows), insertBatch)
			batch := rows[:n]
			q := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&batch)
			if q.Error != nil {
				return q.Error
			}
			inserted += q.RowsAffected
			rows = rows[n:]
		}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).
			Create(&models.RequestLogCursor{PoolId: poolID}).Error; err != nil {
			return err
		}
		return tx.Model(&models.RequestLogCursor{}).Where("pool_id = ?", poolID).
			Updates(map[string]any{"cursor_at": cursorAt, "debt_lo": debtLo, "debt_hi": debtHi}).Error
	})
	return inserted, err
}

// note writes the given cursor columns of a pool, creating its row first.
// fence 是写者的围栏租约：元数据虽轻，被降级的写者迟到也不得把
// unsupported/last_error 盖到继任者的成功之上（commit 同一条围栏）。
func note(ctx context.Context, orm *gorm.DB, poolID int64, cols map[string]any, fence *syncinfra.LeaseGuard) error {
	return orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if fence != nil && !fence.FenceOn(ctx, tx) {
			return syncinfra.ErrLeaseLost
		}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).
			Create(&models.RequestLogCursor{PoolId: poolID}).Error; err != nil {
			return err
		}
		return tx.Model(&models.RequestLogCursor{}).Where("pool_id = ?", poolID).Updates(cols).Error
	})
}

// MarkUnsupported records that a pool has no log export to sync: the worker
// stops asking, and the cursor row says why the pool has no logs.
func MarkUnsupported(ctx context.Context, orm *gorm.DB, poolID int64, fence *syncinfra.LeaseGuard) error {
	return note(ctx, orm, poolID, map[string]any{
		"unsupported": true, "last_error": "站点不支持日志导出（/api/log/export）"}, fence)
}
