// Package runtime is the module's process-wide state: the master-key box, the
// synced-log store, and the pool set. It is built once, after the startup
// checks pass and before the routes answer, and Reload swaps the pool set in
// place — the single process sees its own change, so nothing restarts
// (design doc D9).
//
// The retry ticker that lives here moves to the worker's lock-protected
// schedule when the worker arrives (P2); until then it is this process's own
// loop, which is correct for the single-replica deployment the design starts
// from.
package runtime

import (
	"context"
	"log"
	"sync/atomic"
	"time"

	"github.com/go-admin-team/go-admin-core/v2/sdk"
	"gorm.io/gorm"

	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/secret"
	ext "go-admin/config"
)

type rt struct {
	box   *secret.Box
	pools atomic.Pointer[connection.Pools] // nil until pools are stored
	tune  Tunables                         // set by Setup, zero (defaults) before it
}

// Tunables are the worker's rhythms, read once from extend.nasub at Setup:
// the channel-snapshot interval, the site-pass interval, the board-package
// interval, the audit retention and the proof session window. Zero fields
// answer their defaults, so a Setup that never ran (tests) still gets sane
// numbers.
type Tunables struct {
	ChannelEvery time.Duration
	SiteEvery    time.Duration
	BoardEvery   time.Duration
	AuditKeep    time.Duration
	ProofTTL     time.Duration
}

// Tune answers the current tunables with per-field defaults filled in.
func Tune() Tunables {
	t := the.tune
	if t.ChannelEvery <= 0 {
		t.ChannelEvery = 5 * time.Minute
	}
	if t.SiteEvery <= 0 {
		t.SiteEvery = 5 * time.Minute
	}
	if t.BoardEvery <= 0 {
		t.BoardEvery = time.Minute
	}
	if t.AuditKeep <= 0 {
		t.AuditKeep = 90 * 24 * time.Hour
	}
	if t.ProofTTL <= 0 {
		t.ProofTTL = 5 * time.Minute
	}
	return t
}

var the rt

// Setup builds the box, opens the synced-log table on the app database and
// opens the stored pools. No pool stored yet is the first-run state, not a
// failure: everything that needs a pool answers "not configured" until one
// is saved. Any other error is logged and leaves the set empty rather than
// fatal — the framework is already serving, and the pools answer with their
// Reason.
func Setup(ctx context.Context) error {
	cfg, err := ext.ExtConfig.NaSub.Resolve()
	if err != nil {
		return err
	}
	box, err := secret.New(cfg.MasterKey)
	if err != nil {
		return err
	}
	the.box = box
	the.tune = Tunables{
		ChannelEvery: time.Duration(cfg.ChannelEvery) * time.Second,
		SiteEvery:    time.Duration(cfg.SiteEvery) * time.Second,
		BoardEvery:   time.Duration(cfg.BoardEvery) * time.Second,
		AuditKeep:    time.Duration(cfg.AuditKeepDays) * 24 * time.Hour,
		ProofTTL:     time.Duration(cfg.ProofTTL) * time.Second,
	}

	orm := sdk.Runtime.GetDbByTenant("*")
	pools, err := connection.Load(ctx, orm, box)
	if err != nil {
		if err == connection.ErrUnavailable {
			log.Print("nasub: 尚未配置站点，先在后台添加")
		} else {
			log.Printf("nasub: 打开站点失败：%v", err)
		}
	}
	the.pools.Store(pools) // nil on either failure: pools answer "not configured"
	// The pusher, the syncer and the pool-retry loop run under the worker's
	// single-writer lock now (app/nasub/worker), started by the router right
	// after this returns; nothing runs from here.
	return nil
}

// Reload reopens the stored pools and swaps them in whole. Called after every
// save or delete; a pool that cannot open carries its Reason rather than
// blocking the rest.
func Reload(ctx context.Context) {
	if the.box == nil {
		return
	}
	pools, err := connection.Load(ctx, Orm(), the.box)
	if err != nil {
		if err != connection.ErrUnavailable {
			log.Printf("nasub: 重载站点失败：%v", err)
			return
		}
		pools = nil // the last pool was deleted
	}
	the.pools.Store(pools)
}

// Pools is the current set, nil before anything is stored.
func Pools() *connection.Pools { return the.pools.Load() }

// Box is the master-key box, nil before Setup.
func Box() *secret.Box { return the.box }

// Orm is the default database, the only one under D17's single-tenant rule.
func Orm() *gorm.DB { return sdk.Runtime.GetDbByTenant("*") }
