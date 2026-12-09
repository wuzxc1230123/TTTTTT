// lease.go is the single-writer lease for the nasub background rounds: one
// holder per deployment, CAS-claimed with a TTL, so N app instances run one
// sync fleet instead of N (the push CAS claims stay per-row safe regardless —
// the lease exists to stop duplicated site calls and cursor interleaving,
// not to fix correctness).
package syncinfra

import (
	"fmt"
	"time"

	plog "github.com/go-admin-team/go-admin-core/v2/logger"
	"gorm.io/gorm"
)

// LeaseTTL is the lease's lifetime without a heartbeat; a holder refreshes
// it every round, a crashed holder loses it within the TTL.
const LeaseTTL = 30 * time.Second

// LeaseSlot 是租约行的槽位：每个后台舰队占一行，互不挤占。共抢一行时，
// 节拍快的舰队每轮续租，节拍慢的几乎总在 TTL 内撞墙——整轮整轮地让路。
// 行 id 即槽位号（nasub_worker_lease 按行分槽，无列变更、无迁移）。
const (
	LeaseSlotPush   int64 = 1 // 渠道推送（sweep 与生命周期对账）
	LeaseSlotKeyLog int64 = 2 // 密钥请求日志同步
	LeaseSlotSettle int64 = 3 // 结算出账（每日按天按模型重算对账）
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

// Lease is the per-process handle: identity is fixed, held-ness is checked
// against the DB every round.
type Lease struct {
	orm  *gorm.DB
	who  string
	row  int64
	held bool
}

// NewLease builds the handle for one fleet slot; identity distinguishes
// holders within the row.
func NewLease(orm *gorm.DB, who string, slot int64) *Lease {
	return &Lease{orm: orm, who: who, row: slot}
}

// Acquire tries to take (or extend) the lease for this round. true = this
// process is the writer for the next TTL; false = someone else holds it.
// The CAS update is the whole protocol: exactly one UPDATE moves HeldUntil.
// 轮内随时可再调（持有者命中 holder = 自己即续期）——长轮用它续租，别让
// 一轮跑过 TTL 被别的实例截胡。
func (l *Lease) Acquire(now int64) bool {
	until := now + int64(LeaseTTL/time.Second)
	// 空行自举：先补行（主键防并发双插），再 CAS
	if err := l.orm.Where("id = ?", l.row).FirstOrCreate(&WorkerLease{ID: l.row, HeldUntil: 0}).Error; err != nil {
		// 读不了库：沿用进程内的旧结论，别抖——但要喊出来：租约表缺失/库
		// 不可用时整支舰队每轮静默让路（推送不推、日志不同步），没有这行
		// 日志就只剩「worker 好像没跑」的谜面。
		plog.Errorf("nasub worker lease %d bootstrap: %s", l.row, err)
		return l.held
	}
	res := l.orm.Model(&WorkerLease{}).
		Where("id = ? AND (held_until <= ? OR holder = ?)", l.row, now, l.who).
		Updates(map[string]interface{}{"held_until": until, "holder": l.who})
	if res.Error != nil {
		plog.Errorf("nasub worker lease %d acquire: %s", l.row, res.Error)
		return l.held
	}
	// 判定不看 RowsAffected：MySQL 的 affected rows 是「变更行数」——同
	// 一秒内的续租写的是同值（held_until/holder 都没变），恒报 0 行，拿它
	// 当「租约易主」读，日志同步舰队的站点级续租（与轮首续租同秒、同值）
	// 就在第一个站点前整轮让路，一行日志没有（SQLite 报「匹配行数」恒为
	// 1，单测永远踩不中）。回读一行让行本身说话：现在是不是我们持有，与
	// SQL 方言无关。
	var row WorkerLease
	if err := l.orm.Where("id = ?", l.row).Take(&row).Error; err != nil {
		plog.Errorf("nasub worker lease %d verify: %s", l.row, err)
		return l.held
	}
	l.held = row.Holder == l.who && row.HeldUntil >= until
	return l.held
}

// Held answers the last Acquire's verdict (a cheap guard between rounds).
func (l *Lease) Held() bool { return l.held }
