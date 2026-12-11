package service

import (
	"errors"
	"sync"
	"time"

	"go-admin/app/nasub/service/newapi"
)

// site_guard.go —— 每站点的调用守门：最小间隔限流 + 连续失败熔断。进程内
// 一份（配合单写者租约足够），不加锁的 map 读写都在持锁方法里。
//
// 限流：同站点的管理调用（推送/对账/日志）至少间隔 MinCallInterval——一
// 轮内的并发分组不会挤在同一毫秒打站点。熔断：连续 Fail 到阈值即跳闸，
// OpenFor 指数加倍封顶，期间 Allow 直接拒绝（站点歇，我们不敲）——成功
// 一次即复位。
const (
	siteMinCallInterval = 1 * time.Second
	siteFailTripAt      = 5
	siteOpenBase        = 30 * time.Second
	siteOpenMax         = 10 * time.Minute
)

type siteGuardState struct {
	lastCall  time.Time
	fails     int
	openUntil time.Time
	openFor   time.Duration
}

// SiteGuard 限流与熔断的进程内状态。
type SiteGuard struct {
	mu    sync.Mutex
	sites map[int]*siteGuardState
}

func newSiteGuard() *SiteGuard {
	return &SiteGuard{sites: map[int]*siteGuardState{}}
}

var (
	// siteGuard 是推送/生命周期对账的守门状态。
	siteGuard = newSiteGuard()
	// logGuard 是请求日志同步的守门状态：限流同款，熔断分列——日志侧
	// 连续失败只停日志同步，不把同站点的推送也挡掉（一个导出慢但推送
	// 正常的站点，不该被日志侧的超时连坐）。
	logGuard = newSiteGuard()
)

// AllowSite 报「现在能不能敲这个站点」：熔断打开 = false；距上次调用不
// 足最小间隔 = false（本轮放弃，下轮再来——限流宁可慢不可压站点）。
func AllowSite(siteId int, now time.Time) bool { return siteGuard.allow(siteId, now) }

// ReportSite 记一次站点调用的结果：成功复位熔断；失败计数到阈值即跳闸
// （开放时长指数加倍封顶）。
func ReportSite(siteId int, ok bool, now time.Time) { siteGuard.report(siteId, ok, now) }

// ReportSiteError keeps 429 throttling outside the failure ladder while
// holding the site until its advertised retry window.
func ReportSiteError(siteId int, err error, now time.Time) {
	if err == nil {
		ReportSite(siteId, true, now)
		return
	}
	var limited *newapi.RateLimitedError
	if errors.As(err, &limited) {
		siteGuard.hold(siteId, now.Add(limited.RetryAfter))
		return
	}
	ReportSite(siteId, false, now)
}

// AllowLogSite/ReportLogSite 是请求日志同步专用的同款守门（熔断独立）。
func AllowLogSite(siteId int, now time.Time) bool      { return logGuard.allow(siteId, now) }
func ReportLogSite(siteId int, ok bool, now time.Time) { logGuard.report(siteId, ok, now) }

// AllowLogSiteWait 阻塞重试直到可调用或超时（低频调用方专用）。结算对账
// 与日志同步舰队共用 logGuard 的最小间隔。两支 ticker 同时启动，但周期
// 为 600s 和 180s，部分节拍会同秒竞争；非阻塞 allow 在这些相位下可能输
// 给先占位的同步轮，对账 stat 不能因此长期被最小间隔拒绝。
// 等待循环让对账在间隔释放的空隙里插进去；熔断真打开时等满超时按不可用
// 回，错误落痕照旧。轮询用真实时钟（守门间隔本就是真实节奏）。
func AllowLogSiteWait(siteId int, maxWait time.Duration) bool {
	deadline := time.Now().Add(maxWait)
	for {
		if AllowLogSite(siteId, time.Now()) {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(gatePollEvery)
	}
}

// LogSiteTripped 报日志侧熔断是否跳闸中（不看最小间隔——间隔语义由调用方
// 按自己的节拍睡够，分段同步就是这么做的：判跳闸用舰队时钟（可注入），
// 睡间隔用真实节奏，两个域分开才不把测试的冻结时钟卡死）。
func LogSiteTripped(siteId int, now time.Time) bool {
	logGuard.mu.Lock()
	defer logGuard.mu.Unlock()
	st := logGuard.sites[siteId]
	return st != nil && now.Before(st.openUntil)
}

// gatePollEvery 是等待守门放行的轮询步长：间隔才 1s，200ms 一问足够细。
const gatePollEvery = 200 * time.Millisecond

// allow 报「现在能不能敲这个站点」（见包级 AllowSite 注释）。
func (g *SiteGuard) allow(siteId int, now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.sites[siteId]
	if st == nil {
		g.sites[siteId] = &siteGuardState{lastCall: now}
		return true
	}
	if now.Before(st.openUntil) {
		return false
	}
	if now.Sub(st.lastCall) < siteMinCallInterval {
		return false
	}
	st.lastCall = now
	return true
}

// report 记一次站点调用的结果（见包级 ReportSite 注释）。成功除复位计数
// 外还归零退避棘轮（openFor）：历史抖动把它推到 10min 封顶后，无论站点
// 健康多久都回不去——此后每次跳闸都从顶格起步，偶发抖动的站点长期忍受
// 超长停抄（出账跟着让路）。成功即回到基础 30s 冷启动。
func (g *SiteGuard) report(siteId int, ok bool, now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.sites[siteId]
	if st == nil {
		st = &siteGuardState{}
		g.sites[siteId] = st
	}
	if ok {
		st.fails = 0
		st.openUntil = time.Time{}
		st.openFor = 0
		return
	}
	st.fails++
	if st.fails >= siteFailTripAt {
		if st.openFor == 0 {
			st.openFor = siteOpenBase
		} else {
			st.openFor *= 2
			if st.openFor > siteOpenMax {
				st.openFor = siteOpenMax
			}
		}
		st.openUntil = now.Add(st.openFor)
		st.fails = 0 // 开放期结束重新计数
	}
}

func (g *SiteGuard) hold(siteId int, until time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.sites[siteId]
	if st == nil {
		st = &siteGuardState{}
		g.sites[siteId] = st
	}
	if until.After(st.openUntil) {
		st.openUntil = until
	}
}

// containsInt 报 id 是否在清单里（生命周期与推送两侧共用的小工具）。
func containsInt(ids []int, id int) bool {
	for _, v := range ids {
		if v == id {
			return true
		}
	}
	return false
}

// resetSiteGuard 清空进程内守门状态（测试用：冻结时钟下最小间隔会挡住
// 同站点的下一轮）。
func resetSiteGuard() {
	siteGuard.mu.Lock()
	siteGuard.sites = map[int]*siteGuardState{}
	siteGuard.mu.Unlock()
	logGuard.mu.Lock()
	logGuard.sites = map[int]*siteGuardState{}
	logGuard.mu.Unlock()
}
