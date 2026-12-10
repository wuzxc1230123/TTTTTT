package board

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/syncinfra"
)

// The cached package row: the read API's whole source, on every replica.
// GeneratedAt is the content stamp the front end polls with; the row's
// updated_at (touched every round, content or not) is the writer's
// heartbeat the read side judges liveness by.

// Save rewrites the single cached package row (id fixed at 1). Update first,
// create on miss — a gorm Save with the PK set would write zero created_at
// over the UPDATE path and MySQL strict mode refuses it.
func Save(ctx context.Context, orm *gorm.DB, pkg *Package) error {
	return save(ctx, orm, pkg)
}

// SaveLeased holds the distributed board lease row through the cache write.
// That makes a write which began before lease expiry commit before a new holder
// can take over, so a slow old round cannot overwrite a newer package.
func SaveLeased(ctx context.Context, orm *gorm.DB, pkg *Package, lease *syncinfra.Lease) error {
	if lease == nil {
		return save(ctx, orm, pkg)
	}
	return orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockBoardLease(ctx, tx, lease); err != nil {
			return err
		}
		return save(ctx, tx, pkg)
	})
}

func save(ctx context.Context, orm *gorm.DB, pkg *Package) error {
	raw, err := json.Marshal(pkg)
	if err != nil {
		return err
	}
	res := orm.WithContext(ctx).Model(&models.BoardCache{}).
		Where("id = ?", 1).
		Updates(map[string]any{"generated_at": pkg.GeneratedAt, "payload": raw})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected > 0 {
		return nil
	}
	row := models.BoardCache{GeneratedAt: pkg.GeneratedAt, Payload: raw}
	row.Id = 1
	return orm.WithContext(ctx).Create(&row).Error
}

// Touch is the writer's heartbeat: a self-assignment that moves the row's
// updated_at (gorm's auto-touch) and nothing else. The version moves only
// with the content now, so the read side tells a quiet-but-alive writer from
// a dead one by this stamp's age, never by the version's.
func Touch(ctx context.Context, orm *gorm.DB) error {
	return orm.WithContext(ctx).Model(&models.BoardCache{}).
		Where("id = ?", 1).
		Update("generated_at", gorm.Expr("generated_at")).Error
}

// TouchLeased keeps the heartbeat under the same lease fence as package saves.
func TouchLeased(ctx context.Context, orm *gorm.DB, lease *syncinfra.Lease) error {
	if lease == nil {
		return Touch(ctx, orm)
	}
	return orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockBoardLease(ctx, tx, lease); err != nil {
			return err
		}
		return tx.WithContext(ctx).Model(&models.BoardCache{}).
			Where("id = ?", 1).
			Update("generated_at", gorm.Expr("generated_at")).Error
	})
}

func lockBoardLease(ctx context.Context, tx *gorm.DB, lease *syncinfra.Lease) error {
	var row syncinfra.WorkerLease
	return tx.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ? AND holder = ? AND held_until >= ?", lease.Slot(), lease.Holder(), time.Now().Unix()).
		Take(&row).Error
}

// Load reads the cached package and the row's heartbeat (its updated_at,
// touched every round the writer lives, content or not). ok is false before
// the first round ever stored one (fresh install).
func Load(ctx context.Context, orm *gorm.DB) (pkg *Package, beat time.Time, ok bool) {
	pkg, beat, ok, _ = LoadStrict(ctx, orm)
	return
}

// LoadStrict distinguishes an empty cache from a failed or corrupt read. The
// writer must not publish a partial replacement when it cannot read its carry.
func LoadStrict(ctx context.Context, orm *gorm.DB) (pkg *Package, beat time.Time, ok bool, err error) {
	if orm == nil {
		return nil, time.Time{}, false, errors.New("board cache database is unavailable")
	}
	var row models.BoardCache
	if err := orm.WithContext(ctx).Where("id = ?", 1).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, time.Time{}, false, nil
		}
		return nil, time.Time{}, false, err
	}
	var p Package
	if err := json.Unmarshal(row.Payload, &p); err != nil {
		log.Printf("board cache: unreadable package: %v", err)
		return nil, time.Time{}, false, err
	}
	return &p, row.UpdatedAt, true, nil
}
