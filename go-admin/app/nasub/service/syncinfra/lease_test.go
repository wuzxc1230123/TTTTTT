package syncinfra

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// The fencing lease: claim, contention against a fresh lease, expiry steal,
// renew, fence-after-takeover, release.

var leaseRun atomic.Int64

func leaseDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), leaseRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&workerLeaseRow{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func TestLeaseClaimAndFence(t *testing.T) {
	ctx := context.Background()
	db := leaseDB(t)
	g := NewLeaseGuard(db)
	// Claim on an empty table: the row is created and taken in one go.
	if ok, err := g.Claim(ctx); err != nil || !ok {
		t.Fatalf("first claim: ok=%v err=%v", ok, err)
	}
	// The holder fences (writes) freely.
	if !g.Fence(ctx) {
		t.Fatalf("holder's fence must pass")
	}

	// A second guard cannot claim a fresh lease, and its fence fails — this
	// is the demoted-writer situation: the write must be aborted.
	g2 := NewLeaseGuard(db)
	if ok, err := g2.Claim(ctx); err != nil || ok {
		t.Fatalf("steal of fresh lease: ok=%v err=%v", ok, err)
	}
	if g2.Fence(ctx) {
		t.Fatalf("a guard that does not hold the lease must not fence")
	}

	// Release lets the successor in immediately (no TTL wait).
	g.Release(ctx)
	if ok, err := g2.Claim(ctx); err != nil || !ok {
		t.Fatalf("claim after release: ok=%v err=%v", ok, err)
	}
	// The old holder's fence now fails: its writes are done.
	if g.Fence(ctx) {
		t.Fatalf("released guard must not fence")
	}
}

func TestLeaseExpiryStealAndRenew(t *testing.T) {
	ctx := context.Background()
	db := leaseDB(t)
	g := NewLeaseGuard(db)
	if ok, err := g.Claim(ctx); err != nil || !ok {
		t.Fatalf("claim: ok=%v err=%v", ok, err)
	}

	// The lease lapses (a stalled writer), a successor steals it.
	if err := db.Exec(`UPDATE nasub_worker_lease SET lease_until = ? WHERE id = 1`,
		time.Now().Add(-time.Second).Unix()).Error; err != nil {
		t.Fatalf("expire lease: %v", err)
	}
	g2 := NewLeaseGuard(db)
	if ok, err := g2.Claim(ctx); err != nil || !ok {
		t.Fatalf("steal after expiry: ok=%v err=%v", ok, err)
	}

	// The demoted writer cannot renew (Fence fails); the successor renews.
	if ok, err := g.Renew(ctx); err != nil || ok {
		t.Fatalf("demoted writer must not renew: ok=%v err=%v", ok, err)
	}
	if ok, err := g2.Renew(ctx); err != nil || !ok {
		t.Fatalf("successor renew: ok=%v err=%v", ok, err)
	}
	if !g2.Held(ctx) {
		t.Fatalf("successor should hold the lease")
	}
}

// Fence 的同秒碰撞：心跳（leaseCheck）与 Fence 落在同一秒时，两次 Renew 算出
// 同一个 expiry（now+TTL），MySQL 对同值 UPDATE 报 0 行——正当写者会把这读成
// 「租约被偷」。Fence 回退 Held 后不得再误判；真被偷/过期的仍要挡。
func TestLeaseFenceSurvivesSameSecondHeartbeat(t *testing.T) {
	ctx := context.Background()
	db := leaseDB(t)
	now := time.Unix(1_800_000_000, 0)
	g := NewLeaseGuard(db)
	g.Now = func() time.Time { return now }
	if ok, err := g.Claim(ctx); err != nil || !ok {
		t.Fatalf("claim: ok=%v err=%v", ok, err)
	}
	// 心跳先续：lease_until = now+TTL。同一秒的 Fence 再续同值 → 0 行。
	if ok, err := g.Renew(ctx); err != nil || !ok {
		t.Fatalf("heartbeat renew: ok=%v err=%v", ok, err)
	}
	if !g.Fence(ctx) {
		t.Fatalf("same-second renew must not fail the holder's fence")
	}

	// 回退不放宽被偷与过期的判定：换成他人 token 与到期时间，Fence 必须挡。
	if err := db.Exec(`UPDATE nasub_worker_lease SET writer_id = 'thief' WHERE id = 1`).Error; err != nil {
		t.Fatalf("stage steal: %v", err)
	}
	if g.Fence(ctx) {
		t.Fatalf("stolen lease must not fence")
	}
	if err := db.Exec(`UPDATE nasub_worker_lease SET writer_id = ?, lease_until = ? WHERE id = 1`,
		g.id, now.Add(-time.Second).Unix()).Error; err != nil {
		t.Fatalf("stage expiry: %v", err)
	}
	if g.Fence(ctx) {
		t.Fatalf("expired lease must not fence")
	}
}

// FenceOn 把续约放进调用方的事务：续约是事务自己的语句，随事务一起落、一
// 起作废。在事务外续约（Fence）则不然——写者的事务随后卡过租约期，接替者
// 认领成功，卡住的事务回过神来照样提交，两边都写了。
func TestFenceOnRenewsAsPartOfTheCallersTransaction(t *testing.T) {
	ctx := context.Background()
	db := leaseDB(t)
	now := time.Unix(1_800_000_000, 0)
	g := NewLeaseGuard(db)
	g.Now = func() time.Time { return now }
	if ok, err := g.Claim(ctx); err != nil || !ok {
		t.Fatalf("claim: ok=%v err=%v", ok, err)
	}
	untilOf := func() int64 {
		t.Helper()
		var row workerLeaseRow
		if err := db.Raw(`SELECT lease_until FROM nasub_worker_lease WHERE id = 1`).Scan(&row).Error; err != nil {
			t.Fatalf("read the lease: %v", err)
		}
		return row.LeaseUntil
	}
	claimed := untilOf()

	// 事务回滚：续约随之作废。
	now = now.Add(10 * time.Second)
	rolled := errors.New("rolled back")
	if err := db.Transaction(func(tx *gorm.DB) error {
		if !g.FenceOn(ctx, tx) {
			t.Error("the holder must fence inside its own transaction")
		}
		return rolled
	}); !errors.Is(err, rolled) {
		t.Fatalf("transaction err = %v, want the caller's rollback", err)
	}
	if got := untilOf(); got != claimed {
		t.Fatalf("lease_until = %d after a rolled-back transaction, want %d — a renewal made outside it would have stuck", got, claimed)
	}

	// 事务提交：续约与它放行的写入一起落。
	if err := db.Transaction(func(tx *gorm.DB) error {
		if !g.FenceOn(ctx, tx) {
			t.Error("the holder must fence inside its own transaction")
		}
		return nil
	}); err != nil {
		t.Fatalf("transaction: %v", err)
	}
	if got := untilOf(); got != now.Unix()+int64(LeaseTTL.Seconds()) {
		t.Fatalf("lease_until = %d after the committed transaction, want %d", got, now.Unix()+int64(LeaseTTL.Seconds()))
	}

	// 被顶替之后，事务内外都挡。
	if err := db.Exec(`UPDATE nasub_worker_lease SET writer_id = 'thief' WHERE id = 1`).Error; err != nil {
		t.Fatalf("stage the steal: %v", err)
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		if g.FenceOn(ctx, tx) {
			t.Error("a stolen lease must not fence, inside a transaction or out")
		}
		return nil
	}); err != nil {
		t.Fatalf("transaction: %v", err)
	}
}
