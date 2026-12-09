// Package worker is the nasub module's background writers: the board's
// single-writer loop and the key-push worker. It self-registers a
// before-startup callback — the core registry runs these after the routers
// are built and before the process serves — so the module mounts its workers
// without touching cmd/.
package worker

import (
	"context"
	"encoding/json"
	"sync"

	log "github.com/go-admin-team/go-admin-core/v2/logger"
	"github.com/go-admin-team/go-admin-core/v2/sdk"
	svcsdk "github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"github.com/hibiken/asynq"

	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service"
	"go-admin/app/nasub/service/board"
	"go-admin/app/nasub/service/syncinfra"
)

var (
	boardOnce   sync.Once
	keyPushOnce sync.Once
	settleOnce  sync.Once
	// asynqSrv 是在跑的 Asynq server：优雅停机时 Shutdown（退出前回调）。
	asynqSrv    *asynq.Server
	registerOut sync.Once
)

func init() {
	sdk.Runtime.SetBefore(startWorkers)
}

// startWorkers launches the background writers once, off the startup path: a
// slow first round must not delay listen.
func startWorkers() {
	boardOnce.Do(func() {
		go board.NewRunner(runtime.Orm()).Start()
	})
	keyPushOnce.Do(func() {
		startKeyPush()
		// 请求日志同步：每分钟一轮，从启用站点增量抄有归属的消费日志——
		// 密钥页「请求日志」明细与结算出账共同的数据源（结算等它的游标
		// 收全了才出账，见 Settlements.logsReady）。
		logs := &service.KeyLogSync{Service: workerService()}
		go logs.Start()
	})
	settleOnce.Do(func() {
		// 结算出账：每 10 分钟一轮，把请求日志按「供应商 × UTC 自然日 × 模
		// 型」聚合成账单（折扣取站点推送规则）。昨天的账在 UTC 01:00 后的
		// 首轮才首出（日终 + 1h 给日志同步留收尾时宽）；出账前逐日验日志
		// 就绪，没收全的整日让路。最近两天全量重算对账、更早缺单补——
		// 「结算记录」页与供应商行弹窗的数据源。
		settle := &service.Settlements{Service: workerService()}
		go settle.Start()
	})
}

// workerService 组装 worker 裸构造的后台服务句柄：不走 MakeService（那是
// API 层的事），Orm 与 Log 自己接——Log 不接是 nil，错误路径一记日志就
// panic 掉整个进程。
func workerService() svcsdk.Service {
	return svcsdk.Service{
		Orm: runtime.Orm(),
		Log: log.NewHelper(log.DefaultLogger),
	}
}

// startKeyPush mounts the supply-key push worker: the sweep ticker is the
// delivery guarantee (every due group is processed whatever happened to the
// queue), the Asynq server is the「尽快」trigger — mounted only when Redis
// was configured (runtime.Queue() nil = sweep-only mode).
func startKeyPush() {
	push := &service.KeyPush{Service: workerService()}
	go push.Start()
	if q := runtime.Queue(); q != nil {
		mux := asynq.NewServeMux()
		mux.HandleFunc(syncinfra.TaskKeyPush, func(ctx context.Context, t *asynq.Task) error {
			var p syncinfra.KeyPushPayload
			if err := json.Unmarshal(t.Payload(), &p); err != nil {
				return nil // 坏载荷直接丢弃——sweep 会兜底，不值得进归档
			}
			push.ProcessGroup(ctx, p.SiteId, p.RuleId)
			return nil
		})
		srv := asynq.NewServer(q.RedisOpt(), asynq.Config{
			Concurrency: 4,
			Queues:      map[string]int{syncinfra.QueueDefault: 1},
		})
		asynqSrv = srv
		registerOut.Do(func() {
			sdk.Runtime.SetShutdown(func(ctx context.Context) {
				if asynqSrv != nil {
					// 优雅停机：在飞任务跑完（在途推送不丢——未落库的行仍在
					// pending/租约里，重启后 sweep 接着来）
					asynqSrv.Shutdown()
				}
			})
		})
		go func() {
			if err := srv.Run(mux); err != nil {
				// 跑不起来（Redis 半路失联）不致命：sweep 还在按节拍对账。
				// push.Log 是注入字段、worker 裸构造时是 nil，这里用包级 logger。
				log.Errorf("nasub key push asynq server: %s", err)
			}
		}()
	}
}
