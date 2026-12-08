package channels

import (
	"context"

	"gorm.io/gorm"
)

// 两个列表（上传主表、失联渠道）与批次启停各带过一份同样的两段式收窄：
// 先按调用者的可见范围，再按管理员指名的 user_id。收在这里各留一份。

// inSupplyScope narrows a query on the 上传主表 to what scope may see. The
// supply row carries the same owner/admin pair the channel rows do (copied at
// submission), and this is the one ruler its list, the batch status switch and
// the lost-channels page measure it with. alias names the table when the
// query joined it under one ("s"); empty for the bare table.
func inSupplyScope(db *gorm.DB, scope Filter, alias string) *gorm.DB {
	col := func(name string) string {
		if alias != "" {
			return alias + "." + name
		}
		return name
	}
	switch {
	case len(scope.UserIDs) > 0:
		return db.Where(col("owner_user_id")+" IN ?", scope.UserIDs)
	case scope.UserID > 0:
		return db.Where(col("owner_user_id")+" = ?", scope.UserID)
	case scope.AdminID > 0:
		return db.Where(col("admin_id")+" = ?", scope.AdminID)
	}
	return db
}

// narrowToOwner applies a user_id the caller named on top of the scope, on the
// owner column col: a master agent's id reads the whole family
// (adminOwnerSet), anyone else that one account. A supplier's caller names one
// account only — its family already is the scope, and the caller has checked
// the id against it (coversUser). userID 0 narrows nothing.
func narrowToOwner(ctx context.Context, orm *gorm.DB, db *gorm.DB, userID int64, supplier bool, col string) *gorm.DB {
	if userID <= 0 {
		return db
	}
	if supplier {
		return db.Where(col+" = ?", userID)
	}
	userIDs, one := adminOwnerSet(ctx, orm, userID)
	if len(userIDs) > 0 {
		return db.Where(col+" IN ?", userIDs)
	}
	return db.Where(col+" = ?", one)
}
