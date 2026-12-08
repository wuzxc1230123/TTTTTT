package worker

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service"
	"go-admin/app/nasub/service/newapi"
)

// proxyPoolLoop 是代理池的心跳：每 Tunables.ProxyEvery（extend.nasub.
// proxyevery，默认 5 分钟）对池内每条代理发一次探测请求（经 newapi.
// WithProxy 走代理拨号，http/https/socks5(h) 都支持，目标 Tunables.
// ProxyProbeURL，HTTP < 400 判活），回写 Status/LatencyMs/FailCount/
// LastError——「保证状态」就是这一轮轮收敛。首轮立即执行（board 式
// catch-up）：重启/入库后不用干等一个周期。单写者锁保证多副本只有一个在
// 跑，探测不会翻倍；错误只记日志不中断。
func proxyPoolLoop(ctx context.Context, orm *gorm.DB) {
	proxyProbeRound(ctx, orm, "")
	replaceDeadProxyRefs(ctx, orm)
	t := time.NewTicker(runtime.Tune().ProxyEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-proxyKick:
		case <-t.C:
		}
		proxyProbeRound(ctx, orm, "")
		replaceDeadProxyRefs(ctx, orm)
	}
}

// proxyKick 唤醒心跳（容量 1：连击合并成一轮，探测不打堆）。
var proxyKick = make(chan struct{}, 1)

// KickProxyProbe 非阻塞唤醒一轮心跳（批量入库后立即探测）。kick 只落本
// 进程：本副本不是写者时 kick 落空，新代理等写者的下一个周期。
func KickProxyProbe() {
	select {
	case proxyKick <- struct{}{}:
	default:
	}
}

const (
	// proxyProbeTimeout 单条探测的往返上限。
	proxyProbeTimeout = 10 * time.Second
	// proxyRoundBudget 单轮整体上限：比 5 分钟默认周期短，慢代理成堆时不
	// 会把下一轮顶没。
	proxyRoundBudget = 4 * time.Minute
	// probeParallel 单轮并发探测数：高并发是心跳的硬要求——5 分钟一轮，
	// 池子上千条也要在一轮预算里探完（64 路 × 10s 上限 ≈ 一轮 6400 条）。
	// 每条代理是独立端点，互相之间只有出站带宽的竞争；与 DirectClient 的
	// MaxIdleConnsPerHost 同值。
	probeParallel = 64
)

// proxyProbeRound 读全池、有界并发逐条探测、逐条回写。probeURL 空时用
// Tune() 的配置值（单测直接传 httptest 地址）。
func proxyProbeRound(ctx context.Context, orm *gorm.DB, probeURL string) {
	if probeURL == "" {
		probeURL = runtime.Tune().ProxyProbeURL
	}
	rctx, cancel := context.WithTimeout(ctx, proxyRoundBudget)
	defer cancel()
	var items []models.ProxyPoolItem
	if err := orm.WithContext(rctx).Find(&items).Error; err != nil {
		if ctx.Err() == nil {
			log.Printf("proxy heartbeat: read pool: %v", err)
		}
		return
	}
	if len(items) == 0 {
		return
	}
	client := newapi.DirectClient(proxyProbeTimeout)
	sem := make(chan struct{}, probeParallel)
	var wg sync.WaitGroup
	for i := range items {
		wg.Add(1)
		sem <- struct{}{}
		go func(it models.ProxyPoolItem) {
			defer func() { <-sem; wg.Done() }()
			probeOne(rctx, orm, client, it, probeURL)
		}(items[i])
	}
	wg.Wait()
	client.CloseIdleConnections()
}

// probeOne 探测一条并回写（writeProbeResult 落库）。一次探测 = 按该行的
// 凭据拼代理地址 → DirectClient GET probeURL → 读小段丢掉。
func probeOne(ctx context.Context, orm *gorm.DB, client *http.Client, it models.ProxyPoolItem, probeURL string) {
	pctx, cancel := context.WithTimeout(ctx, proxyProbeTimeout)
	defer cancel()
	pctx, err := newapi.WithProxy(pctx, it.URL())
	if err != nil {
		// 入库已校验格式，这里只是兜底：脏行当场标死并留原因（它不会自愈）。
		writeProbeResult(ctx, orm, it, 0, err, true)
		return
	}
	req, err := http.NewRequestWithContext(pctx, http.MethodGet, probeURL, nil)
	if err != nil {
		writeProbeResult(ctx, orm, it, 0, err, true)
		return
	}
	started := time.Now()
	resp, err := client.Do(req)
	latency := int(time.Since(started).Milliseconds())
	if err != nil {
		writeProbeResult(ctx, orm, it, latency, err, false)
		return
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode >= 400 {
		writeProbeResult(ctx, orm, it, latency, fmt.Errorf("HTTP %d", resp.StatusCode), false)
		return
	}
	writeProbeResult(ctx, orm, it, latency, nil, false)
}

// proxyDeadFailures is how many probes in a row a proxy fails before it is
// declared dead. One dropped probe used to do it — and the same heartbeat
// then moved every channel on the proxy to another one, each move a channel
// edit pushed to the site. A proxy that answers again on a later round
// clears the count and stays where it was.
const proxyDeadFailures = 2

// writeProbeResult 落一次探测结果：成功清 FailCount/LastError 并回可用；
// 失败累加 FailCount、截断留原因（列宽 255）。判死要连续 proxyDeadFailures
// 次——一次超时只是这一轮没探到，不到次数状态保持原样。unusable 是这一行
// 本身拨不出去（脏数据）：等不来好转，当场判死。
func writeProbeResult(ctx context.Context, orm *gorm.DB, it models.ProxyPoolItem, latency int, err error, unusable bool) {
	updates := map[string]any{"last_check_at": time.Now().Unix(), "latency_ms": latency}
	if err == nil {
		updates["status"] = 1
		updates["fail_count"] = 0
		updates["last_error"] = ""
	} else {
		// 累加在库里做：it 是本轮开头读的快照，行在探测期间被别处改过的话，
		// 按快照写回会把那次改动抹掉。
		updates["fail_count"] = gorm.Expr("fail_count + 1")
		updates["last_error"] = oneLineErr(err)
		if unusable || it.FailCount+1 >= proxyDeadFailures {
			updates["status"] = 2
		}
		if ctx.Err() == nil {
			log.Printf("proxy heartbeat: %s: %v", it.Host, err)
		}
	}
	if uerr := orm.WithContext(ctx).Model(&models.ProxyPoolItem{}).Where("id = ?", it.Id).
		Updates(updates).Error; uerr != nil && ctx.Err() == nil {
		log.Printf("proxy heartbeat: update %d: %v", it.Id, uerr)
	}
}

// oneLineErr 把错误原因压成一行并截到列宽（last_error size:255）。
func oneLineErr(err error) string {
	s := strings.ReplaceAll(strings.TrimSpace(err.Error()), "\n", " ")
	if len(s) > 255 {
		s = s[:255]
	}
	return s
}

// replaceDeadProxyRefs 心跳之后跑：把引用已探死代理的渠道迁到池里的可用
// 代理。迁移实现在 service.ReplaceProxyRefs——心跳判死与「删除代理」共用
// 同一套规则（host 粗筛 + 完整 URL 核对、本地改 spec + config_dirty、
// reconcile 补推、审计留档）。没有可用替补时不动（渠道留在死代理上，等
// 该代理心跳恢复自愈或运营补代理；删除路径不同——代理行已删，没有替补
// 时直接清空引用改为直连，见 service.ClearProxyRefs）；引用方迁移完的死
// 代理保持 dead 状态即可，不再有渠道走它。
func replaceDeadProxyRefs(ctx context.Context, orm *gorm.DB) {
	var dead []models.ProxyPoolItem
	if err := orm.WithContext(ctx).Where("status = 2").Find(&dead).Error; err != nil {
		log.Printf("proxy replace: read dead proxies: %v", err)
		return
	}
	if len(dead) == 0 {
		return
	}
	alive := service.AliveProxyURLs(ctx, orm)
	if len(alive) == 0 {
		return // 没有可用替补：渠道留在死代理上，心跳恢复后自愈
	}
	moved, err := service.ReplaceProxyRefs(ctx, orm, dead, alive)
	if err != nil {
		log.Printf("proxy replace: migrate refs: %v", err)
		return
	}
	if moved > 0 {
		log.Printf("proxy replace: 迁移 %d 条渠道到可用代理", moved)
	}
}
