package worker

import (
	"context"
	"log"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/board"
	"go-admin/app/nasub/service/connection"
)

// boardLoop keeps the platform board's cached data package fresh (首页数据
// 看板): every Tunables.BoardEvery (extend.nasub.boardevery, default 60s) it
// fetches each live pool — a pool whose stat fingerprint did not move keeps
// its previous usage series — and stores the package, or, when nothing
// moved, only the heartbeat. Readers never reach the pools — however many
// pages poll, the sites see one round per interval and nothing more, and a
// quiet board costs a one-column UPDATE instead of the fat payload rewrite.
// The first round runs immediately, so a restarted writer refills the cache
// without waiting an interval. Errors only log: the previous package stays
// served, it just ages.
func boardLoop(ctx context.Context, orm *gorm.DB) {
	r := &boardRunner{orm: orm, fs: &board.FetchState{}}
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
	orm *gorm.DB
	fs  *board.FetchState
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
		if pools := runtime.Pools(); pools != nil {
			budget := runtime.Budget()
			for _, p := range pools.List() {
				// Account board calls against the shared per-pool budget: a
				// pool in upstream 429 cooldown keeps its previous numbers as
				// stale instead of vanishing from the board.
				if p.Reason == "" && budget != nil && (budget.IsCooling(p.ID, 0) || !budget.Allow(ctx, p.ID, 0, 1)) {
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
