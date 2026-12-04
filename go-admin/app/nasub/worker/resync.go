package worker

import (
	"context"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/errgroup"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
)

// 全量复刻执行器：管理员触发的一次性批量回读，按 站点×类（启用/停用）×页
// 把远端渠道行刷进快照列与投放缓存。与定期轮共享同一套读预算（Budget/
// EgressPool）、同一套批量落库（CacheStates/WriteSnapshots）与账单核对
// 注册；页级幂等（哈希 diff 跳过未变行），中断后重跑无害。与稳态轮的两
// 个差别：停用类也全量读（结账要的是禁用渠道的终值），UsedQuota=0 的行
// 不做逐渠道 log-stat 兜底——那是稳态 targeted 轮的活，复刻里逐渠道补会
// 把调用数放大成百万级。

const (
	resyncPoll = 5 * time.Second
	// 一页预算干涸时的让步：令牌按 180s 窗口平滑回填，短等重试同一页。
	resyncPageWait    = 3 * time.Second
	resyncPageRetries = 3
	// 单池内并发的页数上限（预算按站点各算各的，页并发只是吃满已配额）。
	resyncPagesPerPool = 4
	// 池级并发：多站点同时铺开。
	resyncPoolsInFlight = 4
)

// pageFetcher is one status class's paging read (bulk search or the list
// pages); method values off the pool API line up with this shape.
type pageFetcher func(ctx context.Context, page int) ([]newapi.ListedChannel, int, error)

// resyncLoop watches the job ledger and runs the walker when a job is open.
// Writer-only (it lives under the push worker's lock): the budget and the
// diff caches are the writer's in-process state.
func resyncLoop(ctx context.Context, orm *gorm.DB, p *Pusher) {
	tick := time.NewTicker(resyncPoll)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		job, err := channels.RunningResyncJob(ctx, orm)
		if err != nil {
			log.Printf("resync: read the ledger: %v", err)
			continue
		}
		if job == nil {
			continue
		}
		if time.Since(time.Unix(job.StartedAt, 0)) > channels.ResyncStaleAfter {
			// 无人认领的残行：到龄作废，等下一次触发。
			channels.FinishResyncJob(ctx, orm, job.Id, "failed", "任务超时未执行，作废（可重新触发）")
			continue
		}
		p.Resync(ctx, *job)
	}
}

// resyncState is the walker's shared tally, flushed to the job row per page.
type resyncState struct {
	jobID  int
	db     *gorm.DB
	pools  int
	pages  atomic.Int64
	done   atomic.Int64
	failed atomic.Int64
	skips  atomic.Int64
	hits   atomic.Int64
}

// note accounts one finished page and folds the tallies into the ledger row
// (best effort: progress is a display, not a fact the pipeline reads).
func (st *resyncState) note(kind string, rows int64) {
	st.pages.Add(1)
	switch kind {
	case "done":
		st.done.Add(1)
		st.hits.Add(rows)
	case "failed":
		st.failed.Add(1)
	case "skipped":
		st.skips.Add(1)
	}
	channels.ResyncProgress(context.Background(), st.db, st.jobID, st.pools,
		int(st.pages.Load()), int(st.done.Load()), int(st.failed.Load()), int(st.skips.Load()), st.hits.Load())
}

// Resync walks every live pool, class by class, page by page, then closes
// the job row. Context cancel (writer lost its lock / shutdown) aborts the
// walk: the row stays running until the stale grace reaps it — pages applied
// so far are already durable.
func (p *Pusher) Resync(ctx context.Context, job models.ResyncJob) {
	p.ensureMaps()
	pools := p.Pools()
	if pools == nil {
		channels.FinishResyncJob(ctx, p.DB, job.Id, "failed", "站点集未就绪")
		return
	}
	live := make([]*connection.Pool, 0, 4)
	for _, pool := range pools.List() {
		if pool.Reason == "" && pool.API != nil {
			live = append(live, pool)
		}
	}
	st := &resyncState{jobID: job.Id, db: p.DB, pools: len(live)}
	channels.ResyncProgress(ctx, p.DB, job.Id, len(live), 0, 0, 0, 0, 0)
	log.Printf("resync: job %d over %d pools", job.Id, len(live))

	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(min(len(live), resyncPoolsInFlight))
	for _, pool := range live {
		g.Go(func() error {
			p.resyncPool(gctx, pool, st)
			return nil
		})
	}
	_ = g.Wait()

	state, msg := "done", ""
	if st.failed.Load() > 0 {
		msg = "部分页失败（下一轮定期刷新自然补齐）"
		if st.done.Load() == 0 {
			state = "failed"
		}
	}
	channels.FinishResyncJob(ctx, p.DB, job.Id, state, msg)
	log.Printf("resync: job %d %s: pages=%d done=%d failed=%d skipped=%d refreshed=%d",
		job.Id, state, st.pages.Load(), st.done.Load(), st.failed.Load(), st.skips.Load(), st.hits.Load())
}

// resyncPool refreshes one pool: the enabled class in bulk when the site
// supports it (2000 rows a call, clamped forks fall back to the list pages),
// then the disabled class over the status pages. The enabled set is what the
// workspace reads most, so it goes first.
func (p *Pusher) resyncPool(ctx context.Context, pool *connection.Pool, st *resyncState) {
	if fast, ok := pool.API.(newapi.FastBulkAPI); ok {
		p.mu.Lock()
		off := p.bulkDisabled[pool.ID]
		p.mu.Unlock()
		if !off {
			if p.resyncClass(ctx, pool, st, bulkFetcher(fast, 1), bulkSearchPageSize, true) {
				p.resyncDisabled(ctx, pool, st)
				return
			}
			// 叉形部署把 /search 压回 100 行/页：撤到列表页口径重走启用类。
		}
	}
	p.resyncClass(ctx, pool, st, pool.API.RecentEnabled, newapi.ChannelPageSize, false)
	p.resyncDisabled(ctx, pool, st)
}

func (p *Pusher) resyncDisabled(ctx context.Context, pool *connection.Pool, st *resyncState) {
	p.resyncClass(ctx, pool, st, pool.API.RecentDisabled, newapi.ChannelPageSize, false)
}

// bulkFetcher pins the status class into the bulk search call.
func bulkFetcher(fast newapi.FastBulkAPI, status int) pageFetcher {
	return func(ctx context.Context, page int) ([]newapi.ListedChannel, int, error) {
		return fast.BulkChannelsByStatus(ctx, status, -1, page, bulkSearchPageSize)
	}
}

// resyncClass reads one status class to its end. It answers false when the
// site turned out not to support the bulk shape (page 1 clamped to the list
// page size), so the caller can fall back; every applied page is durable.
func (p *Pusher) resyncClass(ctx context.Context, pool *connection.Pool, st *resyncState,
	fetch pageFetcher, pageSize int, clampFallback bool) bool {
	cs, total, ok := p.resyncPage(ctx, pool, st, fetch, 1)
	if !ok {
		return true // a failed first page is the class's end, not a clamp
	}
	if clampFallback && total > newapi.ChannelPageSize && len(cs) <= newapi.ChannelPageSize {
		p.mu.Lock()
		p.bulkDisabled[pool.ID] = true
		p.mu.Unlock()
		return false
	}
	pages := (total + pageSize - 1) / pageSize

	// 剩余页：小并发（预算平滑兜住站点限速），页与页互不依赖。
	sem := make(chan struct{}, min(p.Egress.Size(), resyncPagesPerPool))
	var wg sync.WaitGroup
	for pg := 2; pg <= pages; pg++ {
		select {
		case <-ctx.Done():
			wg.Wait()
			return true
		case sem <- struct{}{}:
		}
		wg.Add(1)
		go func(pg int) {
			defer wg.Done()
			defer func() { <-sem }()
			p.resyncPage(ctx, pool, st, fetch, pg)
		}(pg)
	}
	wg.Wait()
	return true
}

// resyncPage fetches one page, matches it against this pool's local
// placements and lands what is ours (cache rows + snapshots + bill watches
// for disabled ones). Budget-dry waits and retries in place; a page that
// still fails is counted and skipped — the rotation catches it later. The
// first page's rows and total travel back for the clamp check.
func (p *Pusher) resyncPage(ctx context.Context, pool *connection.Pool, st *resyncState, fetch pageFetcher, page int) ([]newapi.ListedChannel, int, bool) {
	var cs []newapi.ListedChannel
	var total int
	var err error
	for attempt := 1; attempt <= resyncPageRetries; attempt++ {
		rctx, slot, ok := p.takeReadWait(ctx, pool.ID, smoothWaitCap)
		if !ok {
			select {
			case <-ctx.Done():
				return nil, 0, false
			case <-time.After(resyncPageWait):
			}
			continue
		}
		cs, total, err = fetch(rctx, page)
		if err == nil {
			break
		}
		p.noteUpstreamErr(pool.ID, slot, err)
		if attempt == resyncPageRetries {
			st.note("failed", 0)
			log.Printf("resync: pool %d %q page %d: %s", pool.ID, pool.Name, page, logged(err))
			return nil, 0, false
		}
		select {
		case <-ctx.Done():
			return nil, 0, false
		case <-time.After(resyncPageWait):
		}
	}
	if err != nil { // the budget never came back before the retries ran out
		st.note("skipped", 0)
		return nil, 0, false
	}

	ids := make([]int, 0, len(cs))
	for i := range cs {
		ids = append(ids, cs[i].ID)
	}
	want, merr := channels.PlacementIndexIDs(ctx, p.DB, pool.ID, ids)
	if merr != nil {
		st.note("failed", 0)
		log.Printf("resync: pool %d %q page %d index: %v", pool.ID, pool.Name, page, merr)
		return cs, total, true
	}
	rows := make(map[int]*newapi.Channel, len(cs))
	for i := range cs {
		if _, mine := want[cs[i].ID]; mine {
			row := cs[i].Channel
			rows[cs[i].ID] = &row
		}
	}
	if len(rows) > 0 {
		for id, c := range rows {
			if c != nil && c.Status != 1 { // 站点侧停用的照常挂账单核对
				channels.RegisterBillCheck(ctx, p.DB, pool.ID, id, want[id], "disabled", c.Name)
			}
		}
		if aerr := p.applyRows(ctx, pool, want, rows); aerr != nil {
			st.note("failed", int64(len(rows)))
			log.Printf("resync: pool %d %q page %d apply: %v", pool.ID, pool.Name, page, aerr)
			return cs, total, true
		}
	}
	st.note("done", int64(len(rows)))
	return cs, total, true
}
