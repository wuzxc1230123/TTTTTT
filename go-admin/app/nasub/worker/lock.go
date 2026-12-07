// Package worker runs the module's background jobs: the push worker that
// creates submitted channels on their pools and brings created ones in line,
// the channel-row refresh that feeds the snapshot columns (D16), and the log
// syncer. One replica runs them, under a lock it holds on a database
// connection of its own (design doc D8/C1): gorm's pool would hand the
// statement to a different connection, and the lock belongs to a connection.
package worker

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"time"

	"github.com/go-admin-team/go-admin-core/v2/sdk"
	"github.com/go-admin-team/go-admin-core/v2/sdk/pkg"
)

// lockName is the advisory lock's key: the same on every replica.
const lockName = "nasub_worker"

// singleWriter holds the lock on a connection it keeps for itself, renewing it
// (MySQL's GET_LOCK expires with the connection; PostgreSQL's session advisory
// lock does not need renewal, releasing works the same way).
type singleWriter struct {
	conn *sql.Conn
}

// acquire takes the lock, waiting up to wait, and returns nil when it did not
// get it (another replica is the writer).
func acquire(ctx context.Context, wait time.Duration) (*singleWriter, error) {
	// The connection comes from the framework's pool by hand: everything else
	// the process does goes through gorm, which does not pin a connection, and
	// the lock follows the connection, not the goroutine.
	db, err := sdk.Runtime.GetDbByTenant("*").DB()
	if err != nil {
		return nil, err
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	var got bool
	switch sdk.Runtime.GetDbByTenant("*").Dialector.Name() {
	case "mysql":
		var res sql.NullString
		if err := conn.QueryRowContext(ctx, "SELECT GET_LOCK(?, ?)", lockName, int(wait.Seconds())).Scan(&res); err != nil {
			conn.Close()
			return nil, err
		}
		got = res.Valid && res.String == "1"
	case "postgres":
		// pg_try_advisory_lock: no wait server-side; the caller's retry loop
		// is the wait, which keeps the whole thing cancelable.
		if err := conn.QueryRowContext(ctx, "SELECT pg_try_advisory_lock(hashtext($1))", lockName).Scan(&got); err != nil {
			conn.Close()
			return nil, err
		}
	default:
		conn.Close()
		return nil, fmt.Errorf("worker lock: driver %q has no advisory lock", sdk.Runtime.GetDbByTenant("*").Dialector.Name())
	}
	if !got {
		conn.Close()
		return nil, nil
	}
	return &singleWriter{conn: conn}, nil
}

// release drops the lock and the connection holding it.
func (s *singleWriter) release(ctx context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	switch sdk.Runtime.GetDbByTenant("*").Dialector.Name() {
	case "mysql":
		s.conn.ExecContext(ctx, "SELECT RELEASE_LOCK(?)", lockName)
	case "postgres":
		s.conn.ExecContext(ctx, "SELECT pg_advisory_unlock(hashtext($1))", lockName)
	}
	s.conn.Close()
}

// lockPingTimeout bounds one liveness ping: the monitor pings and renews the
// fencing lease on the same goroutine, so an unbounded ping on a hung
// connection deferred the renewal past the lease TTL — the successor claimed
// while this writer still believed itself the writer. A ping that cannot
// answer in 5s IS a lost connection.
const lockPingTimeout = 5 * time.Second

// held pings the connection: a lost connection lost the lock with it. true
// while the lock is this process's.
func (s *singleWriter) held(ctx context.Context) bool {
	pctx, cancel := context.WithTimeout(ctx, lockPingTimeout)
	defer cancel()
	return s.conn.PingContext(pctx) == nil
}

var _ = pkg.GenerateMsgIDFromContext
var _ = log.Print
