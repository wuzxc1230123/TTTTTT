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

// renew extends the lease and reports whether the row changed. The last
// predicate leaves out a row already at that expiry, on purpose: the two
// readers below then see the same "unchanged" answer on every database —
// MySQL counts a same-value UPDATE as zero rows, SQLite and PostgreSQL as one
// — and both fall back to asking the row.
func (g *LeaseGuard) renew(ctx context.Context, db *gorm.DB) (bool, error) {
	until := g.Now().Unix() + int64(g.ttl.Seconds())
	res := db.WithContext(ctx).Exec(
		`UPDATE nasub_worker_lease SET lease_until = ?
		 WHERE id = 1 AND writer_id = ? AND lease_until > ? AND lease_until <> ?`,
		until, g.id, g.Now().Unix(), until)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// Heartbeat is the monitor's renewal. false means the lease is no longer this
// guard's — expired and stolen, or released — and the writer must step down.
//
// An unchanged row is not read as that: a Fence landing in the same
// wall-clock second computed the same expiry (see renew), and a writer taking
// that for "stolen" stood down while it still held the lease. So the row is
// asked, and one still carrying our token with a live expiry keeps the writer;
// a stolen one fails on the writer_id, an expired one on the expiry. A failed
// statement comes back as the error it is — the monitor decides how many of
// those it tolerates before stepping down.
func (g *LeaseGuard) Heartbeat(ctx context.Context) (bool, error) {
	ok, err := g.renew(ctx, g.DB)
	if err != nil {
		return false, err
	}
	if ok {
		return true, nil
	}
	return g.held(ctx, g.DB)
}

// Fence is the write gate: it renews the lease atomically and true answers
// "you may write". false means ErrLeaseLost territory: abort the write.
//
// An unchanged row (the same-second case Heartbeat describes) or a failed
// renewal falls back to asking the row, so the blind spot passes and a stolen
// or expired lease still fails.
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
	held, _ := g.held(ctx, db) // asked inside the same transaction as the write
	return held
}

// Held reports whether the lease is this guard's right now — a read, no
// renewal (Heartbeat and Fence remain the authorities).
func (g *LeaseGuard) Held(ctx context.Context) bool {
	held, _ := g.held(ctx, g.DB)
	return held
}

// held asks the row whether the lease is this guard's right now: our token
// and an expiry still in the future.
func (g *LeaseGuard) held(ctx context.Context, db *gorm.DB) (bool, error) {
	var row workerLeaseRow
	if err := db.WithContext(ctx).Raw(
		`SELECT writer_id, lease_until FROM nasub_worker_lease WHERE id = 1`).
		Scan(&row).Error; err != nil {
		return false, err
	}
	return row.WriterID == g.id && row.LeaseUntil > g.Now().Unix(), nil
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
