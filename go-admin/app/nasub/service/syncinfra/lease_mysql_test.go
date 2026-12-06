package syncinfra

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

// 真库上的门禁行锁。sqlite 测不出这一层：续约跑在写者自己的事务里
// （FenceOn），它就锁着租约行，接替者的认领必须等到这个事务结束——认领
// 的 UPDATE 轮到落地时读到的是续约后的那一行，于是被挡下；而回滚的事务
// 把续约一起带走。这正是「续约与写入要么一起落、要么都不落」在行锁上的
// 含义，三个同步域的写门禁都靠它。
//
// 可选：需要一个库名含 test / scratch 的一次性库（测试会清空租约表）：
//
//	NASUB_TEST_MYSQL_DSN='root:pass@tcp(127.0.0.1:3306)/nasub_scratch' \
//	  go test ./app/nasub/service/syncinfra/ -run TestLeaseFencingOnMySQL -count=1 -v
func TestLeaseFencingOnMySQL(t *testing.T) {
	dsn := os.Getenv("NASUB_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("set NASUB_TEST_MYSQL_DSN to a scratch database to run this")
	}
	if lower := strings.ToLower(dsn); !strings.Contains(lower, "test") && !strings.Contains(lower, "scratch") {
		t.Fatalf("refusing to run: the database name must hold \"test\" or \"scratch\" (the lease table is emptied)")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if db.Dialector.Name() != "mysql" {
		t.Fatalf("dialect = %s, want mysql", db.Dialector.Name())
	}
	ctx := context.Background()
	if err := db.AutoMigrate(&workerLeaseRow{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Exec("DELETE FROM nasub_worker_lease").Error; err != nil {
		t.Fatalf("empty the lease table: %v", err)
	}
	t.Cleanup(func() { db.Exec("DELETE FROM nasub_worker_lease") })

	// The holder's clock is movable: a renewal has to land strictly later than
	// the claim it follows, which the wall clock does not guarantee within a
	// second (the same-value blind spot Fence's fallback exists for).
	clock := &atomic.Int64{}
	clock.Store(time.Now().Unix())
	writer := NewLeaseGuard(db)
	writer.Now = func() time.Time { return time.Unix(clock.Load(), 0) }
	if ok, err := writer.Claim(ctx); err != nil || !ok {
		t.Fatalf("the writer's claim: ok=%v err=%v", ok, err)
	}
	clock.Add(5)
	leaseUntil := func(q *gorm.DB) int64 {
		t.Helper()
		var row workerLeaseRow
		if err := q.Raw("SELECT writer_id, lease_until FROM nasub_worker_lease WHERE id = 1").Scan(&row).Error; err != nil {
			t.Fatalf("read the lease: %v", err)
		}
		return row.LeaseUntil
	}
	before := leaseUntil(db)

	// ── 写者在自己的事务里续约，停在那里：接替者的认领等的是租约行上的锁。
	locked, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- db.Transaction(func(tx *gorm.DB) error {
			if !writer.FenceOn(ctx, tx) {
				return errors.New("the writer's renewal inside its transaction was refused")
			}
			close(locked)
			<-release
			return nil
		})
	}()
	<-locked
	if got := leaseUntil(db); got != before {
		t.Fatalf("another connection reads lease_until = %d while the renewal is uncommitted, want %d", got, before)
	}
	successor := NewLeaseGuard(db)
	claimed := make(chan bool, 1)
	go func() {
		ok, err := successor.Claim(ctx)
		if err != nil {
			t.Errorf("the successor's claim: %v", err)
		}
		claimed <- ok
	}()
	select {
	case ok := <-claimed:
		t.Fatalf("the successor's claim came back (%v) while the writer's transaction was open: it did not wait for the lease row", ok)
	case <-time.After(1500 * time.Millisecond):
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("the writer's transaction: %v", err)
	}
	if got := leaseUntil(db); got <= before {
		t.Fatalf("lease_until = %d after the commit, want it renewed past %d", got, before)
	}
	// ── 事务结束后认领才落地：读到的是续约后的那一行，被挡下。
	if ok := <-claimed; ok {
		t.Fatal("the successor claimed a lease its holder had just renewed in the transaction it waited on")
	}
	if err := db.Exec("DELETE FROM nasub_worker_lease").Error; err != nil {
		t.Fatalf("reset: %v", err)
	}

	// ── 回滚的事务把续约一起带走：写者在这一笔里失败，租约还是原来那一行。
	holder := NewLeaseGuard(db)
	holder.Now = func() time.Time { return time.Unix(clock.Load(), 0) }
	if ok, err := holder.Claim(ctx); err != nil || !ok {
		t.Fatalf("claim: ok=%v err=%v", ok, err)
	}
	clock.Add(5)
	before = leaseUntil(db)
	err = db.Transaction(func(tx *gorm.DB) error {
		if !holder.FenceOn(ctx, tx) {
			return errors.New("renewal refused")
		}
		if got := leaseUntil(tx); got <= before {
			t.Fatalf("inside the transaction lease_until = %d, want it renewed past %d", got, before)
		}
		return errors.New("the write this renewal gated failed")
	})
	if err == nil || err.Error() != "the write this renewal gated failed" {
		t.Fatalf("the transaction's error = %v, want the one it was given", err)
	}
	if got := leaseUntil(db); got != before {
		t.Fatalf("lease_until = %d after the rollback, want the renewal gone with it (%d)", got, before)
	}

	// ── 对照：一个真过期了的租约认领得到（认领不是永远被挡）。
	successor = NewLeaseGuard(db)
	successor.Now = func() time.Time { return time.Unix(clock.Load()+int64((2*LeaseTTL).Seconds()), 0) }
	if ok, err := successor.Claim(ctx); err != nil || !ok {
		t.Fatalf("the claim of an expired lease: ok=%v err=%v, want it taken over", ok, err)
	}
	if !successor.Held(ctx) || holder.Held(ctx) {
		t.Fatalf("after the takeover: successor holds = %v, holder holds = %v", successor.Held(ctx), holder.Held(ctx))
	}
}
