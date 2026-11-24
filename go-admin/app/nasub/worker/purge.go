package worker

import (
	"context"
	"log"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
)

// auditPurgeLoop keeps nasub_audit_log inside its retention
// (Tunables.AuditKeep, extend.nasub.auditkeepdays, default 90 days): the
// trail is for looking into something that happened, and anything older is
// noise the table only grows by. One delete a day (and one at start), volume
// is business-op sized so a plain delete holds no locks worth splitting
// over.
func auditPurgeLoop(ctx context.Context, orm *gorm.DB) {
	purge := func() {
		if ctx.Err() != nil {
			return
		}
		keep := runtime.Tune().AuditKeep
		pctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		res := orm.WithContext(pctx).Where("created_at < ?", time.Now().Add(-keep)).
			Delete(&models.AuditLog{})
		if res.Error != nil {
			log.Printf("audit purge: %v", res.Error)
			return
		}
		if res.RowsAffected > 0 {
			log.Printf("audit purge: %d rows older than %s", res.RowsAffected, keep)
		}
	}
	purge() // catch up before the first tick waits a day
	t := time.NewTicker(24 * time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			purge()
		}
	}
}
