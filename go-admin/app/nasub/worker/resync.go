package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/errgroup"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/naslog"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/syncinfra"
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
	// 同站点互斥让步：复刻与定期轮共用 poolLock（同站点不并发更新），锁被
	// 当轮刷新占着时短等重试，而不是阻塞占住 errgroup 槽位。
	resyncLockRetry = 2 * time.Second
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
			channels.FinishResyncJob(ctx, orm, job.Id, "failed", "任务超时未执行，作废（可重新触发）", "", 0)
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
	mu     sync.Mutex
	// orphans 是疑似本系统的站点孤儿：远端渠道在本地无投放归属，但 remark
	// 带本系统的创建标记（newRemark 的 portal:u…/admin:a… 形状）——推送与
	// 落库之间进程中断（或超时读回失败）留下的无主渠道。只报告不处置；
	// 删除/采纳由管理员在站点上人工决定。明细带站点 id：台账 JSON 列
	// （[{pool_id,id,name}]）供失联渠道页展示，日志只留人读摘要。
	orphans []resyncOrphan
}

// resyncOrphan 是一条孤儿清点（台账 JSON 列的元素形状，snake_case 与
// 前端接口对齐）。
type resyncOrphan struct {
	PoolID int64  `json:"pool_id"`
	ID     int    `json:"id"`
	Name   string `json:"name"`
}

func (st *resyncState) noteOrphan(poolID int64, id int, name string) {
	st.mu.Lock()
	st.orphans = append(st.orphans, resyncOrphan{PoolID: poolID, ID: id, Name: name})
	st.mu.Unlock()
}

// looksOurs reports whether a remote channel's remark marks it as one this
// system created (newRemark's two shapes).
func looksOurs(remark string) bool {
	return strings.HasPrefix(remark, "portal:u") || strings.HasPrefix(remark, "admin:a")
}

// note accounts one finished page and folds the tallies into the ledger row
// (best effort: progress is a display, not a fact the pipeline reads). The
// write carries its own short timeout — a hung DB must not stall the walker's
// page loop on a progress display.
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
	nctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	channels.ResyncProgress(nctx, st.db, st.jobID, st.pools,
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
		channels.FinishResyncJob(ctx, p.DB, job.Id, "failed", "站点集未就绪", "", 0)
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
	log.Printf("resync: start %s", naslog.KV("job", job.Id, "pools", len(live)))

	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(min(len(live), resyncPoolsInFlight))
	for _, pool := range live {
		g.Go(func() error {
			// errgroup 槽位不走 goGuarded：Wait 需要真实的错误返回，护栏
			// 放在闭包内——panic 只烧这一池的复刻，其余池与 g.Wait() 不受
			// 牵连（否则 panic 会穿透 Wait 带走进程）。
			defer guardPanic("resync-pool")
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
	// 孤儿明细走台账的 JSON 列（失联渠道页展示），error 只放短摘要——error
	// 是 512 字符的列，名单一多写入即溢出。人读全名单保留在日志。
	orphansJSON, orphanCount := "", len(st.orphans)
	if orphanCount > 0 {
		if msg != "" {
			msg += "；"
		}
		msg += fmt.Sprintf("发现疑似本系统的站点孤儿 %d 条（远端有、本地无归属），详见失联渠道页", orphanCount)
		names := make([]string, 0, orphanCount)
		for _, o := range st.orphans {
			names = append(names, fmt.Sprintf("#%d %s", o.ID, o.Name))
		}
		log.Printf("resync: orphans %s: %s", naslog.KV("job", job.Id), strings.Join(names, "、"))
		if b, err := json.Marshal(st.orphans); err == nil {
			orphansJSON = string(b)
		} else {
			log.Printf("resync: marshal orphans %s: %v", naslog.KV("job", job.Id), err)
		}
	}
	channels.FinishResyncJob(ctx, p.DB, job.Id, state, msg, orphansJSON, orphanCount)
	log.Printf("resync: finish %s: pages=%d done=%d failed=%d skipped=%d refreshed=%d",
		naslog.KV("job", job.Id, "state", state), st.pages.Load(), st.done.Load(), st.failed.Load(), st.skips.Load(), st.hits.Load())
}

// resyncPool refreshes one pool: the enabled class in bulk when the site
// supports it (2000 rows a call, clamped forks fall back to the list pages),
// then the disabled class over the status pages. The enabled set is what the
// workspace reads most, so it goes first.
//
// 同站点互斥：与 RefreshOne/realtime/audit 共用 poolLock——同一站点的
// applyRows（diff 判定→写库→提交哈希的三步非原子）只允许锁持有者执行，
// 复刻不再与定期轮并发写同一批投放缓存。锁被当轮刷新占着时短等重试。
func (p *Pusher) resyncPool(ctx context.Context, pool *connection.Pool, st *resyncState) {
	lk := p.poolLock(pool.ID)
	if !awaitPoolLock(ctx, lk) {
		st.skips.Add(1) // 停机让位：本轮复刻不写这个站点
		return
	}
	defer lk.Unlock()
	if fast, ok := pool.API.(newapi.FastBulkAPI); ok {
		if off := p.driver.Flag(pool.ID, "bulk"); !off {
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

// awaitPoolLock takes the pool's sync mutex, retrying every resyncLockRetry
// until it is the caller's turn or the context is done.
func awaitPoolLock(ctx context.Context, lk *sync.Mutex) bool {
	for {
		if lk.TryLock() {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(resyncLockRetry):
		}
	}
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
		p.driver.SetFlag(pool.ID, "bulk", true)
		return false
	}
	pages := (total + pageSize - 1) / pageSize

	// 剩余页：小并发（预算平滑兜住站点限速），页与页互不依赖。停机（ctx
	// 结束）即停止派发，已起飞的页照常落地。
	n := min(p.Egress.Size(), resyncPagesPerPool)
	walker := syncinfra.NewFanout[int64](n, n)
	walker.OnPanic = func(string) { guardPanic("resync-page") } // 一页 panic 只烧掉这一页
	for pg := 2; pg <= pages; pg++ {
		if !walker.Go(ctx, pool.ID, func() {
			p.resyncPage(ctx, pool, st, fetch, pg)
		}) {
			break
		}
	}
	walker.Wait()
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
			log.Printf("resync: page read %s: %s", naslog.KV("pool", pool.ID, "page", page, "job", st.jobID), logged(err))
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
		log.Printf("resync: page index %s: %v", naslog.KV("pool", pool.ID, "page", page, "job", st.jobID), merr)
		return cs, total, true
	}
	rows := make(map[int]*newapi.Channel, len(cs))
	for i := range cs {
		if _, mine := want[cs[i].ID]; mine {
			row := cs[i].Channel
			rows[cs[i].ID] = &row
		} else if looksOurs(cs[i].Remark) {
			// 站点孤儿清点：远端有、本地无归属，但 remark 是本系统的创建
			// 标记——推送与落库之间的中断留下的无主渠道。只点名不处置。
			st.noteOrphan(pool.ID, cs[i].ID, cs[i].Name)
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
			log.Printf("resync: page apply %s: %v", naslog.KV("pool", pool.ID, "page", page, "job", st.jobID), aerr)
			return cs, total, true
		}
	}
	st.note("done", int64(len(rows)))
	return cs, total, true
}
