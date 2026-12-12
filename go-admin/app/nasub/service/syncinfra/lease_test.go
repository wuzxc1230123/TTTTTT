package syncinfra

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// leaseDB 每个测试一个独立 sqlite 内存库，只迁移租约表。
func leaseDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := "file:lease-" + strings.NewReplacer("/", "-", ":", "-").Replace(t.Name()) + "?mode=memory&cache=shared"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&WorkerLease{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// leaseRow 直读租约行，断言用。
func leaseRow(t *testing.T, db *gorm.DB, slot int64) WorkerLease {
	t.Helper()
	var row WorkerLease
	if err := db.Where("id = ?", slot).Take(&row).Error; err != nil {
		t.Fatalf("read lease row %d: %v", slot, err)
	}
	return row
}

// Acquire 自举：槽位行不存在时先播种再拿——第一次部署/新槽位（结算、看
// 板是 Acquire 自举出来的）不靠迁移也能跑起来。
func TestLeaseAcquireBootstrapsFreshRow(t *testing.T) {
	db := leaseDB(t)
	l := NewLease(db, "host:1:push", LeaseSlotPush)
	now := time.Now().Unix()
	if !l.Acquire(now) {
		t.Fatal("acquire on fresh row = false, want true")
	}
	if !l.Held() {
		t.Fatal("Held() = false after successful acquire")
	}
	row := leaseRow(t, db, LeaseSlotPush)
	if row.Holder != l.Holder() {
		t.Fatalf("row holder %q != handle holder %q", row.Holder, l.Holder())
	}
	if row.HeldUntil < now+int64(LeaseTTL/time.Second)-1 {
		t.Fatalf("held_until %d too soon, want >= now+TTL-1", row.HeldUntil)
	}
}

// Acquire 被占拒绝：别人未过期的租约抢不走——单写者语义的根基。
func TestLeaseAcquireRejectsWhileHeldByOther(t *testing.T) {
	db := leaseDB(t)
	now := time.Now().Unix()
	a := NewLease(db, "host:1:push", LeaseSlotPush)
	if !a.Acquire(now) {
		t.Fatal("first acquire = false, want true")
	}
	b := NewLease(db, "host:2:push", LeaseSlotPush)
	if b.Acquire(now) {
		t.Fatal("acquire while other holds unexpired = true, want false")
	}
	if b.Held() {
		t.Fatal("loser Held() = true")
	}
	// 原持有者不受搅局影响：续租照常
	if !a.Renew(now + 1) {
		t.Fatal("holder renew after failed rival acquire = false, want true")
	}
}

// Acquire 过期接管：持有者崩溃后（TTL 无心跳到期）别的实例必须能接手——
// 这是「崩溃可恢复」的唯一路径。
func TestLeaseAcquireTakesOverExpiredLease(t *testing.T) {
	db := leaseDB(t)
	now := time.Now().Unix()
	a := NewLease(db, "host:1:push", LeaseSlotPush)
	if !a.Acquire(now) {
		t.Fatal("first acquire = false, want true")
	}
	// 持有者失联：把租约拨到过去
	if err := db.Model(&WorkerLease{}).Where("id = ?", LeaseSlotPush).
		Update("held_until", now-1).Error; err != nil {
		t.Fatalf("expire lease: %v", err)
	}
	b := NewLease(db, "host:2:push", LeaseSlotPush)
	if !b.Acquire(now + 1) {
		t.Fatal("take over expired lease = false, want true")
	}
	// 旧持有者的续租必须失败（fail-closed），围栏身份也不再匹配
	if a.Renew(now + 2) {
		t.Fatal("old holder renew after takeover = true, want false")
	}
	if a.Held() {
		t.Fatal("old holder Held() = true after takeover")
	}
	if row := leaseRow(t, db, LeaseSlotPush); row.Holder == "" {
		t.Fatal("takeover left empty holder")
	}
}

// Acquire 逐轮换代：同一个 handle 下一轮重新 Acquire 换新围栏身份——
// 游标/状态写用 Holder() 当围栏，身份必须每轮都换，上一轮的写越不过
// 这一轮的接管。
func TestLeaseAcquireRotatesFencingIdentityEachRound(t *testing.T) {
	db := leaseDB(t)
	l := NewLease(db, "host:1:push", LeaseSlotPush)
	now := time.Now().Unix()
	if !l.Acquire(now) {
		t.Fatal("round1 acquire = false")
	}
	first := l.Holder()
	if !l.Acquire(now + 1) {
		t.Fatal("round2 reacquire by same handle = false")
	}
	if l.Holder() == first {
		t.Fatal("fencing identity did not rotate across rounds")
	}
	if row := leaseRow(t, db, LeaseSlotPush); row.Holder != l.Holder() {
		t.Fatalf("row holder %q stale after reacquire", row.Holder)
	}
}

// Renew 续期：把到期时刻推向未来，租约行同步落库。
func TestLeaseRenewExtends(t *testing.T) {
	db := leaseDB(t)
	l := NewLease(db, "host:1:push", LeaseSlotPush)
	now := time.Now().Unix()
	if !l.Acquire(now) {
		t.Fatal("acquire = false")
	}
	before := leaseRow(t, db, LeaseSlotPush).HeldUntil
	later := now + 60
	if !l.Renew(later) {
		t.Fatal("renew = false, want true")
	}
	after := leaseRow(t, db, LeaseSlotPush).HeldUntil
	if after != later+int64(LeaseTTL/time.Second) {
		t.Fatalf("held_until after renew = %d, want %d", after, later+int64(LeaseTTL/time.Second))
	}
	if after <= before {
		t.Fatal("renew did not extend held_until")
	}
}

// Renew 同秒同值：MySQL 的 affected rows 是「变更行数」，同秒续租写同值
// 恒报 0 行——判定必须走回读而不是 RowsAffected（SQLite 恒报 1，单测踩
// 不到 SQL 方言差异，但「同一秒续租不丢租约」这条业务契约必须钉死）。
func TestLeaseRenewSameSecondKeepsLease(t *testing.T) {
	db := leaseDB(t)
	l := NewLease(db, "host:1:keylog", LeaseSlotKeyLog)
	now := time.Now().Unix()
	if !l.Acquire(now) {
		t.Fatal("acquire = false")
	}
	// 同一秒续租多次：held_until 值不变，租约必须仍然在手
	for i := 0; i < 3; i++ {
		if !l.Renew(now) {
			t.Fatalf("same-second renew #%d = false, want true", i+1)
		}
	}
	if !l.Held() {
		t.Fatal("Held() = false after same-second renews")
	}
}

// Renew 过期失败：租约过了 TTL 没续上，必须 fail-closed 永久放弃本轮——
// 之后无条件拒绝（不能靠一次侥幸的 DB 成功把丢了租约的轮拉回来）。
func TestLeaseRenewFailsClosedAfterExpiry(t *testing.T) {
	db := leaseDB(t)
	l := NewLease(db, "host:1:push", LeaseSlotPush)
	now := time.Now().Unix()
	if !l.Acquire(now) {
		t.Fatal("acquire = false")
	}
	// TTL 内正常续
	if !l.Renew(now + 1) {
		t.Fatal("renew within ttl = false")
	}
	// 拨到过期
	if err := db.Model(&WorkerLease{}).Where("id = ?", LeaseSlotPush).
		Update("held_until", now).Error; err != nil {
		t.Fatalf("expire: %v", err)
	}
	if l.Renew(now + 2) {
		t.Fatal("renew after expiry = true, want false")
	}
	if l.Held() {
		t.Fatal("Held() not cleared after failed renew")
	}
	// fail-closed：即便下一刻租约行被人续到未来，丢了身份的持有者也不得恢复
	if err := db.Model(&WorkerLease{}).Where("id = ?", LeaseSlotPush).
		Update("held_until", now+int64(LeaseTTL/time.Second)).Error; err != nil {
		t.Fatalf("re-extend: %v", err)
	}
	if l.Renew(now + 3) {
		t.Fatal("renew after fail-closed = true, want false")
	}
}

// Renew 易主失败：别的实例接管后，旧持有者的续租必须失败——holder 匹配
// 是续租的硬条件。
func TestLeaseRenewFailsAfterOtherHolderTakesOver(t *testing.T) {
	db := leaseDB(t)
	now := time.Now().Unix()
	a := NewLease(db, "host:1:push", LeaseSlotPush)
	if !a.Acquire(now) {
		t.Fatal("a acquire = false")
	}
	b := NewLease(db, "host:2:push", LeaseSlotPush)
	if !b.Acquire(now + int64(LeaseTTL/time.Second) + 1) { // a 已过期，b 接管
		t.Fatal("b takeover = false")
	}
	if a.Renew(now + int64(LeaseTTL/time.Second) + 2) {
		t.Fatal("old holder renew after takeover = true, want false")
	}
	if !b.Renew(now + int64(LeaseTTL/time.Second) + 3) {
		t.Fatal("new holder renew = false, want true")
	}
}

// KeepAlive 失约取消：租约被抢走后，心跳 goroutine 必须 cancel 掉本轮
// ctx——让轮内所有带 ctx 的远端调用尽快停手，而不是跑完一整轮才发现
// 围栏写全部落空。
func TestLeaseKeepAliveCancelsOnLoss(t *testing.T) {
	db := leaseDB(t)
	old := keepAliveEvery
	keepAliveEvery = 20 * time.Millisecond
	defer func() { keepAliveEvery = old }()

	l := NewLease(db, "host:1:push", LeaseSlotPush)
	if !l.Acquire(time.Now().Unix()) {
		t.Fatal("acquire = false")
	}
	ctx, stop := l.KeepAlive(context.Background())
	defer stop()
	// 第三方抢走租约（接管语义：过期 + 换主）
	now := time.Now().Unix()
	if err := db.Model(&WorkerLease{}).Where("id = ?", LeaseSlotPush).
		Updates(map[string]interface{}{"holder": "intruder", "held_until": now + 120}).Error; err != nil {
		t.Fatalf("steal lease: %v", err)
	}
	select {
	case <-ctx.Done():
		// 心跳续租失败 → 本轮 ctx 被取消，符合预期
	case <-time.After(3 * time.Second):
		t.Fatal("keepalive did not cancel round ctx after lease loss")
	}
}

// KeepAlive 常规路径：持有期间心跳续租，ctx 不被误杀；stop() 收割
// goroutine（幂等的收尾是轮首 Acquire 前提）。
func TestLeaseKeepAliveRenewsWhileHeld(t *testing.T) {
	db := leaseDB(t)
	old := keepAliveEvery
	keepAliveEvery = 20 * time.Millisecond
	defer func() { keepAliveEvery = old }()

	l := NewLease(db, "host:1:board", LeaseSlotBoard)
	if !l.Acquire(time.Now().Unix()) {
		t.Fatal("acquire = false")
	}
	ctx, stop := l.KeepAlive(context.Background())
	// 心跳跑过若干拍：租约行被持续推进，ctx 存活
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			t.Fatal("keepalive canceled ctx while lease held")
		case <-time.After(20 * time.Millisecond):
		}
	}
	if row := leaseRow(t, db, LeaseSlotBoard); row.HeldUntil <= time.Now().Unix() {
		t.Fatalf("heartbeat did not extend held_until: %d", row.HeldUntil)
	}
	stop() // 必须在不死锁的前提下返回（goroutine 收割）
}
