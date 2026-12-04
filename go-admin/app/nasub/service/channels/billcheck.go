package channels

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/syncinfra"
)

// The bill-check ledger: channels that flipped to disabled get a watch row,
// the worker re-reads the site's log-stat sum every couple of minutes, and
// the row closes when the figure holds steady — never earlier than the
// settle floor past the disable itself — or the watch window runs out. See
// models.BillCheck for why (the last minutes of spend reach the site's
// ledger late, and the settlement reads our snapshot columns).

const (
	// BillWatchWindow is how long a disabled channel's bill is watched.
	// Beyond it the residual (if any) waits for the daily full pass.
	BillWatchWindow = 20 * time.Minute
	// BillCheckEvery is the interval between two reads of one watched bill.
	BillCheckEvery = 2 * time.Minute
	// BillSettleFloor is how long after the disable a "stable" read may be
	// believed: the relay batch-writes every few seconds, the management
	// reads sit behind a ~60s cache, and a late charge can land between two
	// reads that happen to agree. Two equal reads before the floor are not
	// two facts — keep the row open until the floor passes.
	BillSettleFloor = 3 * time.Minute
	// billStable is how many consecutive equal reads close a bill (the
	// site's ledger has settled).
	billStable = 2
	// BillCheckBatch is how many due checks one pass takes at most — the
	// caller passes a smaller allowance when the round's budget is spent.
	BillCheckBatch = 50
)

// RegisterBillCheck opens (or re-opens) the watch row of a channel that is
// now disabled on poolID. Three cases, one path each: no row — a fresh
// window; an open row — untouched (repeated discovers of the same disable do
// not stretch the window); a closed row — a fresh window (the channel was
// re-enabled and disabled again).
// When Redis/Asynq is configured, opening or reopening immediately enqueues
// the delayed bill-check task on the high-priority queue.
func RegisterBillCheck(ctx context.Context, orm *gorm.DB, poolID int64, newapiID int, channelID int, reason, name string) {
	if orm == nil || newapiID <= 0 || channelID <= 0 {
		return
	}
	now := time.Now().Unix()
	enqueue := false
	var row models.BillCheck
	err := orm.WithContext(ctx).Where("channel_id = ?", channelID).First(&row).Error
	switch {
	case err == nil && !row.Done:
		return // already watched; the window keeps its original deadline
	case err == nil: // closed: a fresh watch for the new disable
		if uerr := orm.WithContext(ctx).Model(&models.BillCheck{}).Where("channel_id = ?", channelID).
			Updates(map[string]any{
				"pool_id": poolID, "new_api_id": newapiID,
				"first_seen": now, "until": now + int64(BillWatchWindow.Seconds()),
				"due_at":     now + int64(BillCheckEvery.Seconds()),
				"last_quota": 0, "stable_read": 0, "done": false,
				"reason": reason, "target_name": name,
			}).Error; uerr != nil {
			logf("bill check: reopen channel %d: %v", channelID, uerr)
		} else {
			enqueue = true
		}
	case errors.Is(err, gorm.ErrRecordNotFound):
		row = models.BillCheck{
			ChannelId: channelID, PoolId: poolID, NewApiId: newapiID,
			FirstSeen: now, Until: now + int64(BillWatchWindow.Seconds()),
			DueAt:  now + int64(BillCheckEvery.Seconds()),
			Reason: reason, TargetName: name,
		}
		if cerr := orm.WithContext(ctx).Create(&row).Error; cerr != nil {
			// Concurrent registration on the unique channel_id index: re-read
			// and reopen only if the winner already closed.
			var existing models.BillCheck
			if rerr := orm.WithContext(ctx).Where("channel_id = ?", channelID).First(&existing).Error; rerr == nil {
				if existing.Done {
					RegisterBillCheck(ctx, orm, poolID, newapiID, channelID, reason, name)
				}
				return
			}
			logf("bill check: register channel %d: %v", channelID, cerr)
		} else {
			enqueue = true
		}
	default:
		logf("bill check: register channel %d: %v", channelID, err)
	}
	if enqueue {
		if q := runtime.Queue(); q != nil {
			if qerr := q.EnqueueBillCheck(ctx, syncinfra.BillCheckPayload{
				PoolID: poolID, ChannelID: channelID, NewAPIID: newapiID,
			}, BillCheckEvery); qerr != nil {
				logf("bill check: enqueue channel %d: %v", channelID, qerr)
			}
		}
	}
}

// DueBillChecks answers the open watch rows whose read is due (oldest due
// first). limit caps the pass — the caller passes what the round's budget
// still allows, so the checks yield to the rotation.
func DueBillChecks(ctx context.Context, orm *gorm.DB, now int64, limit int) []models.BillCheck {
	return DueBillChecksForPool(ctx, orm, 0, now, limit)
}

// DueBillChecksForPool answers due open watch rows scoped to poolID (when
// poolID > 0), preventing a downed or backed-up pool from starving every other
// pool's bill checks behind its own oldest due_at stamps.
func DueBillChecksForPool(ctx context.Context, orm *gorm.DB, poolID int64, now int64, limit int) []models.BillCheck {
	if orm == nil || limit <= 0 {
		return nil
	}
	q := orm.WithContext(ctx).Where("done = ? AND due_at <= ?", false, now)
	if poolID > 0 {
		q = q.Where("pool_id = ?", poolID)
	}
	var rows []models.BillCheck
	if err := q.Order("due_at").Limit(limit).Find(&rows).Error; err != nil {
		logf("bill check: read due: %v", err)
		return nil
	}
	return rows
}

// OpenBillChecks returns up to limit unfinished bill-check rows regardless of
// due_at, used on startup to seed Asynq after a restart or Redis flush.
func OpenBillChecks(ctx context.Context, orm *gorm.DB, limit int) []models.BillCheck {
	if orm == nil || limit <= 0 {
		return nil
	}
	var rows []models.BillCheck
	if err := orm.WithContext(ctx).Where("done = ?", false).Order("due_at").Limit(limit).Find(&rows).Error; err != nil {
		logf("bill check: read open: %v", err)
		return nil
	}
	return rows
}

// BillCheckByChannel fetches the watch row of channelID.
func BillCheckByChannel(ctx context.Context, orm *gorm.DB, channelID int) (models.BillCheck, bool) {
	if orm == nil || channelID <= 0 {
		return models.BillCheck{}, false
	}
	var row models.BillCheck
	if err := orm.WithContext(ctx).Where("channel_id = ?", channelID).First(&row).Error; err != nil {
		return models.BillCheck{}, false
	}
	return row, true
}

// ReadBillCheck stores one read of a watched bill and closes the row when
// the figure is stable — no earlier than BillSettleFloor past first_seen —
// or the watch window has run out. quota is the site's raw sum; now is the
// caller's clock. The answer says whether the row closed.
func ReadBillCheck(ctx context.Context, orm *gorm.DB, channelID int, quota int64, now int64) (closed bool) {
	var row models.BillCheck
	if err := orm.WithContext(ctx).Where("channel_id = ?", channelID).First(&row).Error; err != nil {
		return true // row is gone: nothing to watch
	}
	upd := map[string]any{"last_quota": quota, "due_at": now + int64(BillCheckEvery.Seconds())}
	stable := quota == row.LastQuota && row.StableRead+1 >= billStable
	settled := now >= row.FirstSeen+int64(BillSettleFloor.Seconds())
	if stable && settled || now >= row.Until {
		upd["done"] = true
	}
	if quota == row.LastQuota {
		upd["stable_read"] = row.StableRead + 1
	} else {
		upd["stable_read"] = 0
	}
	if err := orm.WithContext(ctx).Model(&models.BillCheck{}).Where("channel_id = ?", channelID).
		Updates(upd).Error; err != nil {
		logf("bill check: record channel %d: %v", channelID, err)
	}
	return upd["done"] == true
}

// DeferBillCheck pushes due_at forward without advancing stable_read or
// closing the row — used when the pool's unit is still unknown or the site is
// temporarily rate-limited.
func DeferBillCheck(ctx context.Context, orm *gorm.DB, channelID int, nextDue int64) {
	if orm == nil || channelID <= 0 {
		return
	}
	_ = orm.WithContext(ctx).Model(&models.BillCheck{}).
		Where("channel_id = ? AND done = ?", channelID, false).
		Update("due_at", nextDue).Error
}

// WriteWatchedBill folds a watched bill's log-stat sum into BOTH the
// placement's cached state_json (so later snapshot passes can never regress
// the quota back to an older channel-row figure) and the channel's merged
// cached_used_quota across all placements.
// Returns false ONLY when the pool's or home pool's quota unit is unknown —
// callers MUST NOT close the watch row when false is returned.
func WriteWatchedBill(ctx context.Context, orm *gorm.DB, pools *connection.Pools, poolID int64, channelID int, quota int64) (written bool) {
	if pools == nil {
		return false
	}
	p := pools.Get(poolID)
	home := pools.Home()
	if p == nil || p.QuotaPerUnit <= 0 || home == nil || home.QuotaPerUnit <= 0 {
		return false // unit unknown: land nothing a disabled row can't get corrected
	}
	if quota <= 0 {
		return true // valid zero-spend read; caller may advance stability count
	}

	// 1. Update placement.state_json for poolID if a cached row exists and has
	//    a smaller used_quota, preventing future snapshots() from rolling back.
	var pl models.ChannelPlacement
	if err := orm.WithContext(ctx).
		Where("channel_id = ? AND pool_id = ? AND deleted_at = 0", channelID, poolID).
		First(&pl).Error; err == nil && len(pl.StateJson) > 0 && string(pl.StateJson) != "null" {
		var cached newapi.Channel
		if json.Unmarshal(pl.StateJson, &cached) == nil && quota > cached.UsedQuota {
			cached.UsedQuota = quota
			if raw, merr := json.Marshal(cached); merr == nil {
				_ = orm.WithContext(ctx).Model(&models.ChannelPlacement{}).
					Where("channel_id = ? AND pool_id = ?", channelID, poolID).
					Updates(map[string]any{"state_json": raw, "state_at": time.Now().Unix()}).Error
			}
		}
	}

	// 2. Compute merged used_quota across all placements (falling back to the
	//    single-pool converted figure when no placement rows exist).
	used := int64(math.Round(float64(quota) * home.QuotaPerUnit / p.QuotaPerUnit))
	if p.QuotaPerUnit == home.QuotaPerUnit {
		used = quota
	}
	if m, merr := MappingOne(ctx, orm, channelID, Filter{IncludeDeleted: true}); merr == nil && len(m.Placements) > 0 {
		found, down := rows([]Mapping{m}, pools)
		t := resolve(m, found, down, pools)
		if mergedCh, ok := merged(pools, t); ok && mergedCh.UsedQuota > used {
			used = mergedCh.UsedQuota
		}
	}

	var row models.Channel
	if err := orm.WithContext(ctx).Unscoped().Select("cached_used_quota").Where("id = ?", channelID).First(&row).Error; err == nil && row.CachedUsedQuota != nil && *row.CachedUsedQuota >= float64(used) {
		return true // the stored figure already covers the read
	}
	WriteSnapshot(ctx, orm, channelID, Snapshot{UsedQuota: used})
	return true
}
