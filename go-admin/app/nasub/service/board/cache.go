package board

import (
	"context"
	"encoding/json"
	"log"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
)

// The cached package row: the read API's whole source, on every replica.
// GeneratedAt is the content stamp the front end polls with; the row's
// updated_at (touched every round, content or not) is the writer's
// heartbeat the read side judges liveness by.

// Save rewrites the single cached package row (id fixed at 1). Update first,
// create on miss — a gorm Save with the PK set would write zero created_at
// over the UPDATE path and MySQL strict mode refuses it.
func Save(ctx context.Context, orm *gorm.DB, pkg *Package) error {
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

// Load reads the cached package and the row's heartbeat (its updated_at,
// touched every round the writer lives, content or not). ok is false before
// the first round ever stored one (fresh install).
func Load(ctx context.Context, orm *gorm.DB) (pkg *Package, beat time.Time, ok bool) {
	if orm == nil {
		return nil, time.Time{}, false
	}
	var row models.BoardCache
	if err := orm.WithContext(ctx).Where("id = ?", 1).First(&row).Error; err != nil {
		return nil, time.Time{}, false
	}
	var p Package
	if err := json.Unmarshal(row.Payload, &p); err != nil {
		log.Printf("board cache: unreadable package: %v", err)
		return nil, time.Time{}, false
	}
	return &p, row.UpdatedAt, true
}
