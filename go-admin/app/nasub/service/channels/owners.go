package channels

import (
	"context"

	"gorm.io/gorm"
)

// OwnerIDsOf resolves a person filter into the owner set it names, the way
// the supplies list does: a master agent's id reads the whole family (itself
// plus its sub-suppliers — the family's rows and totals are family-wide), and
// anyone else is just that one account.
func OwnerIDsOf(ctx context.Context, orm *gorm.DB, userID int64) []int64 {
	ids, one := adminOwnerSet(ctx, orm, userID)
	if len(ids) > 0 {
		return ids
	}
	return []int64{one}
}
