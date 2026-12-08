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
	"errors"
	"log"
	"sync/atomic"
	"time"

	"github.com/go-admin-team/go-admin-core/v2/sdk"
	"gorm.io/gorm"

	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/secret"
	"go-admin/app/nasub/service/syncinfra"
	ext "go-admin/config"
)

type rt struct {
	box    *secret.Box
	pools  atomic.Pointer[connection.Pools] // nil until pools are stored
	tune   Tunables                         // set by Setup, zero (defaults) before it
	queue  *syncinfra.Queue
	budget *syncinfra.Budget
	egress *syncinfra.EgressPool
}

// Tunables are the worker's rhythms, read once from extend.nasub at Setup:
// the channel-snapshot interval, the site-pass interval, the board-package
// interval, the audit retention and the per-pool read-call budget. Zero
// fields answer their defaults, so a Setup that never ran (tests) still gets
// sane numbers.
type Tunables struct {
	ChannelEvery time.Duration
	SiteEvery    time.Duration
	BoardEvery   time.Duration
	AuditKeep    time.Duration
	// StateCalls 是每站点每 180 秒的读调用预算（渠道列表翻页/逐 id 点读/
	// 日志尾随/探针共用）。零值 = 240。上限受上游 GA 桶约束。
	StateCalls  int
	SyncProxies []string
	// 代理池心跳：节奏与探测目标 URL（extend.nasub.proxyevery /
	// proxyprobeurl；零值/空 = 默认 5 分钟 / 公网 generate_204）。
	ProxyEvery    time.Duration
	ProxyProbeURL string
	// 代理池允许内网/回环代理入池（extend.nasub.proxyallowprivate；默认
	// false = 拒绝，SSRF 硬化）。
	ProxyAllowPrivate bool
	// 请求日志落库（extend.nasub.requestlog）：开关、保留期与每个站点首次
	// 同步的回填天数。RequestLog 零值 = 关闭——Setup 把配置的默认（开启）
	// 显式填进来，没跑过 Setup 的进程（测试）不会去同步日志。
	RequestLog         bool
	RequestLogKeep     time.Duration
	RequestLogBackfill time.Duration
	// 请求日志落库的同步节奏（extend.nasub.requestlogevery；零值 = 默认
	// 2 分钟——worker 的常量兜底与这里一致）。
	RequestLogEvery time.Duration
}

// Tune answers the current tunables with per-field defaults filled in.
func Tune() Tunables {
	t := the.tune
	if t.ChannelEvery <= 0 {
		// 与 config/extend.go Resolve 的默认(60s)一致。这里只是 Setup 没跑
		// 时(测试)的兜底——曾经的 5min 与真实默认打架,调参排障必被误导。
		t.ChannelEvery = time.Minute
	}
	if t.SiteEvery <= 0 {
		t.SiteEvery = 5 * time.Minute
	}
	if t.BoardEvery <= 0 {
		// 与 config/extend.go Resolve 的默认（180s）一致。
		t.BoardEvery = 3 * time.Minute
	}
	if t.AuditKeep <= 0 {
		t.AuditKeep = 90 * 24 * time.Hour
	}
	if t.StateCalls <= 0 {
		t.StateCalls = 240
	}
	if t.ProxyEvery <= 0 {
		t.ProxyEvery = 5 * time.Minute
	}
	if t.ProxyProbeURL == "" {
		t.ProxyProbeURL = "https://www.gstatic.com/generate_204"
	}
	if t.RequestLogKeep <= 0 {
		t.RequestLogKeep = ext.DefaultRequestLogKeepDays * 24 * time.Hour
	}
	if t.RequestLogEvery <= 0 {
		t.RequestLogEvery = 2 * time.Minute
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
	// 打开站点之前先核对主密钥：换钥部署在这里拒绝启动，而不是等站点一条条
	// 「打不开」（verifyMasterKey）。应用库还没接上时无从核对。
	if orm := Orm(); orm != nil {
		if err := verifyMasterKey(orm, box); err != nil {
			return err
		}
	}
	if cfg.MasterKeyFromFile {
		// 值不出现在任何日志里：只说明来源，提醒把文件里的值挪进环境变量
		// （文件里躺过的密钥应视为已暴露，轮换见方案决策点 D4）
		log.Printf("nasub: 主密钥取自 settings 文件；建议改用环境变量 %s 并清空文件里的值", ext.MasterKeyEnv)
	}
	the.box = box
	the.tune = Tunables{
		ChannelEvery:       time.Duration(cfg.ChannelEvery) * time.Second,
		SiteEvery:          time.Duration(cfg.SiteEvery) * time.Second,
		BoardEvery:         time.Duration(cfg.BoardEvery) * time.Second,
		AuditKeep:          time.Duration(cfg.AuditKeepDays) * 24 * time.Hour,
		StateCalls:         cfg.StateCalls,
		SyncProxies:        cfg.SyncProxies,
		ProxyEvery:         time.Duration(cfg.ProxyEvery) * time.Second,
		ProxyProbeURL:      cfg.ProxyProbeURL,
		ProxyAllowPrivate:  cfg.ProxyAllowPrivate,
		RequestLog:         cfg.RequestLog,
		RequestLogKeep:     time.Duration(cfg.RequestLogKeepDays) * 24 * time.Hour,
		RequestLogBackfill: time.Duration(cfg.RequestLogBackfillDays) * 24 * time.Hour,
		RequestLogEvery:    time.Duration(cfg.RequestLogEvery) * time.Second,
	}
	if q, qerr := syncinfra.OpenQueue(ctx, syncinfra.RedisConfig{
		Addr:     cfg.RedisAddr,
		Password: cfg.RedisPassword,
		DB:       cfg.RedisDB,
	}); qerr != nil {
		log.Printf("nasub: Redis 调度队列不可用，退回进程内限流与本地调度：%v", qerr)
	} else if q != nil {
		the.queue = q
		log.Printf("nasub: 已启用 Redis + Asynq + redis_rate 同步调度 (%s)", cfg.RedisAddr)
	}
	the.budget = syncinfra.NewBudget(the.queue.Redis(), cfg.StateCalls, syncinfra.DefaultWindow)
	the.egress = syncinfra.NewEgressPool(cfg.SyncProxies)

	orm := sdk.Runtime.GetDbByTenant("*")
	pools, err := connection.Load(ctx, orm, box)
	if err != nil {
		if errors.Is(err, connection.ErrUnavailable) {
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
		if !errors.Is(err, connection.ErrUnavailable) {
			log.Printf("nasub: 重载站点失败：%v", err)
			return
		}
		pools = nil // the last pool was deleted
	}
	the.pools.Store(pools)
}

// Pools is the current set, nil before anything is stored.
func Pools() *connection.Pools { return the.pools.Load() }

// FillIfEmpty swaps p in only while the set is still empty. The worker's
// retry pass brings back a set that could not be read at startup with it; a
// Reload that ran meanwhile owns a newer set and is left alone.
func FillIfEmpty(p *connection.Pools) bool { return the.pools.CompareAndSwap(nil, p) }

// SwapPools installs p as the live set and answers the set it replaced (nil
// when there was none). Reload's store step on its own: for a caller that
// already holds the set it wants seen — a test standing in for the stored
// pools, which puts the previous set back when it is done.
func SwapPools(p *connection.Pools) *connection.Pools { return the.pools.Swap(p) }

// Box is the master-key box, nil before Setup.
func Box() *secret.Box { return the.box }

// Orm is the default database, the only one under D17's single-tenant rule.
func Orm() *gorm.DB { return sdk.Runtime.GetDbByTenant("*") }

// Queue is the Redis/Asynq task queue, nil when Redis is not configured.
func Queue() *syncinfra.Queue { return the.queue }

// Budget is the shared smooth per-(pool, egress) rate limiter.
func Budget() *syncinfra.Budget { return the.budget }

// Egress is the configured sync egress proxy pool (always at least slot 0 direct).
func Egress() *syncinfra.EgressPool { return the.egress }
