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
//	      channelevery: 300        # 渠道快照同步间隔（秒），60–3600，默认 300
//	      siteevery: 300           # 站点巡检间隔（秒），60–3600，默认 300
//	      boardevery: 60           # 平台看板数据包同步间隔（秒），60–3600，默认 60
//	      auditkeepdays: 90        # 审计保留期（天），7–1095，默认 90
//	      statecalls: 240          # 每站点每 180s 读调用预算，30–2000，默认 240（调大须抬高上游 GLOBAL_API_RATE_LIMIT）
//	      proofttl: 300            # proof 会话窗口（秒），60–1800，默认 300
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
	// 每站点每 180 秒的读调用预算（列表翻页/逐 id 点读/日志尾随/探针共用）。
	// 零值 = 默认 240。上限受上游 new-api 的 GA 桶约束（GLOBAL_API_RATE_LIMIT，
	// 默认 360 次/180s 按源 IP 计）:预算 + 推送 60 + 巡检/看板 ≈ 40 不得超过它,
	// 否则全量对账会吃 429。大库（十万渠道）想压全量一圈到 5 分钟:预算 600
	// 且上游 GA ≥ 900。
	StateCalls int
	// proof 会话窗口（秒）：一次验证后同 purpose 令牌在窗口内可复用，
	// 免去管理员连续配置时逐动作重输密码。上限 1800 秒兜底重放面。
	ProofTTL int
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
	TrustedProxies string
	// 节奏与保留期，默认值已填（配置零值时）。
	ChannelEvery  int // 秒
	SiteEvery     int // 秒
	BoardEvery    int // 秒
	AuditKeepDays int // 天
	StateCalls    int // 每站点每 180 秒的读调用预算
	ProofTTL      int // 秒
	RedisAddr     string
	RedisPassword string
	RedisDB       int
	SyncProxies   []string
}

// The tunables' defaults and bounds. The bounds keep a typo from quietly
// crippling the sync (too slow) or hammering the pools (too fast), and the
// audit retention from being wiped weekly or kept forever.
const (
	defaultChannelEvery  = 300
	defaultSiteEvery     = 300
	defaultBoardEvery    = 60
	defaultAuditKeepDays = 90
	defaultStateCalls    = 240
	defaultProofTTL      = 300
)

// Resolve applies the env override and validates the result. Every problem is
// reported together, so one round of fixing suffices. The caller fail-fasts on
// the error: the process must not come up serving with these missing (design
// doc §4.7).
func (n NaSub) Resolve() (ResolvedNaSub, error) {
	out := ResolvedNaSub{MasterKey: []byte(n.MasterKey), TrustedProxies: n.TrustedProxies,
		ChannelEvery: n.ChannelEvery, SiteEvery: n.SiteEvery, BoardEvery: n.BoardEvery,
		AuditKeepDays: n.AuditKeepDays, StateCalls: n.StateCalls, ProofTTL: n.ProofTTL,
		RedisAddr: strings.TrimSpace(n.RedisAddr), RedisPassword: n.RedisPassword,
		RedisDB: n.RedisDB, SyncProxies: append([]string(nil), n.SyncProxies...)}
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
		problems = append(problems, "settings.extend.nasub.channelevery 须在 60–3600 秒之间（留空默认 300）")
	}
	if n.SiteEvery != 0 && (n.SiteEvery < 60 || n.SiteEvery > 3600) {
		problems = append(problems, "settings.extend.nasub.siteevery 须在 60–3600 秒之间（留空默认 300）")
	}
	if n.BoardEvery != 0 && (n.BoardEvery < 60 || n.BoardEvery > 3600) {
		problems = append(problems, "settings.extend.nasub.boardevery 须在 60–3600 秒之间（留空默认 60）")
	}
	if n.AuditKeepDays != 0 && (n.AuditKeepDays < 7 || n.AuditKeepDays > 1095) {
		problems = append(problems, "settings.extend.nasub.auditkeepdays 须在 7–1095 天之间（留空默认 90）")
	}
	if n.StateCalls != 0 && (n.StateCalls < 30 || n.StateCalls > 2000) {
		problems = append(problems, "settings.extend.nasub.statecalls 须在 30–2000 之间（每站点每 180 秒的读调用预算，留空默认 240；调大须同步抬高上游 GLOBAL_API_RATE_LIMIT）")
	}
	if n.ProofTTL != 0 && (n.ProofTTL < 60 || n.ProofTTL > 1800) {
		problems = append(problems, "settings.extend.nasub.proofttl 须在 60–1800 秒之间（留空默认 300）")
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
	if out.ProofTTL == 0 {
		out.ProofTTL = defaultProofTTL
	}
	return out, nil
}
