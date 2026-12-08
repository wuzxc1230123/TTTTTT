package config

import (
	"fmt"
	"os"
	"strings"
)

var ExtConfig Extend

// Extend 扩展配置
//
//	extend:
//	  demo:
//	    name: demo-name
//
// 使用方法： config.ExtConfig......即可！！
type Extend struct {
	AMap      AMap // 这里配置对应配置文件的结构即可
	FileStore FileStore
	RateLimit RateLimit
	Shutdown  Shutdown
	NaSub     NaSub
}

// DefaultInboundQPS is the limit applied when nothing is configured. It is the
// value that used to be hard-coded in the middleware, so an existing deployment
// that adds nothing to settings.yml keeps the behaviour it already had.
const DefaultInboundQPS = 200

// RateLimit 全局入站限流。
//
//	extend:
//	  ratelimit:
//	    inboundqps: 200   # 每秒入站请求上限；填 0 关闭限流
//
// The threshold used to live in common/middleware/sentinel.go as a constant,
// which made 200 QPS the ceiling of every deployment with nothing in the
// configuration to reveal it.
type RateLimit struct {
	// InboundQPS caps inbound requests per second across the process.
	//
	// Absent means DefaultInboundQPS, zero disables the limiter, and a positive
	// value is the threshold. The pointer is what separates "not configured"
	// from "configured to zero" - the two need different answers and a plain
	// float64 cannot tell them apart.
	InboundQPS *float64
}

// Threshold reports the limit to apply. Zero means no limiting.
func (r RateLimit) Threshold() float64 {
	if r.InboundQPS == nil {
		return DefaultInboundQPS
	}
	return *r.InboundQPS
}

type AMap struct {
	Key string
}

// FileStore 对象存储。上传接口的 source 参数决定走哪一家：2 是阿里云，3 是七牛。
// 没有填的那一家在被请求时返回明确错误，而不是上传到别处或者崩溃。
//
// common/file_store 里还实现了华为云 OBS，但上传接口没有对应的 source 取值，
// 所以这里也不为它提供配置。
type FileStore struct {
	AliYun ObjectStore
	QiNiu  ObjectStore
}

type ObjectStore struct {
	Endpoint        string
	AccessKeyID     string
	AccessKeySecret string
	BucketName      string
}

// Configured reports whether enough was filled in to attempt a connection.
func (o ObjectStore) Configured() bool {
	return o.Endpoint != "" && o.AccessKeyID != "" && o.AccessKeySecret != "" && o.BucketName != ""
}

// Default budgets for a graceful shutdown, in seconds. Each applies to the
// matching field of extend.shutdown when that field is absent, and together
// they are what the process spent before the section existed - so a deployment
// that configures nothing keeps the shutdown it already had.
//
// The drain default is zero deliberately. The three budgets are spent one
// after the other, and once their sum reaches the orchestrator's stop grace
// period the process is killed part-way through its cleanup callbacks, which
// is worse than not draining at all. `docker stop` allows ten seconds by
// default and 5+3 already leaves little room, so a non-zero default here would
// slow down every existing shutdown to buy something only a load balancer that
// polls /ready can collect.
const (
	DefaultDrainSeconds   = 0
	DefaultServerSeconds  = 5
	DefaultCleanupSeconds = 3
)

// Shutdown is how long a graceful shutdown may spend, stage by stage.
//
//	extend:
//	  shutdown:
//	    drain: 0
//	    server: 5
//	    cleanup: 3
//	    grace: 30
//
// Every field is a pointer for the reason RateLimit.InboundQPS is: nil means
// "not configured" and takes the default, while a value that was written down
// is taken literally, zero included. Without that separation `server: 0` - do
// not wait for in-flight requests, which is a reasonable thing to ask under a
// very short grace period - could not be said at all, and `drain: 0` would
// have to mean something different from `server: 0` in the same section.
type Shutdown struct {
	// Drain is how long to keep serving normally after a stop signal arrives.
	// Throughout it /ready answers 503 and keep-alive is switched off, which
	// is what gives whatever routes traffic here time to stop routing it
	// before the listener closes. Zero is no window: the readiness flip and
	// the listener closing are then microseconds apart and nothing observes
	// the first.
	//
	// What the window is worth depends on who does the removing and on what
	// basis; the package comment in common/health has the two cases, and they
	// do not want the same value.
	Drain *int
	// Server is how long the server waits for in-flight requests once the
	// listener is closed.
	Server *int
	// Cleanup is how long the BeforeExit callbacks get after that.
	Cleanup *int
	// Grace is the stop grace period the orchestrator gives this process -
	// `docker stop --timeout`, or terminationGracePeriodSeconds. Nothing reads
	// it during a shutdown; it exists so start-up can say whether the budget
	// fits inside it. Absent means no comparison is made, because the
	// reference values differ threefold between runtimes and a fixed threshold
	// would warn about configurations that are correct.
	Grace *int
}

// ShutdownBudget is what a shutdown will actually spend, in seconds, after the
// fallbacks have been applied.
type ShutdownBudget struct {
	Drain   int
	Server  int
	Cleanup int
	// Grace is zero when extend.shutdown.grace was not configured.
	Grace int
}

// Budget resolves the configured section into the values that will be spent.
//
// A negative is refused rather than corrected. A wait cannot be negative, so
// there is no reading of one to honour, and quietly turning it into zero would
// be the failure this whole section exists to remove: written down, accepted,
// and not what happens. It is returned as an error rather than reported here
// so that the rule can be checked without ending the process.
func (s Shutdown) Budget() (ShutdownBudget, error) {
	var negative []string
	for _, f := range []struct {
		name  string
		value *int
	}{
		{"drain", s.Drain},
		{"server", s.Server},
		{"cleanup", s.Cleanup},
		{"grace", s.Grace},
	} {
		if f.value != nil && *f.value < 0 {
			negative = append(negative, fmt.Sprintf("%s: %d", f.name, *f.value))
		}
	}
	if len(negative) > 0 {
		return ShutdownBudget{}, fmt.Errorf(
			"extend.shutdown was given a negative number of seconds (%s); "+
				"a wait cannot be negative, and 0 is how to say \"do not wait\"",
			strings.Join(negative, ", "))
	}

	return ShutdownBudget{
		Drain:   budgetSeconds(s.Drain, DefaultDrainSeconds),
		Server:  budgetSeconds(s.Server, DefaultServerSeconds),
		Cleanup: budgetSeconds(s.Cleanup, DefaultCleanupSeconds),
		Grace:   budgetSeconds(s.Grace, 0),
	}, nil
}

func budgetSeconds(configured *int, fallback int) int {
	if configured != nil {
		return *configured
	}
	return fallback
}

// Total is the whole of the shutdown, since the three stages run one after the
// other.
func (b ShutdownBudget) Total() int { return b.Drain + b.Server + b.Cleanup }

// Overrun reports how many seconds have to be found for the budget to fit
// inside the configured grace period. It is zero when no grace period was
// configured and when the budget already fits.
//
// Fitting means strictly less: the grace period is when SIGKILL is sent, so a
// budget that ends exactly then leaves the last callback no time to return.
func (b ShutdownBudget) Overrun() int {
	if b.Grace <= 0 || b.Total() < b.Grace {
		return 0
	}
	return b.Total() - b.Grace + 1
}

// NaSub is the new-api-sub module (app/nasub): supplier channel onboarding on
// top of one or more new-api pools, with logs synced into the app database
// (nasub_site_log) only.
//
//	settings:
//	  extend:
//	    nasub:
//	      masterkey: ""            # ≥32 bytes; env NASUB_MASTER_KEY wins over this
//	      trustedproxies: ""       # CIDRs comma separated, for audit client IPs
//	      channelevery: 60         # 渠道快照同步间隔（秒），60–3600，默认 60
//	      siteevery: 300           # 站点巡检间隔（秒），60–3600，默认 300
//	      boardevery: 180          # 平台看板数据包同步间隔（秒），60–3600，默认 180
//	      auditkeepdays: 90        # 审计保留期（天），7–1095，默认 90
//	      statecalls: 240          # 每站点每 180s 读调用预算，30–2000，默认 240（调大须抬高上游 GLOBAL_API_RATE_LIMIT）
//	                                 # 全量对账容量/节拍 ≈ min(300页×100行, StateCalls×100行×300s/180s)；
//	                                 # 上限受站点限速约束（GLOBAL_API_RATE_LIMIT 默认 360/180s → StateCalls 实际 ≤330）；
//	                                 # >3 万渠道/站的站点请升级带 /api/channel/search 的版本（bulk 2000 行/页，容量 ×20）
//	      proxyevery: 300          # 代理池心跳间隔（秒），30–3600，默认 300
//	      proxyprobeurl: ""        # 代理池心跳探测目标 URL，默认 https://www.gstatic.com/generate_204
//	      requestlog:             # 请求日志落库（默认每 2 分钟同步一轮，requestlogevery 可调），留空 = 开启、保留 15 天、不回填；见 RequestLog
//	        enabled: true
//	        keepdays: 15
//	        backfilldays: 0
//
// The master key encrypts pool PATs and supplier channel keys (HKDF-derived
// subkeys, field-bound AAD) and is not rotatable: losing it loses every
// ciphertext, so it belongs in the environment rather than in this file.
type NaSub struct {
	MasterKey      string
	TrustedProxies string
	// 节奏与保留期：零值 = 默认，出界与必配项缺失同报（启动即 fatal），
	// 免得一个手滑的间隔把同步拖垮或把审计清光。
	ChannelEvery  int // 渠道快照同步间隔（秒）
	SiteEvery     int // 站点巡检间隔（秒）
	BoardEvery    int // 平台看板数据包同步间隔（秒）
	AuditKeepDays int // 审计保留期（天）
	// 请求日志落库的同步间隔（秒，yaml 键 requestlogevery）：零值 = 默认
	// 120（原 600）。落库写方只有 worker 单写者，每轮只多一次导出调用
	//（≈1.5 次/180s 预算），可以放心加密；重叠窗口 + 幂等键保证密节奏不
	// 产生重复行。
	RequestLogEvery int
	// 每站点每 180 秒的读调用预算（列表翻页/逐 id 点读/日志尾随/探针共用）。
	// 零值 = 默认 240。上限受上游 new-api 的 GA 桶约束（GLOBAL_API_RATE_LIMIT，
	// 默认 360 次/180s 按源 IP 计）:预算 + 推送 60 + 巡检/看板 ≈ 40 不得超过它,
	// 否则全量对账会吃 429。大库（十万渠道）想压全量一圈到 5 分钟:预算 600
	// 且上游 GA ≥ 900。
	StateCalls int
	// 代理池心跳间隔（秒）：后台 worker 周期性对池内每条代理发探测请求
	// 维护可用状态。零值 = 默认 300；下限 30 兜底别把代理方打成探测洪水。
	ProxyEvery int
	// 代理池心跳的探测目标 URL：代理可达且 HTTP < 400 即判可用。默认公网
	// generate_204 端点；纯内网代理的部署换成内网可达地址，否则整池误判死。
	ProxyProbeURL string
	// 代理池允许内网/回环地址：默认拒绝（心跳与出口拨号都是服务器主动连
	// 该地址，内网代理会变成内网主机端口的探针）。确有内网中转的部署显式
	// 置真放行。
	ProxyAllowPrivate bool
	// Redis 调度与限流配置（可选；也支持环境变量 NASUB_REDIS_ADDR /
	// NASUB_REDIS_PASS / NASUB_REDIS_DB）。配置后启用 Asynq 分布式任务队列
	// 与 redis_rate 平滑限流；留空时退回进程内令牌桶与本地调度循环。
	RedisAddr     string
	RedisPassword string
	RedisDB       int
	// SyncProxies 是同步专用的多出口 SOCKS5 代理列表（如
	// socks5://user:pass@host:1080）。上游 new-api 的 GA 限流按源 IP 计
	// （默认 360/180s），配置 N 个出口代理后每个出口享有独立配额桶并支持
	// 并发分片翻页——无需改动上游配置即可把十万渠道全量轮转压进 5 分钟。
	SyncProxies []string
	// RequestLog 是请求日志落库（「供货管理 · 请求日志」页的数据源）：worker
	// 默认每 2 分钟一轮（requestlogevery），自己发起导出把站点的请求日志抄进应用库（不搭十秒级
	// 实时消耗那一拍），只保留 KeepDays 天，过期直接丢弃。
	RequestLog RequestLog
}

// The request log's retention: the default, and the ceiling. One number for
// the whole feature — the page's promise (只保存 15 天), what the partition
// maintenance keeps, and the widest range a query may ask for.
const (
	DefaultRequestLogKeepDays = 15
	MaxRequestLogKeepDays     = 15
)

// RequestLog 配置请求日志落库：
//
//	requestlog:
//	  enabled: true       # 关闭后页面仍能查已有的数据，但不再同步、不再汇总
//	  keepdays: 15        # 保留天数，1–15，留空默认 15
//	  backfilldays: 7     # 每个站点首次同步时回填的天数，0–keepdays；留空 = 0，从启用时刻起记
//
// Enabled 是指针：nil = 默认开启，false = 显式关闭（与 RateLimit.InboundQPS
// 区分「没配」和「配成关」是同一个原因）。
type RequestLog struct {
	Enabled      *bool
	KeepDays     int
	BackfillDays int
}

// MasterKeyEnv overrides extend.nasub.masterkey, so a deployment can keep the
// key out of the settings file entirely.
const (
	MasterKeyEnv     = "NASUB_MASTER_KEY"
	RedisAddrEnv     = "NASUB_REDIS_ADDR"
	RedisPasswordEnv = "NASUB_REDIS_PASS"
)

// ResolvedNaSub is the configuration after the environment overrides have been
// applied and the invariants checked.
type ResolvedNaSub struct {
	MasterKey      []byte
	// MasterKeyFromFile：主密钥取自 settings 文件（环境变量没设）。值本身
	// 不进日志——这个布尔只为启动时提醒一句"文件里的值该挪进环境变量"。
	MasterKeyFromFile bool
	TrustedProxies string
	// 节奏与保留期，默认值已填（配置零值时）。
	ChannelEvery  int // 秒
	SiteEvery     int // 秒
	BoardEvery    int // 秒
	AuditKeepDays int // 天
	StateCalls    int // 每站点每 180 秒的读调用预算
	// 代理池心跳：间隔（秒，默认已填）与探测目标 URL（空 = 公网默认）。
	ProxyEvery    int
	ProxyProbeURL string
	// 代理池允许内网/回环地址（默认 false = 拒绝）。
	ProxyAllowPrivate bool
	RedisAddr         string
	RedisPassword     string
	RedisDB           int
	SyncProxies       []string
	// 请求日志落库：开关、保留天数与首次回填天数（默认值已填）。
	RequestLog             bool
	RequestLogKeepDays     int
	RequestLogBackfillDays int
	// 请求日志落库的同步间隔（秒，默认已填）。
	RequestLogEvery int
}

// The tunables' defaults and bounds. The bounds keep a typo from quietly
// crippling the sync (too slow) or hammering the pools (too fast), and the
// audit retention from being wiped weekly or kept forever.
const (
	// 渠道快照同步间隔默认 60s：上游 240/180s 预算下，大池（500 渠道 = 10 次
	// 批量调用）每轮占 25%–50%，安全；更密的节奏交给空闲池的自适应回退与
	// 事件驱动定向刷新（见 worker/pusher.go 的 refresh 节奏）。
	defaultChannelEvery  = 60
	defaultSiteEvery     = 300
	// 看板同步间隔默认 180s（3 分钟）：与首页前端轮询统一节奏（首页每
	// 3 分钟刷新一次，只读缓存包，不触碰站点）。轮询带内容版本短路，静默
	// 站点占多数时更密的轮询只是空响应，白耗一次请求。
	defaultBoardEvery    = 180
	defaultAuditKeepDays = 90
	defaultStateCalls    = 240
	defaultProxyEvery    = 300
	defaultProxyProbeURL = "https://www.gstatic.com/generate_204"
	// 请求日志落库默认 120s（原 600s）：每轮一次导出 ≈ 1.5 次/180s 预算，
	// 且与十秒级实时消耗拍共用 TryLock 串行化，不叠加导出负载。
	defaultRequestLogEvery = 120
)

// Resolve applies the env override and validates the result. Every problem is
// reported together, so one round of fixing suffices. The caller fail-fasts on
// the error: the process must not come up serving with these missing (design
// doc §4.7).
func (n NaSub) Resolve() (ResolvedNaSub, error) {
	out := ResolvedNaSub{MasterKey: []byte(n.MasterKey), TrustedProxies: n.TrustedProxies,
		ChannelEvery: n.ChannelEvery, SiteEvery: n.SiteEvery, BoardEvery: n.BoardEvery,
		AuditKeepDays: n.AuditKeepDays, StateCalls: n.StateCalls,
		ProxyEvery: n.ProxyEvery, ProxyProbeURL: strings.TrimSpace(n.ProxyProbeURL),
		ProxyAllowPrivate: n.ProxyAllowPrivate,
		RedisAddr:         strings.TrimSpace(n.RedisAddr), RedisPassword: n.RedisPassword,
		RedisDB: n.RedisDB, SyncProxies: append([]string(nil), n.SyncProxies...),
		RequestLog:             n.RequestLog.Enabled == nil || *n.RequestLog.Enabled,
		RequestLogKeepDays:     n.RequestLog.KeepDays,
		RequestLogBackfillDays: n.RequestLog.BackfillDays,
		RequestLogEvery:        n.RequestLogEvery}
	out.MasterKeyFromFile = os.Getenv(MasterKeyEnv) == ""
	if v := os.Getenv(MasterKeyEnv); v != "" {
		out.MasterKey = []byte(v)
	}
	if v := strings.TrimSpace(os.Getenv(RedisAddrEnv)); v != "" {
		out.RedisAddr = v
	}
	if v := os.Getenv(RedisPasswordEnv); v != "" {
		out.RedisPassword = v
	}

	var problems []string
	if len(out.MasterKey) < 32 {
		problems = append(problems, "主密钥缺失或少于 32 字节：设置环境变量 NASUB_MASTER_KEY "+
			"或 settings.extend.nasub.masterkey（openssl rand -hex 32）")
	}
	if n.ChannelEvery != 0 && (n.ChannelEvery < 60 || n.ChannelEvery > 3600) {
		problems = append(problems, "settings.extend.nasub.channelevery 须在 60–3600 秒之间（留空默认 60）")
	}
	if n.RequestLogEvery != 0 && (n.RequestLogEvery < 60 || n.RequestLogEvery > 3600) {
		problems = append(problems, "settings.extend.nasub.requestlogevery 须在 60–3600 秒之间（留空默认 120；请求日志每轮一次导出，密节奏不加重站点导出负载）")
	}
	if n.SiteEvery != 0 && (n.SiteEvery < 60 || n.SiteEvery > 3600) {
		problems = append(problems, "settings.extend.nasub.siteevery 须在 60–3600 秒之间（留空默认 300）")
	}
	if n.BoardEvery != 0 && (n.BoardEvery < 60 || n.BoardEvery > 3600) {
		problems = append(problems, "settings.extend.nasub.boardevery 须在 60–3600 秒之间（留空默认 180）")
	}
	if n.AuditKeepDays != 0 && (n.AuditKeepDays < 7 || n.AuditKeepDays > 1095) {
		problems = append(problems, "settings.extend.nasub.auditkeepdays 须在 7–1095 天之间（留空默认 90）")
	}
	if n.StateCalls != 0 && (n.StateCalls < 30 || n.StateCalls > 2000) {
		problems = append(problems, "settings.extend.nasub.statecalls 须在 30–2000 之间（每站点每 180 秒的读调用预算，留空默认 240；调大须同步抬高上游 GLOBAL_API_RATE_LIMIT——站点默认 360/180s，StateCalls 实际上限约 330；全量对账容量/节拍 ≈ min(300 页×100 行, StateCalls×100×300/180)，>3 万渠道/站建议升级站点用 /search 大页）")
	}
	if n.ProxyEvery != 0 && (n.ProxyEvery < 30 || n.ProxyEvery > 3600) {
		problems = append(problems, "settings.extend.nasub.proxyevery 须在 30–3600 秒之间（留空默认 300）")
	}
	if k := n.RequestLog.KeepDays; k != 0 && (k < 1 || k > MaxRequestLogKeepDays) {
		problems = append(problems, fmt.Sprintf(
			"settings.extend.nasub.requestlog.keepdays 须在 1–%d 之间（留空默认 %d；请求日志只保存这么多天）",
			MaxRequestLogKeepDays, DefaultRequestLogKeepDays))
	}
	if b := n.RequestLog.BackfillDays; b != 0 && (b < 0 || b > MaxRequestLogKeepDays) {
		problems = append(problems, fmt.Sprintf(
			"settings.extend.nasub.requestlog.backfilldays 须在 0–%d 之间（留空默认 0，从启用时刻起记）",
			MaxRequestLogKeepDays))
	}
	keep := n.RequestLog.KeepDays
	if keep == 0 {
		keep = DefaultRequestLogKeepDays
	}
	if n.RequestLog.BackfillDays > keep {
		problems = append(problems, "settings.extend.nasub.requestlog.backfilldays 不得超过 requestlog.keepdays（回填的范围必须还在保留期内）")
	}
	if len(problems) > 0 {
		return ResolvedNaSub{}, fmt.Errorf("nasub 配置不完整：%s", strings.Join(problems, "；"))
	}
	if out.ChannelEvery == 0 {
		out.ChannelEvery = defaultChannelEvery
	}
	if out.SiteEvery == 0 {
		out.SiteEvery = defaultSiteEvery
	}
	if out.BoardEvery == 0 {
		out.BoardEvery = defaultBoardEvery
	}
	if out.AuditKeepDays == 0 {
		out.AuditKeepDays = defaultAuditKeepDays
	}
	if out.StateCalls == 0 {
		out.StateCalls = defaultStateCalls
	}
	if out.ProxyEvery == 0 {
		out.ProxyEvery = defaultProxyEvery
	}
	if out.ProxyProbeURL == "" {
		out.ProxyProbeURL = defaultProxyProbeURL
	}
	if out.RequestLogKeepDays == 0 {
		out.RequestLogKeepDays = DefaultRequestLogKeepDays
	}
	if out.RequestLogEvery == 0 {
		out.RequestLogEvery = defaultRequestLogEvery
	}
	return out, nil
}
