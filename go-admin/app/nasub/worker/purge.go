package worker

import (
	"context"
	"log"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
)

// auditPurgeBatch is how many expired rows one delete takes, oldest first.
// The cut runs daily, so batches only matter for the first run on a base
// whose expired rows were never really removed.
const auditPurgeBatch = 5000

// auditPurgeTimeout bounds one run; what it does not finish, the next day does.
const auditPurgeTimeout = 2 * time.Minute

// auditPurgeLoop keeps nasub_audit_log inside its retention
// (Tunables.AuditKeep, extend.nasub.auditkeepdays, default 90 days): the
// trail is for looking into something that happened, and anything older is
// noise the table only grows by. One purge a day (and one at start).
func auditPurgeLoop(ctx context.Context, orm *gorm.DB) {
	purge := func() {
		if ctx.Err() != nil {
			return
		}
		pctx, cancel := context.WithTimeout(ctx, auditPurgeTimeout)
		defer cancel()
		n, err := purgeAuditLog(pctx, orm, runtime.Tune().AuditKeep)
		if err != nil {
			if pctx.Err() == nil {
				log.Printf("audit purge: %v", err)
			}
			return
		}
		if n > 0 {
			log.Printf("audit purge: %d rows older than %s", n, runtime.Tune().AuditKeep)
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

// purgeAuditLog removes the audit rows created before now-keep, for real, and
// answers how many. AuditLog carries a soft-delete column, so the model's
// ordinary Delete only stamped deleted_at: the rows stayed in the table —
// detail included — for good, which is the opposite of a retention cut. The
// ids are picked first and deleted by primary key in batches: one statement
// per batch, each holding little, on every dialect.
func purgeAuditLog(ctx context.Context, orm *gorm.DB, keep time.Duration) (int, error) {
	cutoff := time.Now().Add(-keep)
	total := 0
	for {
		var ids []int
		if err := orm.WithContext(ctx).Model(&models.AuditLog{}).Unscoped().
			Where("created_at < ?", cutoff).Order("id").Limit(auditPurgeBatch).
			Pluck("id", &ids).Error; err != nil {
			return total, err
		}
		if len(ids) == 0 {
			return total, nil
		}
		res := orm.WithContext(ctx).Unscoped().Where("id IN ?", ids).Delete(&models.AuditLog{})
		if res.Error != nil {
			return total, res.Error
		}
		total += int(res.RowsAffected)
		// 少于一批说明读完了；一条没删说明这一批删不动（再选还是它们），
		// 两者都不再续——循环不许空转。
		if len(ids) < auditPurgeBatch || res.RowsAffected == 0 || ctx.Err() != nil {
			return total, nil
		}
	}
}
