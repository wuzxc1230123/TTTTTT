// lease.go is the single-writer lease for the nasub background rounds: one
// holder per deployment, CAS-claimed with a TTL, so N app instances run one
// sync fleet instead of N (the push CAS claims stay per-row safe regardless —
// the lease exists to stop duplicated site calls and cursor interleaving,
// not to fix correctness).
package syncinfra

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sync"
	"time"

	plog "github.com/go-admin-team/go-admin-core/v2/logger"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// LeaseTTL is the lease's lifetime without a heartbeat. Long remote calls
// refresh it between bounded chunks; a crashed holder is recoverable after
// this interval.
const LeaseTTL = 2 * time.Minute

// keepAliveEvery is the heartbeat cadence (TTL/3 — a heartbeat must fail well
// before the lease expires). A package variable so tests can shorten the
// wait; production never touches it.
var keepAliveEvery = LeaseTTL / 3

// LeaseSlot 是租约行的槽位：每个后台舰队占一行，互不挤占。共抢一行时，
// 节拍快的舰队每轮续租，节拍慢的几乎总在 TTL 内撞墙——整轮整轮地让路。
// 行 id 即槽位号（nasub_worker_lease 按行分槽，无列变更、无迁移）。
const (
	LeaseSlotPush   int64 = 1 // 渠道推送（sweep 与生命周期对账）
	LeaseSlotKeyLog int64 = 2 // 密钥请求日志同步
	LeaseSlotSettle int64 = 3 // 结算出账（每日按天按模型重算对账）
	LeaseSlotBoard  int64 = 4 // 首页看板单写者
)

// ErrLeaseLost is answered by Refresh when another instance took over —
// the holder must drop its round mid-flight.
var ErrLeaseLost = fmt.Errorf("worker lease lost to another instance")

// WorkerLease is the DB-backed fencing row (nasub_worker_lease, 一行一舰
// 队，id = 槽位号). all columns are unix seconds; HeldUntil is the CAS pivot.
type WorkerLease struct {
	ID        int64  `gorm:"primaryKey;autoIncrement:false"`
	HeldUntil int64  // 租约到期时刻（unix 秒）
	Holder    string // 持有者标识（主机名+pid+舰队名）
}

func (*WorkerLease) TableName() string { return "nasub_worker_lease" }

// Lease is a process handle with a fresh fencing identity for every round.
type Lease struct {
	mu    sync.Mutex
	orm   *gorm.DB
	who   string
	row   int64
	held  bool
	owner string // Unique per round; checkpoint writes use this generation.
}

// NewLease builds the handle for one fleet slot; identity distinguishes
// holders within the row.
func NewLease(orm *gorm.DB, who string, slot int64) *Lease {
	return &Lease{orm: orm, who: who, row: slot}
}

// Acquire starts a new round and tries to take the lease. Call Renew inside a
// round; a holder that lost ownership must not reacquire midway through the
// same round after another process has started work.
func (l *Lease) Acquire(now int64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.held = false
	if err := l.orm.Clauses(clause.OnConflict{DoNothing: true}).Create(&WorkerLease{ID: l.row}).Error; err != nil {
		plog.Errorf("nasub worker lease %d bootstrap: %s", l.row, err)
		return false
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		plog.Errorf("nasub worker lease token: %s", err)
		return false
	}
	owner := l.who + ":" + hex.EncodeToString(random[:])
	until := now + int64(LeaseTTL/time.Second)
	res := l.orm.Model(&WorkerLease{}).
		Where("id = ? AND (held_until <= ? OR holder = ?)", l.row, now, l.owner).
		Updates(map[string]interface{}{"held_until": until, "holder": owner})
	if res.Error != nil {
		plog.Errorf("nasub worker lease %d acquire: %s", l.row, res.Error)
		return false
	}
	l.owner = owner
	return l.verify(until)
}

// Renew extends a lease already acquired for the current round. Any database
// error or ownership mismatch fails closed and permanently drops this round.
func (l *Lease) Renew(now int64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.held {
		return false
	}
	until := now + int64(LeaseTTL/time.Second)
	res := l.orm.Model(&WorkerLease{}).
		Where("id = ? AND holder = ? AND held_until > ?", l.row, l.owner, now).
		Update("held_until", until)
	if res.Error != nil {
		plog.Errorf("nasub worker lease %d renew: %s", l.row, res.Error)
		l.held = false
		return false
	}
	return l.verify(until)
}

func (l *Lease) verify(until int64) bool {
	// 判定不看 RowsAffected：MySQL 的 affected rows 是「变更行数」——同
	// 一秒内的续租写的是同值（held_until/holder 都没变），恒报 0 行，拿它
	// 当「租约易主」读，日志同步舰队的站点级续租（与轮首续租同秒、同值）
	// 就在第一个站点前整轮让路，一行日志没有（SQLite 报「匹配行数」恒为
	// 1，单测永远踩不中）。回读一行让行本身说话：现在是不是我们持有，与
	// SQL 方言无关。
	var row WorkerLease
	if err := l.orm.Where("id = ?", l.row).Take(&row).Error; err != nil {
		plog.Errorf("nasub worker lease %d verify: %s", l.row, err)
		l.held = false
		return false
	}
	l.held = row.Holder == l.owner && row.HeldUntil >= until
	return l.held
}

// Held answers the last Acquire's verdict (a cheap guard between rounds).
func (l *Lease) Held() bool { l.mu.Lock(); defer l.mu.Unlock(); return l.held }

// Slot and Holder let a checkpoint write fence itself in the same database
// statement that commits it. A prior in-memory Held result is not a fence.
func (l *Lease) Slot() int64    { return l.row }
func (l *Lease) Holder() string { l.mu.Lock(); defer l.mu.Unlock(); return l.owner }

// KeepAlive cancels the active round on lease loss. Stop it before Acquire.
func (l *Lease) KeepAlive(parent context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(keepAliveEvery)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if !l.Renew(time.Now().Unix()) {
					cancel()
					return
				}
			}
		}
	}()
	return ctx, func() { cancel(); <-done }
}
