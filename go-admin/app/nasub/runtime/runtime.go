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
	"go-admin/app/nasub/service/logstore"
	"go-admin/app/nasub/service/secret"
	ext "go-admin/config"
)

type rt struct {
	box   *secret.Box
	mongo *logstore.Lazy
	pools atomic.Pointer[connection.Pools] // nil until pools are stored
}

var the rt

// Setup builds the box, dials the synced-log store in the background and opens
// the stored pools. No pool stored yet is the first-run state, not a failure:
// everything that needs a pool answers "not configured" until one is saved.
// Any other error is logged and leaves the set empty rather than fatal — the
// framework is already serving, and the pools answer with their Reason.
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
	the.mongo = logstore.Dial(ctx, cfg.Mongo.URI, cfg.Mongo.DB, 30*time.Second)

	orm := sdk.Runtime.GetDbByTenant("*")
	pools, err := connection.Load(ctx, orm, box, the.mongo.Reader)
	if err != nil {
		if err == connection.ErrUnavailable {
			log.Print("nasub: 尚未配置号池，先在后台添加")
		} else {
			log.Printf("nasub: 打开号池失败：%v", err)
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
	pools, err := connection.Load(ctx, Orm(), the.box, the.mongo.Reader)
	if err != nil {
		if err != connection.ErrUnavailable {
			log.Printf("nasub: 重载号池失败：%v", err)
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

// Mongo is the synced-log store, nil before Setup.
func Mongo() *logstore.Lazy { return the.mongo }

// Orm is the default database, the only one under D17's single-tenant rule.
func Orm() *gorm.DB { return sdk.Runtime.GetDbByTenant("*") }
