package worker

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/syncinfra"
)

// 监工的租约心跳（leaseBeats）对「续不上」的态度：同秒围栏不算丢（写路径刚
// 续过，心跳续的是同一个值），一次语句出错也不算丢（DB 抖一下），连续两拍
// 确认不了才退位——退位是整班任务停摆半分钟，不能被一次误读换走。

var beatsDBRun atomic.Int64

func TestLeaseBeatsStandDownOnlyOnRepeatedLoss(t *testing.T) {
	ctx := context.Background()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), beatsDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.WorkerLease{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	now := time.Unix(1_800_000_000, 0)
	lease := syncinfra.NewLeaseGuard(db)
	lease.Now = func() time.Time { return now }
	if ok, err := lease.Claim(ctx); err != nil || !ok {
		t.Fatalf("claim: ok=%v err=%v", ok, err)
	}
	beats := leaseBeats{lease: lease}

	// 同一秒：写路径先围栏（续到 now+TTL），监工的心跳紧跟着续同一个值。
	if !lease.Fence(ctx) {
		t.Fatalf("the writer's fence must pass")
	}
	if !beats.tick(ctx) {
		t.Fatalf("a heartbeat in the same second as a fence must not stand the writer down")
	}

	// 一次语句出错：这一拍不退位，只记一笔；下一拍确认了就清零。
	broken, cancel := context.WithCancel(ctx)
	cancel()
	if !beats.tick(broken) || beats.unconfirmed != 1 {
		t.Fatalf("one failed statement must not stand the writer down (unconfirmed = %d, want 1)", beats.unconfirmed)
	}
	now = now.Add(5 * time.Second)
	if !beats.tick(ctx) || beats.unconfirmed != 0 {
		t.Fatalf("a confirmed heartbeat must reset the count, got %d", beats.unconfirmed)
	}

	// 连续两拍出错（10 秒，仍在 TTL 内）：第二拍退位——库真连不上时不能假装还在。
	if !beats.tick(broken) || beats.unconfirmed != 1 {
		t.Fatalf("unconfirmed = %d, want 1 — still one short of standing down", beats.unconfirmed)
	}
	if beats.tick(broken) {
		t.Fatalf("two failed heartbeats in a row must stand the writer down")
	}
	beats = leaseBeats{lease: lease}

	// 真被偷：换成他人的 token，同样走满两拍才退位。
	if err := db.Exec(`UPDATE nasub_worker_lease SET writer_id = 'thief' WHERE id = 1`).Error; err != nil {
		t.Fatalf("stage the steal: %v", err)
	}
	if !beats.tick(ctx) {
		t.Fatalf("the first heartbeat after the steal is the tolerated one")
	}
	if beats.tick(ctx) {
		t.Fatalf("the writer must stand down once the loss is confirmed twice")
	}
}
