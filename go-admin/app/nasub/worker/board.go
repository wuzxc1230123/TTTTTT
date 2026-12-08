package worker

import (
	"context"
	"log"
	"sync"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/board"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/syncinfra"
)

// boardLoop keeps the platform board's cached data package fresh (首页数据
// 看板): every Tunables.BoardEvery (extend.nasub.boardevery, default 180s)
// it fetches each live pool — a pool whose stat fingerprint did not move keeps
// its previous usage series — and stores the package, or, when nothing
// moved, only the heartbeat. Readers never reach the pools — however many
// pages poll, the sites see one round per interval and nothing more, and a
// quiet board costs a one-column UPDATE instead of the fat payload rewrite.
// The first round runs immediately, so a restarted writer refills the cache
// without waiting an interval. Errors only log: the previous package stays
// served, it just ages.
func boardLoop(ctx context.Context, orm *gorm.DB) {
	r := newBoardRunner(orm)
	r.round(ctx)
	t := time.NewTicker(runtime.Tune().BoardEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			r.round(ctx)
		}
	}
}

// boardRunner is the board pass's memory across rounds: the per-pool fetch
// state that decides which usage series may be carried.
type boardRunner struct {
	orm    *gorm.DB
	fs     *board.FetchState
	pools  func() *connection.Pools     // the live set
	budget func() *syncinfra.Budget     // the shared read budget
	egress func() *syncinfra.EgressPool // the shared egress routes

	mu    sync.Mutex
	slots map[int64]int // the route a pool's last call left on: Take hands it to Note
}

// newBoardRunner wires the pass to the shared read budget the way every other
// read is wired (Egress.TakeWait): each upstream call of a round takes one
// token on an available egress route — the proxies included — and its
// outcome is fed back on the route it left on, so a 429 cools that route.
// Before, the pass asked the direct route alone through a hand-written
// Allow, the one read the proxy pool did not carry; and earlier still it
// took one token per pool, asked the site twice, and only logged a rate
// limit while every other read of that pool backed off.
func newBoardRunner(orm *gorm.DB) *boardRunner {
	r := &boardRunner{orm: orm, pools: runtime.Pools, budget: runtime.Budget, egress: runtime.Egress,
		slots: map[int64]int{}}
	r.fs = &board.FetchState{
		Take: func(ctx context.Context, poolID int64) (context.Context, bool) {
			b := r.budget()
			if b == nil {
				return ctx, true
			}
			pctx, slot, ok := r.routes().TakeWait(ctx, b, poolID, 0)
			if ok {
				r.mu.Lock()
				r.slots[poolID] = slot
				r.mu.Unlock()
			}
			return pctx, ok
		},
		Note: func(poolID int64, err error) {
			r.mu.Lock()
			slot := r.slots[poolID]
			r.mu.Unlock()
			noteUpstreamLimit(r.budget(), poolID, slot, err)
		},
	}
	return r
}

// routes answers the egress routes, never nil: an unwired runtime (tests)
// gets the direct route alone.
func (r *boardRunner) routes() *syncinfra.EgressPool {
	if r.egress != nil {
		if e := r.egress(); e != nil {
			return e
		}
	}
	return syncinfra.NewEgressPool(nil)
}

// cooling answers whether any of the pool's routes is cooling off an upstream
// 429 — the site asked for time, whichever route asked it.
func (r *boardRunner) cooling(b *syncinfra.Budget, poolID int64) bool {
	if b == nil {
		return false
	}
	e := r.routes()
	for slot := 0; slot < e.Size(); slot++ {
		if b.IsCooling(poolID, slot) {
			return true
		}
	}
	return false
}

// round is one fetch-store pass: read the cached package (for the
// stale-carry of pools this round cannot answer, and as the content guard's
// baseline), fetch, and store — or, when the content did not move, only
// touch the heartbeat: the stored package, its version and its payload stay
// exactly as they are, and the next reader polling with the version gets
// {unchanged:true} instead of the re-download the always-restamped version
// forced. A round that finds no pools still writes the empty package — the
// page's 空态 beats a package that outlives its pools.
func (r *boardRunner) round(ctx context.Context) {
	if r.orm == nil {
		return
	}
	var live []*connection.Pool
	if pools := r.pools(); pools != nil {
		budget := r.budget()
		for _, p := range pools.List() {
			// The pool's routes are cooling off an upstream 429: this round
			// does not ask it at all, and the board keeps its previous
			// numbers as stale instead of dropping the site.
			if p.Reason == "" && r.cooling(budget, p.ID) {
				cp := *p
				cp.Reason = "限流退避中"
				live = append(live, &cp)
				continue
			}
			live = append(live, p)
		}
	}
	prev, _, _ := board.Load(ctx, r.orm)
	pkg := board.RoundWith(ctx, r.orm, live, prev, r.fs)
	if board.SameContent(prev, pkg) {
		if err := board.Touch(ctx, r.orm); err != nil {
			log.Printf("board pass: touch: %v", err)
		}
		return
	}
	pkg.GeneratedAt = time.Now().Unix()
	if err := board.Save(ctx, r.orm, pkg); err != nil {
		log.Printf("board pass: save: %v", err)
	}
}
