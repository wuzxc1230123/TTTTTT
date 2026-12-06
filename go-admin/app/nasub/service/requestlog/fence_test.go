package requestlog

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/syncinfra"
)

// leaseRenewals 数提交事务里对租约表的语句有几条跑在事务上（ConnPool 是
// 事务）、几条跑在事务外。
type leaseRenewals struct {
	inTx, outside atomic.Int64
}

func watchLeaseRenewals(t *testing.T, db *gorm.DB) *leaseRenewals {
	t.Helper()
	w := &leaseRenewals{}
	if err := db.Callback().Raw().After("gorm:raw").Register("test:lease_renewals", func(s *gorm.DB) {
		if !strings.Contains(s.Statement.SQL.String(), "nasub_worker_lease") {
			return
		}
		if _, inTx := s.Statement.ConnPool.(gorm.TxCommitter); inTx {
			w.inTx.Add(1)
			return
		}
		w.outside.Add(1)
	}); err != nil {
		t.Fatalf("register the spy: %v", err)
	}
	return w
}

// commit 的写门禁跑在它自己的事务上。续约是「行 + 游标」这个事务的第一条
// 语句，与它们一起落、一起作废，接替者认领时要等这个事务结束。跑在事务
// 之外的话（Fence 而不是 FenceOn），租约为一个随后卡过租约期的写者续了
// 期：接替者认领成功，卡住的事务回过神来照样提交，游标被两边各写一次。
func TestCommitFencesOnItsOwnTransaction(t *testing.T) {
	db := testDB(t)
	if err := db.AutoMigrate(&models.WorkerLease{}); err != nil {
		t.Fatalf("migrate the lease table: %v", err)
	}
	ctx := context.Background()
	g := syncinfra.NewLeaseGuard(db)
	if ok, err := g.Claim(ctx); err != nil || !ok {
		t.Fatalf("claim: ok=%v err=%v", ok, err)
	}
	spy := watchLeaseRenewals(t, db) // after the claim: its own UPDATE is not a renewal

	rows := []models.RequestLog{{PoolId: 7, CreatedAt: 1_800_0000, LogId: 1, OwnerUserId: 9, SupplyId: 3, ChannelId: 10001, Type: 2, ModelName: "m", Quota: 11}}
	if n, err := commit(ctx, db, g, 7, rows, 1_800_0100, 0, 0); err != nil || n != 1 {
		t.Fatalf("commit under the lease: n=%d err=%v, want the row stored", n, err)
	}
	if got := spy.inTx.Load(); got != 1 {
		t.Fatalf("the lease was renewed %d times inside the commit's transaction, want once — renewed outside it, the gate does not cover the writes", got)
	}
	if got := spy.outside.Load(); got != 0 {
		t.Fatalf("the lease was renewed %d times outside the commit's transaction, want never", got)
	}
	if c := cursorOf(t, db, 7); c.CursorAt != 1_800_0100 {
		t.Fatalf("cursor = %d, want 18000100", c.CursorAt)
	}

	// 租约被顶替：门禁挡下，行与游标都不落。
	if err := db.Exec(`UPDATE nasub_worker_lease SET writer_id = 'thief' WHERE id = 1`).Error; err != nil {
		t.Fatalf("stage the steal: %v", err)
	}
	more := []models.RequestLog{{PoolId: 7, CreatedAt: 1_800_0050, LogId: 2, OwnerUserId: 9, SupplyId: 3, ChannelId: 10001, Type: 2, ModelName: "m", Quota: 22}}
	n, err := commit(ctx, db, g, 7, more, 1_800_0200, 0, 0)
	if !errors.Is(err, syncinfra.ErrLeaseLost) || n != 0 {
		t.Fatalf("commit after the takeover: n=%d err=%v, want nothing stored and ErrLeaseLost", n, err)
	}
	if got, _ := countRows(t, db); got != 1 {
		t.Fatalf("%d rows stored, want 1 — a demoted writer must store nothing", got)
	}
	if c := cursorOf(t, db, 7); c.CursorAt != 1_800_0100 {
		t.Fatalf("cursor = %d after the takeover, want it left where the rightful writer put it", c.CursorAt)
	}
}
