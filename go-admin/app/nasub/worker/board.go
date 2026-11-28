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
// fetches each live pool's site-level stats and rewrites the single cached
// row the read API serves. Readers never reach the pools — however many
// pages poll, the sites see one round per interval and nothing else. The
// first round runs immediately, so a restarted writer refills the cache
// without waiting an interval. Errors only log: the previous package stays
// served, it just ages.
func boardLoop(ctx context.Context, orm *gorm.DB) {
	boardRound(ctx, orm)
	t := time.NewTicker(runtime.Tune().BoardEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			boardRound(ctx, orm)
		}
	}
}

// boardRound is one fetch-store pass: read the cached package (for the
// stale-carry of pools this round cannot answer), fetch, save. A round that
// finds no pools still writes the empty package — the page's 空态 beats a
// package that outlives its pools.
func boardRound(ctx context.Context, orm *gorm.DB) {
	if orm == nil {
		return
	}
	var live []*connection.Pool
	if pools := runtime.Pools(); pools != nil {
		live = pools.List()
	}
	prev, _ := board.Load(ctx, orm)
	pkg := board.Round(ctx, orm, live, prev)
	if err := board.Save(ctx, orm, pkg); err != nil {
		log.Printf("board pass: save: %v", err)
	}
}
