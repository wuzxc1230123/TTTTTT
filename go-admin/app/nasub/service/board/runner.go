package board

import (
	"context"
	"fmt"
	"log"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service"
	"go-admin/app/nasub/service/syncinfra"
)

// RoundEvery is the writer's cadence: one fetch-store pass per interval,
// matching the front end's 180s poll rhythm (the front end polls with the
// version; a quiet board answers {unchanged:true} at none of the sites' cost).
const RoundEvery = 180 * time.Second

// roundCap bounds one fetch-store pass overall (per-site timeouts already
// cap each site; this keeps a pathological round from spanning into the
// next one — a round that would overlap is skipped, see running).
const roundCap = 5 * time.Minute

// Runner is the board's single writer: one goroutine, one round per tick,
// one cached package row rewritten only when its content moved.
type Runner struct {
	orm   *gorm.DB
	Every time.Duration
	fs    *FetchState
	// unitCache carries each site's last known quota_per_unit: /api/status
	// is anonymous and cheap, but a site that misses this round's status
	// call still converts USD with its last known unit (the pool row's
	// cached column in the old system).
	unitCache map[int64]float64
	lease     *syncinfra.Lease
	running   atomic.Bool
	stop      chan struct{}
	stopOnce  sync.Once
}

// NewRunner builds the writer; Start drives it (in its own goroutine).
func NewRunner(orm *gorm.DB) *Runner {
	host, _ := os.Hostname()
	return &Runner{
		orm:       orm,
		Every:     RoundEvery,
		fs:        &FetchState{},
		unitCache: map[int64]float64{},
		lease:     syncinfra.NewLease(orm, fmt.Sprintf("%s:%d:%d:board", host, os.Getpid(), time.Now().UnixNano()), syncinfra.LeaseSlotBoard),
		stop:      make(chan struct{}),
	}
}

// Start runs rounds on the ticker; the first round answers immediately so a
// restart repopulates the board without waiting a full interval.
func (r *Runner) Start() {
	r.StartContext(context.Background())
}

// StartContext runs until either the runner is stopped or the host is shutting
// down.
func (r *Runner) StartContext(parent context.Context) {
	if r.orm == nil {
		return
	}
	ticker := time.NewTicker(r.Every)
	defer ticker.Stop()
	r.round(parent)
	for {
		select {
		case <-parent.Done():
			return
		case <-r.stop:
			return
		case <-ticker.C:
			r.round(parent)
		}
	}
}

// Stop ends the loop (tests); safe to call more than once.
func (r *Runner) Stop() { r.stopOnce.Do(func() { close(r.stop) }) }

// round is one fetch-store pass: read the cached package (for the
// stale-carry of sites this round cannot answer, and as the content guard's
// baseline), fetch, and store — or, when the content did not move, only
// touch the heartbeat: the stored package, its version and its payload stay
// exactly as they are, and the next reader polling with the version gets
// {unchanged:true} instead of the re-download the always-restamped version
// forced. A round that finds no sites still writes the empty package — the
// page's 空态 beats a package that outlives its sites. A round that would
// overlap the previous one (sites slow, interval short) is skipped.
func (r *Runner) round(parent context.Context) {
	if r.orm == nil {
		return
	}
	if !r.running.CompareAndSwap(false, true) {
		return
	}
	defer r.running.Store(false)
	if r.lease != nil && !r.lease.Acquire(time.Now().Unix()) {
		return
	}
	ctx, cancel := context.WithTimeout(parent, roundCap)
	defer cancel()
	if r.lease != nil {
		var stop context.CancelFunc
		ctx, stop = r.lease.KeepAlive(ctx)
		defer stop()
	}

	targets, err := r.targets(ctx)
	if err != nil {
		log.Printf("board pass: targets: %v", err)
		return // an unreadable site set must never replace the cache with an empty board
	}
	prev, _, _, err := LoadStrict(ctx, r.orm)
	if err != nil {
		log.Printf("board pass: load cache: %v", err)
		return
	}
	pkg := RoundWith(ctx, targets, prev, r.fs)
	if SameContent(prev, pkg) {
		if r.lease != nil && !r.lease.Renew(time.Now().Unix()) {
			return
		}
		if err := TouchLeased(ctx, r.orm, r.lease); err != nil {
			log.Printf("board pass: touch: %v", err)
		}
		return
	}
	pkg.GeneratedAt = time.Now().Unix()
	if r.lease != nil && !r.lease.Renew(time.Now().Unix()) {
		return // another replica took over while remote sites were being read
	}
	if err := SaveLeased(ctx, r.orm, pkg, r.lease); err != nil {
		log.Printf("board pass: save: %v", err)
	}
}

// targets builds one round's fetch list from the enabled site rows: open
// each row's sealed credential into a client (Test 与看板同源的 SiteClient)
// and read its quota unit off /api/status. A site that fails any of this is
// carried with a nil Client — RoundWith keeps its previous numbers stale
// instead of dropping it.
func (r *Runner) targets(ctx context.Context) ([]Target, error) {
	box, err := runtime.MasterBox()
	if err != nil {
		return nil, fmt.Errorf("master key unavailable: %w", err)
	}
	var rows []models.Site
	if err := r.orm.WithContext(ctx).Model(&models.Site{}).
		Where("enabled = ?", true).Order("id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	targets := make([]Target, 0, len(rows))
	for _, row := range rows {
		t := Target{Id: int64(row.Id), Name: row.Name}
		// 守门（全量审计 2026-12-11 P2）：过 AllowSite/ReportSite——旧口径
		// 既不熔断也不限速，坏站点每个看板轮被硬敲一次、失败不累计熔断
		// （永不熔断永远硬敲），也不受 1s 最小间隔约束、可与同秒的同步轮
		// 叠加打站点。让路按 stale 携带（与打开失败同款）。
		if !service.AllowSite(row.Id, time.Now()) {
			targets = append(targets, t) // nil Client → 本轮 stale 携带
			continue
		}
		client, err := service.SiteClient(r.orm, box, row)
		if err != nil {
			log.Printf("board pass: open site %d: %v", row.Id, err)
			targets = append(targets, t) // nil Client → 本轮 stale 携带
			continue
		}
		// 出口代理与同步/推送/对账同口径：代理配置坏按本轮不可用携带
		// （stale），不静默直连——仅代理可达的站点看板才能翻正。
		if err := client.SetProxy(row.Proxy); err != nil {
			log.Printf("board pass: proxy site %d: %v", row.Id, err)
			targets = append(targets, t) // nil Client → 本轮 stale 携带
			continue
		}
		unit, _, err := client.SiteStatus(ctx)
		service.ReportSite(row.Id, err == nil, time.Now())
		if err != nil || unit <= 0 {
			if err != nil {
				log.Printf("board pass: site status of %d: %v", row.Id, err)
			}
			if cached, ok := r.unitCache[int64(row.Id)]; ok {
				t.Unit, t.Client = cached, client
				targets = append(targets, t)
				continue
			}
			// 没有已知单位：换算无从谈起，本轮按不可用携带。
			targets = append(targets, t) // nil Client
			continue
		}
		r.unitCache[int64(row.Id)] = unit
		t.Unit, t.Client = unit, client
		// 单位回写站点行：密钥请求日志读侧按它折算美元（站点行的其它列
		// 都不碰，best effort）
		if row.QuotaPerUnit != unit {
			_ = r.orm.Model(&models.Site{}).Where("id = ?", row.Id).
				Update("quota_per_unit", unit)
		}
		targets = append(targets, t)
	}
	return targets, nil
}
