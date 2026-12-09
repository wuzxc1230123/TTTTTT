package board

import (
	"context"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service"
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
	running   atomic.Bool
	stop      chan struct{}
	stopOnce  sync.Once
}

// NewRunner builds the writer; Start drives it (in its own goroutine).
func NewRunner(orm *gorm.DB) *Runner {
	return &Runner{
		orm:       orm,
		Every:     RoundEvery,
		fs:        &FetchState{},
		unitCache: map[int64]float64{},
		stop:      make(chan struct{}),
	}
}

// Start runs rounds on the ticker; the first round answers immediately so a
// restart repopulates the board without waiting a full interval.
func (r *Runner) Start() {
	if r.orm == nil {
		return
	}
	ticker := time.NewTicker(r.Every)
	defer ticker.Stop()
	r.round()
	for {
		select {
		case <-r.stop:
			return
		case <-ticker.C:
			r.round()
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
func (r *Runner) round() {
	if r.orm == nil {
		return
	}
	if !r.running.CompareAndSwap(false, true) {
		return
	}
	defer r.running.Store(false)
	ctx, cancel := context.WithTimeout(context.Background(), roundCap)
	defer cancel()

	targets := r.targets(ctx)
	prev, _, _ := Load(ctx, r.orm)
	pkg := RoundWith(ctx, targets, prev, r.fs)
	if SameContent(prev, pkg) {
		if err := Touch(ctx, r.orm); err != nil {
			log.Printf("board pass: touch: %v", err)
		}
		return
	}
	pkg.GeneratedAt = time.Now().Unix()
	if err := Save(ctx, r.orm, pkg); err != nil {
		log.Printf("board pass: save: %v", err)
	}
}

// targets builds one round's fetch list from the enabled site rows: open
// each row's sealed credential into a client (Test 与看板同源的 SiteClient)
// and read its quota unit off /api/status. A site that fails any of this is
// carried with a nil Client — RoundWith keeps its previous numbers stale
// instead of dropping it.
func (r *Runner) targets(ctx context.Context) []Target {
	box, err := runtime.MasterBox()
	if err != nil {
		// 主密钥未配置：谁都打不开，空包让页面走空态（与「无站点」同口径）。
		log.Printf("board pass: master key unavailable: %v", err)
		return nil
	}
	var rows []models.Site
	if err := r.orm.WithContext(ctx).Model(&models.Site{}).
		Where("enabled = ?", true).Order("id ASC").Find(&rows).Error; err != nil {
		log.Printf("board pass: list sites: %v", err)
		return nil
	}
	targets := make([]Target, 0, len(rows))
	for _, row := range rows {
		t := Target{Id: int64(row.Id), Name: row.Name}
		client, err := service.SiteClient(r.orm, box, row)
		if err != nil {
			log.Printf("board pass: open site %d: %v", row.Id, err)
			targets = append(targets, t) // nil Client → 本轮 stale 携带
			continue
		}
		unit, _, err := client.SiteStatus(ctx)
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
	return targets
}
