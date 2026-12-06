package worker

import (
	"context"
	"testing"
	"time"

	cmodels "go-admin/common/models"

	"go-admin/app/nasub/models"
)

// 审计清理是真删。AuditLog 带软删除列，模型默认的 Delete 只盖 deleted_at：
// 行（连同 detail）永远留在表里——保留期形同虚设，而清理日志照报「清了
// N 行」。这里数的是物理行，包括旧实现只盖了戳的那些。
func TestAuditPurgeRemovesExpiredRowsForReal(t *testing.T) {
	db := refreshDB(t)
	if err := db.AutoMigrate(&models.AuditLog{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	keep := 24 * time.Hour
	now := time.Now()

	expired := auditPurgeBatch + 2 // 超过一批：清理必须接着删下一批
	rows := make([]models.AuditLog, 0, expired+1)
	for i := 0; i < expired; i++ {
		rows = append(rows, models.AuditLog{ActorId: 1, Action: "channel.sync",
			ModelTime: cmodels.ModelTime{CreatedAt: now.Add(-keep - time.Hour)}})
	}
	rows = append(rows, models.AuditLog{ActorId: 1, Action: "pool.create",
		ModelTime: cmodels.ModelTime{CreatedAt: now.Add(-keep + time.Hour)}})
	if err := db.CreateInBatches(rows, 500).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}

	// 旧实现留下的：只盖了 deleted_at、读不出来的过期行。
	var stamped []int
	if err := db.Model(&models.AuditLog{}).Where("created_at < ?", now.Add(-keep)).Order("id").Limit(3).
		Pluck("id", &stamped).Error; err != nil {
		t.Fatal(err)
	}
	if len(stamped) != 3 {
		t.Fatalf("picked %d rows to stamp, want 3", len(stamped))
	}
	if err := db.Where("id IN ?", stamped).Delete(&models.AuditLog{}).Error; err != nil {
		t.Fatalf("stamp rows the old way: %v", err)
	}

	n, err := purgeAuditLog(context.Background(), db, keep)
	if err != nil {
		t.Fatalf("purge: %v", err)
	}
	if n != expired {
		t.Fatalf("purged %d rows, want %d (the stamped ones are expired too)", n, expired)
	}

	var physical int64
	if err := db.Raw("SELECT COUNT(*) FROM nasub_audit_log").Scan(&physical).Error; err != nil {
		t.Fatal(err)
	}
	if physical != 1 {
		t.Fatalf("%d rows left in nasub_audit_log, want 1 — an expired audit row must not outlive its retention", physical)
	}
	var left models.AuditLog
	if err := db.First(&left, "action = ?", "pool.create").Error; err != nil {
		t.Fatalf("the row inside its retention: %v", err)
	}
}
