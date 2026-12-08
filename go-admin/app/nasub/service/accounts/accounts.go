// Package accounts reads what the pages show about people, and the family
// facts the scoping rules need: an account's display name, its supplier tier
// and the owner set its family covers. A leaf over the models on purpose —
// the service layer, the channels store and the request-log reader all sit
// above it — so each read lives here once: the two family queries used to
// live in service and in channels each, the username lookup four times.
package accounts

import (
	"context"
	"log"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
)

// inChunk is how many ids one IN list carries.
const inChunk = 500

// Names answers the display names of these accounts by id, best effort: an
// account that is gone, an id that is not positive, or a read that failed
// simply has no name. The pages show their snapshot name or an empty one and
// go on — a name column must not take a list down.
func Names(ctx context.Context, orm *gorm.DB, ids []int64) map[int64]string {
	out := map[int64]string{}
	if orm == nil || len(ids) == 0 {
		return out
	}
	seen := make(map[int64]bool, len(ids))
	clean := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id > 0 && !seen[id] {
			seen[id] = true
			clean = append(clean, id)
		}
	}
	for i := 0; i < len(clean); i += inChunk {
		var rows []struct {
			UserID   int64
			Username string
		}
		chunk := clean[i:min(i+inChunk, len(clean))]
		if err := orm.WithContext(ctx).Table("sys_user").
			Select("user_id, username").Where("user_id IN ?", chunk).Scan(&rows).Error; err != nil {
			log.Printf("nasub accounts: read %d names: %v", len(chunk), err)
			continue
		}
		for _, r := range rows {
			out[r.UserID] = r.Username
		}
	}
	return out
}

// SupplierLevel answers the account's portal tier: 0 when it is not a
// supplier at all, otherwise models.LevelSupplier / LevelMaster / LevelSub.
// A profile row whose level is NULL is a legacy row and reads as a plain
// supplier.
func SupplierLevel(ctx context.Context, orm *gorm.DB, userID int64) int {
	var level int
	if err := orm.WithContext(ctx).Raw(`SELECT COALESCE(p.level, ?) FROM nasub_portal_profile p
		WHERE p.user_id = ?`, models.LevelSupplier, userID).Scan(&level).Error; err != nil {
		return 0
	}
	return level
}

// Family answers the account's family owner set: a master agent's is itself
// plus its sub-suppliers (the tier-3 profiles whose sys_user.create_by is the
// account — that column doubles as the parent link), anyone else's is just
// itself. A failed read answers the account alone.
func Family(ctx context.Context, orm *gorm.DB, userID int64) []int64 {
	out := []int64{userID}
	var ids []int64
	if err := orm.WithContext(ctx).Raw(`SELECT u.user_id FROM sys_user u
		JOIN nasub_portal_profile p ON p.user_id = u.user_id
		WHERE p.level = ? AND u.create_by = ?`, models.LevelSub, userID).Scan(&ids).Error; err != nil {
		return out
	}
	return append(out, ids...)
}
