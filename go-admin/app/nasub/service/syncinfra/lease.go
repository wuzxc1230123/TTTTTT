package syncinfra

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ErrLeaseLost answers a Fence that failed: this process's lease was taken
// over (or expired) while it worked, so the write it was about to make must
// not happen — the new writer is already writing.
var ErrLeaseLost = errors.New("nasub worker lease lost: another writer took over")

// LeaseGuard is the DB-side fencing lease over nasub_worker_lease (one row,
// id = 1). The advisory lock elects the writer; this guard proves, atomically
// at write time, that the election still stands. All statements are portable
// SQL (no FOR UPDATE, no NOW()): the row's primary key makes every CAS a
// single-row UPDATE, and DB row locking is the serialization point — so the
// same code runs on MySQL, PostgreSQL and the sqlite test databases.
//
// Clock note: comparisons run on the writer's own clock (time.Now). Replicas
// are expected NTP-synchronized, the same assumption the placement
// NextAttemptAt lease already makes; a skew over the TTL breaks fencing the
// same way it breaks the push lease.
type LeaseGuard struct {
	DB  *gorm.DB
	id  string // the fencing token, fresh per Claim
	ttl time.Duration
	Now func() time.Time
}

// LeaseTTL is how long an un-renewed lease stays claimable-proof: a writer
// gone silent this long is presumed dead (or demoted), and a replacement may
// steal the lease. Renewals run five times inside a TTL.
const LeaseTTL = 30 * time.Second

// NewLeaseGuard builds a guard with a fresh random fencing token and the
// default TTL.
func NewLeaseGuard(db *gorm.DB) *LeaseGuard {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		// A non-random token weakens fencing (two replicas could mint the
		// same id and both pass the CAS); randomness must not be skipped.
		panic("lease guard: no randomness: " + err.Error())
	}
	return &LeaseGuard{DB: db, id: hex.EncodeToString(buf), ttl: LeaseTTL,
		Now: time.Now}
}

// Claim takes the lease: the row is created if missing, then stolen only when
// free — expired, released, or already ours (a restarted writer on the same
// process gets a new token, so "already ours" means an expired row we just
// wrote). true when this guard now holds it; false means another writer's
// lease is still fresh and the caller must stay a reader.
func (g *LeaseGuard) Claim(ctx context.Context) (bool, error) {
	now := g.Now().Unix()
	// The row is created when missing (OnConflict DoNothing keeps the race
	// between two first-time replicas to one winner per statement); the
	// UPDATE that follows is the real CAS.
	if err := g.DB.WithContext(ctx).
		Clauses(clause.OnConflict{DoNothing: true}).
		Create(&workerLeaseRow{ID: 1}).Error; err != nil {
		return false, err
	}
	res := g.DB.WithContext(ctx).Exec(
		`UPDATE nasub_worker_lease SET writer_id = ?, lease_until = ?
		 WHERE id = 1 AND (writer_id = ? OR lease_until < ?)`,
		g.id, now+int64(g.ttl.Seconds()), g.id, now)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// Renew extends the lease; false means it is no longer ours (expired and
// stolen) — the caller must demote itself.
func (g *LeaseGuard) Renew(ctx context.Context) (bool, error) {
	return g.renew(ctx, g.DB)
}

func (g *LeaseGuard) renew(ctx context.Context, db *gorm.DB) (bool, error) {
	res := db.WithContext(ctx).Exec(
		`UPDATE nasub_worker_lease SET lease_until = ?
		 WHERE id = 1 AND writer_id = ? AND lease_until > ?`,
		g.Now().Unix()+int64(g.ttl.Seconds()), g.id, g.Now().Unix())
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// Fence is the write gate: it renews the lease atomically and true answers
// "you may write". false means ErrLeaseLost territory: abort the write.
//
// Renew's changed-rows signal has one blind spot: the monitor heartbeat
// (leaseCheck) and a Fence landing in the SAME wall-clock second compute the
// same expiry (now+TTL), and MySQL counts a same-value UPDATE as zero rows —
// the rightful writer reads that as "stolen". So a false Renew falls back to
// Held: the row still carrying our token with a live expiry is proof the lease
// never left. A genuinely stolen one fails Held on the writer_id, an expired
// one on the expiry — both still abort the write.
func (g *LeaseGuard) Fence(ctx context.Context) bool {
	return g.FenceOn(ctx, g.DB)
}

// FenceOn is Fence on db — the caller's transaction. There the renewal is
// that transaction's own statement: it commits (or rolls back) together with
// the writes it gates, and a successor's Claim, which has to update the same
// row, waits until they have. Renewed outside the transaction, the lease is
// extended for a writer whose transaction then stalls past the TTL: the
// successor claims, the stalled writer commits all the same, and both wrote.
func (g *LeaseGuard) FenceOn(ctx context.Context, db *gorm.DB) bool {
	ok, err := g.renew(ctx, db)
	if err == nil && ok {
		return true
	}
	return g.held(ctx, db)
}

// Held reports whether the lease is this guard's right now (read-only; the
// monitor uses it as a second opinion, Fence/Renew remain the authority).
func (g *LeaseGuard) Held(ctx context.Context) bool {
	return g.held(ctx, g.DB)
}

func (g *LeaseGuard) held(ctx context.Context, db *gorm.DB) bool {
	var row workerLeaseRow
	if err := db.WithContext(ctx).Raw(
		`SELECT writer_id, lease_until FROM nasub_worker_lease WHERE id = 1`).
		Scan(&row).Error; err != nil {
		return false
	}
	return row.WriterID == g.id && row.LeaseUntil > g.Now().Unix()
}

// Release drops the lease early so a replacement writer (the same process
// after demotion, or another replica) claims without waiting out the TTL.
// Best-effort: a lost race here costs the successor at most one TTL.
func (g *LeaseGuard) Release(ctx context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = g.DB.WithContext(ctx).Exec(
		`UPDATE nasub_worker_lease SET lease_until = 0 WHERE id = 1 AND writer_id = ?`,
		g.id).Error
}

// workerLeaseRow mirrors models.WorkerLease for the guard's statements; the
// model stays the migration's source of truth. Kept local so syncinfra does
// not import models (both are leaves; the table name is the contract).
type workerLeaseRow struct {
	ID         uint8
	WriterID   string
	LeaseUntil int64
}

func (*workerLeaseRow) TableName() string { return "nasub_worker_lease" }
