package channels

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/syncinfra"
)

// 缓存批次与快照批次的写门禁：续约跑在每一批自己的事务里。只在开写前续
// 一次的话，一个在批次里卡过租约期的写者会在接替者背后照样提交——旧内容
// 盖新内容，而接替者自己的哈希快路径认为这一行已经同步，没人再来修。

// leaseSpy 数对租约表的语句有几条跑在事务里（ConnPool 是事务）、几条跑在
// 事务外；afterCache 在每条缓存批次的 UPDATE 之后被调用——仍在那个事务
// 里，只许动内存，不许再碰库。
type leaseSpy struct {
	inTx, outside atomic.Int64
	afterCache    func()
}

func watchLease(t *testing.T, db *gorm.DB) *leaseSpy {
	t.Helper()
	s := &leaseSpy{}
	if err := db.Callback().Raw().After("gorm:raw").Register("test:lease_spy", func(tx *gorm.DB) {
		sql := tx.Statement.SQL.String()
		if strings.Contains(sql, "nasub_worker_lease") {
			if _, inTx := tx.Statement.ConnPool.(gorm.TxCommitter); inTx {
				s.inTx.Add(1)
			} else {
				s.outside.Add(1)
			}
			return
		}
		if s.afterCache != nil && strings.Contains(sql, "UPDATE nasub_channel_placement SET state_json") {
			s.afterCache()
		}
	}); err != nil {
		t.Fatalf("register the spy: %v", err)
	}
	return s
}

// leaseDB is a store database with the lease table, and a guard holding the
// lease on a clock the test can move.
func leaseDB(t *testing.T) (*gorm.DB, *syncinfra.LeaseGuard, *atomic.Int64) {
	t.Helper()
	db := refreshStoreDB(t)
	if err := db.AutoMigrate(&models.WorkerLease{}); err != nil {
		t.Fatalf("migrate the lease table: %v", err)
	}
	now := &atomic.Int64{}
	now.Store(time.Now().Unix())
	g := syncinfra.NewLeaseGuard(db)
	g.Now = func() time.Time { return time.Unix(now.Load(), 0) }
	if ok, err := g.Claim(context.Background()); err != nil || !ok {
		t.Fatalf("claim: ok=%v err=%v", ok, err)
	}
	return db, g, now
}

func cachedCount(t *testing.T, db *gorm.DB, poolID int64) int64 {
	t.Helper()
	var n int64
	if err := db.Model(&models.ChannelPlacement{}).Where("pool_id = ? AND state_hash IS NOT NULL", poolID).Count(&n).Error; err != nil {
		t.Fatalf("count the cached placements: %v", err)
	}
	return n
}

// 续约只跑在写自己的事务里，且每一批各续一次；不带门禁的入口不碰租约表。
func TestFencedWritesRenewInsideTheirOwnTransactions(t *testing.T) {
	ctx := context.Background()
	db, holder, _ := leaseDB(t)
	spy := watchLease(t, db) // after the claim: its own statement is not a renewal
	seed(t, db, 500, 63, "created", np(51))
	seed(t, db, 501, 63, "created", np(52))
	rows := map[int]*newapi.Channel{51: {ID: 51, Status: 1, UsedQuota: 7}, 52: {ID: 52, Status: 1, UsedQuota: 8}}
	snapshots := []SnapshotRow{
		{ChannelID: 500, Snapshot: Snapshot{Status: 1, UsedQuota: 7}},
		{ChannelID: 501, Snapshot: Snapshot{Status: 1, UsedQuota: 8}},
	}

	if written, err := CacheStatesFenced(ctx, db, 63, rows, holder); err != nil || written != 2 {
		t.Fatalf("cache: written=%d err=%v, want 2", written, err)
	}
	if spy.inTx.Load() != 1 || spy.outside.Load() != 0 {
		t.Fatalf("the cache batch renewed the lease %d times in its transaction and %d outside it, want 1 and 0", spy.inTx.Load(), spy.outside.Load())
	}
	if err := WriteSnapshotsFenced(ctx, db, snapshots, holder); err != nil {
		t.Fatalf("snapshots: %v", err)
	}
	if spy.inTx.Load() != 2 || spy.outside.Load() != 0 {
		t.Fatalf("the snapshot batch renewed the lease in its transaction %d times in total, want 2 (one per batch), none outside", spy.inTx.Load())
	}

	// The plain entries are the unguarded writes they always were.
	if written, err := CacheStates(ctx, db, 63, map[int]*newapi.Channel{51: {ID: 51, Status: 2}}); err != nil || written != 1 {
		t.Fatalf("plain cache write: written=%d err=%v, want 1", written, err)
	}
	if err := WriteSnapshots(ctx, db, snapshots[:1]); err != nil {
		t.Fatalf("plain snapshot write: %v", err)
	}
	if got := spy.inTx.Load() + spy.outside.Load(); got != 2 {
		t.Fatalf("the plain writes touched the lease %d times, want never", got-2)
	}
}

// 被顶替的写者（守卫从未认领到租约）：缓存批次、快照批次都以 ErrLeaseLost
// 被挡下，一个字不落。
func TestFencedWritesRefuseADemotedWriter(t *testing.T) {
	ctx := context.Background()
	db, _, _ := leaseDB(t) // the lease is someone else's as far as the guard below is concerned
	seed(t, db, 500, 64, "created", np(51))
	demoted := syncinfra.NewLeaseGuard(db)

	written, err := CacheStatesFenced(ctx, db, 64, map[int]*newapi.Channel{51: {ID: 51, Status: 1, UsedQuota: 7}}, demoted)
	if !errors.Is(err, syncinfra.ErrLeaseLost) || written != 0 {
		t.Fatalf("a demoted writer's cache batch: written=%d err=%v, want 0 and ErrLeaseLost", written, err)
	}
	if err := WriteSnapshotsFenced(ctx, db, []SnapshotRow{{ChannelID: 500, Snapshot: Snapshot{Status: 2, UsedQuota: 7}}}, demoted); !errors.Is(err, syncinfra.ErrLeaseLost) {
		t.Fatalf("a demoted writer's snapshot batch: err = %v, want ErrLeaseLost", err)
	}
	if got := cachedCount(t, db, 64); got != 0 {
		t.Fatalf("%d placements cached by a demoted writer, want none", got)
	}
	var ch models.Channel
	if err := db.First(&ch, "id = ?", 500).Error; err != nil {
		t.Fatalf("reload the channel: %v", err)
	}
	if ch.CachedStatus != nil || ch.CachedUsedQuota != nil {
		t.Fatalf("a demoted writer's snapshot landed: status %v, quota %v", ch.CachedStatus, ch.CachedUsedQuota)
	}
}

// 写者在两批之间卡过了租约期（预检时租约还在）：第一批落库，第二批的续约
// 在它自己的事务里失败——被挡下，连同之后的批次一起。答案带着已经落了的
// 批次写了多少。
func TestCacheBatchesStopWhereTheLeaseRunsOut(t *testing.T) {
	ctx := context.Background()
	db, holder, now := leaseDB(t)
	const n = cacheStateBatch + 2
	chs := make([]models.Channel, 0, n)
	pls := make([]models.ChannelPlacement, 0, n)
	rows := make(map[int]*newapi.Channel, n)
	for i := 1; i <= n; i++ {
		chs = append(chs, models.Channel{Id: 1000 + i, WantStatus: 1})
		pls = append(pls, models.ChannelPlacement{ChannelId: 1000 + i, PoolId: 65, State: "created", NewapiChannelId: np(i)})
		rows[i] = &newapi.Channel{ID: i, Status: 1, UsedQuota: int64(i)}
	}
	if err := db.CreateInBatches(chs, 200).Error; err != nil {
		t.Fatalf("seed the channels: %v", err)
	}
	if err := db.CreateInBatches(pls, 200).Error; err != nil {
		t.Fatalf("seed the placements: %v", err)
	}
	var stalls atomic.Int64
	spy := watchLease(t, db)
	spy.afterCache = func() {
		// The first batch has committed its statement: the writer stalls here
		// past the lease TTL before the second batch begins.
		if stalls.Add(1) == 1 {
			now.Add(int64((2 * syncinfra.LeaseTTL).Seconds()))
		}
	}

	written, err := CacheStatesFenced(ctx, db, 65, rows, holder)
	if !errors.Is(err, syncinfra.ErrLeaseLost) {
		t.Fatalf("a writer stalled past the lease TTL: err = %v, want ErrLeaseLost at the batch after the stall", err)
	}
	if written != cacheStateBatch || cachedCount(t, db, 65) != cacheStateBatch {
		t.Fatalf("written = %d, cached = %d, want exactly the first batch's %d — the stalled writer's second batch must not land", written, cachedCount(t, db, 65), cacheStateBatch)
	}
}
