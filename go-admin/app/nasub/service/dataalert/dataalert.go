// Package dataalert stores the money-value regressions the periodic sync
// catches (models.DataAlert): record on a shrink, aggregate while it lasts,
// close when the value is back at or above its baseline. Pure gorm — it
// depends on nothing up the stack, so the pusher, the site loop and the read
// side can all reach it without cycles.
package dataalert

import (
	"context"
	"encoding/json"
	"log"
	"math"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
)

// Kinds and targets of the alerts this package stores.
const (
	KindUsedQuotaDrop    = "used_quota_drop"     // 渠道消耗比上次快照变少
	KindQuotaPerUnitDrop = "quota_per_unit_drop" // 站点额度单位（换算价格）变少
	TargetChannel        = "channel"
	TargetPool           = "pool"
)

// Record is one sighting of value below its baseline oldV. An open row of
// the same (kind, target) is bumped — Count, LastSeen, the lowest floor and
// the worst drop — instead of doubled; a fresh regression inserts one with
// the baseline kept in OldValue. detail lands in Detail on insert only (the
// first sighting is the one worth explaining).
func Record(ctx context.Context, orm *gorm.DB, kind, target string, targetID int64, oldV, newV float64, detail map[string]any) {
	now := time.Now().Unix()
	var open models.DataAlert
	err := orm.WithContext(ctx).
		Where("kind = ? AND target = ? AND target_id = ? AND recovered = 0", kind, target, targetID).
		First(&open).Error
	switch {
	case err == nil:
		upd := map[string]any{"count": open.Count + 1, "last_seen": now}
		if newV < open.NewValue { // a new floor: keep the worst
			upd["new_value"] = newV
			upd["drop_value"] = math.Max(open.OldValue-newV, open.DropValue)
		}
		if err := orm.WithContext(ctx).Model(&models.DataAlert{}).Where("id = ?", open.Id).Updates(upd).Error; err != nil {
			log.Printf("data alert: bump %s %d: %v", kind, targetID, err)
		}
	case err == gorm.ErrRecordNotFound:
		raw, _ := json.Marshal(detail)
		row := models.DataAlert{Kind: kind, Target: target, TargetId: targetID,
			OldValue: oldV, NewValue: newV, DropValue: math.Max(oldV-newV, 0), Count: 1, FirstSeen: now, LastSeen: now, Detail: raw}
		if err := orm.WithContext(ctx).Create(&row).Error; err != nil {
			log.Printf("data alert: record %s %d: %v", kind, targetID, err)
		}
	default:
		log.Printf("data alert: read %s %d: %v", kind, targetID, err)
	}
}

// Recover closes the open row of (kind, target) at current — the value made
// it back to its baseline. No open row, nothing to do.
func Recover(ctx context.Context, orm *gorm.DB, kind, target string, targetID int64, current float64) {
	res := orm.WithContext(ctx).Model(&models.DataAlert{}).
		Where("kind = ? AND target = ? AND target_id = ? AND recovered = 0", kind, target, targetID).
		Updates(map[string]any{"recovered": true, "recovered_at": time.Now().Unix(), "new_value": current})
	if res.Error != nil {
		log.Printf("data alert: recover %s %d: %v", kind, targetID, res.Error)
	}
}

// OpenMap answers the open rows of kind for targetIDs, keyed by target id:
// one read per sync round, so the hot loop only looks things up in memory.
// The row itself (its OldValue baseline included) is the value — recovery is
// "back at or above the baseline", which a bare id cannot answer.
func OpenMap(ctx context.Context, orm *gorm.DB, kind string, targetIDs []int64) map[int64]models.DataAlert {
	out := map[int64]models.DataAlert{}
	if len(targetIDs) == 0 {
		return out
	}
	var rows []models.DataAlert
	if err := orm.WithContext(ctx).
		Where("kind = ? AND recovered = 0 AND target_id IN ?", kind, targetIDs).
		Find(&rows).Error; err != nil {
		log.Printf("data alert: read open of %s: %v", kind, err)
		return out
	}
	for _, r := range rows {
		out[r.TargetId] = r
	}
	return out
}

// Dropped says newV is a real shrink of oldV, past the tolerance that keeps
// unit-rescaling and float rounding from filing alerts: an absolute floor of
// 0.01 quota units or 0.1% of the baseline, whichever is larger.
func Dropped(oldV, newV float64) bool {
	if newV >= oldV {
		return false
	}
	tol := math.Max(0.01, math.Abs(oldV)*0.001)
	return oldV-newV > tol
}
