package worker

import (
	"github.com/prometheus/client_golang/prometheus"
)

// The module's runtime metrics (design doc §4.7/B3). Registered once; the
// endpoint they appear on is the framework's, not something this module adds.
// /ready deliberately does not include any of this (R9): a backend outage
// must not get a healthy replica restarted out of the rotation.
var (
	placementPending = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "nasub_placement_pending", Help: "channel placements by state (pending/pushing/created/failed)",
	}, []string{"state"})
	pushFailures = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "nasub_push_failures_total", Help: "push jobs given up on (state failed)",
	})
	poolUp = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "nasub_pool_up", Help: "1 while a pool answers, 0 while its Reason is set",
	}, []string{"pool"})
	requestLogSynced = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "nasub_request_log_synced_total", Help: "request log rows stored by the sync, by pool",
	}, []string{"pool"})
	requestLogLag = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "nasub_request_log_lag_seconds", Help: "how far a pool's request-log sync is behind now",
	}, []string{"pool"})
	// 同步节奏的调速仪表（设计 P0-3）：预算利用率（allowed/limited 之比）决
	// 定间隔能压到多密，429 计数确认越界，新鲜度与预算余量是看板上最直观的
	// 两个健康线。
	upstreamCalls = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "nasub_upstream_calls_total", Help: "upstream read calls by budget outcome (allowed/limited), by pool",
	}, []string{"pool", "outcome"})
	upstreamLimited = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "nasub_upstream_rate_limited_total", Help: "HTTP 429s received from a pool, by pool",
	}, []string{"pool"})
	refreshAge = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "nasub_refresh_age_seconds", Help: "seconds since a pool's cache was last confirmed fresh",
	}, []string{"pool"})
	refreshChanged = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "nasub_refresh_changed_total", Help: "placement cache rows actually written (hash diff), by pool",
	}, []string{"pool"})
	budgetRemaining = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "nasub_budget_remaining", Help: "read calls left in a pool's current 180s budget window (all egress)",
	}, []string{"pool"})
	// 每日兜底 sweep 没读到的已关闭核对（该池预算没回来/站点不可用），按池
	// 累计：持续增长 = 迟到入账在那一天没被折进缓存，账单可能少记。
	billSweepLeft = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "nasub_bill_sweep_left_total", Help: "closed bill watches the daily sweep left unread, by pool",
	}, []string{"pool"})
	// 出账轮撞上当天 00:30 UTC 的窗口墙被截断的次数：持续增长 = 当天的量
	// 常态跑不完 25 分钟窗口（游标续跑不丢账，但出账时间在往后拖）。
	settleDeadlineHits = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "nasub_settle_deadline_hits_total", Help: "daily billing rounds cut at their 00:30 UTC wall",
	})
	// 出账失败后重试的轮数：重试不设上限（当天账当天尽力），所以「重试了多少
	// 轮」得是看得见的数字——一个计费周期内持续增长 = 当天的账一直没冻上。
	settleRetries = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "nasub_settle_retry_rounds_total", Help: "daily billing rounds that failed and were scheduled again",
	})
	// 读数-账面漂移对账（service.BillDrift）：合并读数跌破出账水位的批次与
	// 其未计费缺口——站点重置属业务决定，系数漂移/sweep 漏读是补偿路径没
	// 接住；持续为正或增长就是需要人看的信号。
	billDriftBatches = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "nasub_bill_drift_below_batches", Help: "batches whose merged reading sits below their billing watermark",
	})
	billDriftQuota = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "nasub_bill_drift_below_quota", Help: "quota units of merged reading below the billing watermark (unbilled pending recovery)",
	})
	// 后台循环的 panic 计数（loopGuard）：非零 = 有任务崩溃重启过——护栏把
	// 爆炸半径压到单个任务，但反复非零说明那段代码或数据有病。
	loopPanics = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "nasub_worker_loop_panics_total", Help: "worker job rounds ended in a panic (restarted after backoff), by loop",
	}, []string{"loop"})
)

func init() {
	prometheus.MustRegister(placementPending, pushFailures, poolUp, requestLogSynced, requestLogLag,
		upstreamCalls, upstreamLimited, refreshAge, refreshChanged, budgetRemaining, billSweepLeft,
		settleDeadlineHits, settleRetries, billDriftBatches, billDriftQuota, loopPanics)
}

// setPlacementCounts is the Pusher's once-a-round queue depth.
func setPlacementCounts(rows []struct {
	State string
	N     int64
}) {
	placementPending.Reset()
	for _, r := range rows {
		placementPending.WithLabelValues(r.State).Set(float64(r.N))
	}
}
