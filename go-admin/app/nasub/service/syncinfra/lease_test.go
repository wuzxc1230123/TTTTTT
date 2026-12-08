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

	// The demoted writer's heartbeat says lost (and its Fence fails); the
	// successor's heartbeat keeps the lease.
	if held, err := g.Heartbeat(ctx); err != nil || held {
		t.Fatalf("demoted writer must not hold: held=%v err=%v", held, err)
	}
	if held, err := g2.Heartbeat(ctx); err != nil || !held {
		t.Fatalf("successor heartbeat: held=%v err=%v", held, err)
	}
}

// 同秒碰撞：写路径的 Fence 与监工的心跳落在同一秒，两次续租算出同一个 expiry
// （now+TTL）。同值 UPDATE 在 MySQL 报 0 行——正当写者曾把它读成「租约被偷」，
// 整班任务随之停摆。renew 的末位谓词让每种库都对同值报「没改动」，这条路径
// 在测试库上走得通：Fence 与心跳都要回退问行，且不得放宽被偷/过期的判定。
func TestLeaseSurvivesSameSecondRenewal(t *testing.T) {
	ctx := context.Background()
	db := leaseDB(t)
	now := time.Unix(1_800_000_000, 0)
	g := NewLeaseGuard(db)
	g.Now = func() time.Time { return now }
	if ok, err := g.Claim(ctx); err != nil || !ok {
		t.Fatalf("claim: ok=%v err=%v", ok, err)
	}
	// Claim 已把 lease_until 写成 now+TTL：同一秒的续租都是同值。
	if held, err := g.Heartbeat(ctx); err != nil || !held {
		t.Fatalf("same-second heartbeat: held=%v err=%v", held, err)
	}
	if !g.Fence(ctx) {
		t.Fatalf("same-second renew must not fail the holder's fence")
	}
	if !g.FenceOn(ctx, db) {
		t.Fatalf("same-second renew must not fail the holder's fence on a caller's db")
	}

	// 下一秒：续租真的改动行，照常确认。
	now = now.Add(time.Second)
	if held, err := g.Heartbeat(ctx); err != nil || !held {
		t.Fatalf("next-second heartbeat: held=%v err=%v", held, err)
	}

	// 回退不放宽被偷与过期的判定：换成他人 token 与到期时间，两者都必须挡。
	if err := db.Exec(`UPDATE nasub_worker_lease SET writer_id = 'thief' WHERE id = 1`).Error; err != nil {
		t.Fatalf("stage steal: %v", err)
	}
	if g.Fence(ctx) || g.FenceOn(ctx, db) {
		t.Fatalf("stolen lease must not fence")
	}
	if held, _ := g.Heartbeat(ctx); held {
		t.Fatalf("stolen lease must not heartbeat")
	}
	if err := db.Exec(`UPDATE nasub_worker_lease SET writer_id = ?, lease_until = ? WHERE id = 1`,
		g.id, now.Add(-time.Second).Unix()).Error; err != nil {
		t.Fatalf("stage expiry: %v", err)
	}
	if g.Fence(ctx) {
		t.Fatalf("expired lease must not fence")
	}
	if held, _ := g.Heartbeat(ctx); held {
		t.Fatalf("expired lease must not heartbeat")
	}
}

// 语句出错就是出错：Heartbeat 把错误原样交回（怎么容忍是监工的事，见
// worker 的 leaseBeats），不把它读成「丢了」也不读成「还在」。
func TestLeaseHeartbeatReportsAFailedStatement(t *testing.T) {
	db := leaseDB(t)
	g := NewLeaseGuard(db)
	if ok, err := g.Claim(context.Background()); err != nil || !ok {
		t.Fatalf("claim: ok=%v err=%v", ok, err)
	}
	broken, cancel := context.WithCancel(context.Background())
	cancel()
	held, err := g.Heartbeat(broken)
	if err == nil {
		t.Fatalf("a cancelled statement must come back as an error, got held=%v", held)
	}
	if held, err := g.Heartbeat(context.Background()); err != nil || !held {
		t.Fatalf("the lease is still ours after one failed statement: held=%v err=%v", held, err)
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
