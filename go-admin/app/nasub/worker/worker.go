// Package worker is the nasub module's background writers: the key-push
// worker, the key-log sync and the settlement loop. It self-registers a
// before-startup callback — the core registry runs these after the routers
// are built and before the process serves — so the module mounts its workers
// without touching cmd/.
package worker

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	log "github.com/go-admin-team/go-admin-core/v2/logger"
	"github.com/go-admin-team/go-admin-core/v2/sdk"
	svcsdk "github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"github.com/hibiken/asynq"

	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service"
	"go-admin/app/nasub/service/syncinfra"
)

const asynqRetryInterval = 30 * time.Second

var (
	keyPushOnce sync.Once
	settleOnce  sync.Once
	// asynqSrv 是在跑的 Asynq server：优雅停机时 Shutdown（退出前回调）。
	asynqSrv    *asynq.Server
	asynqMu     sync.Mutex
	registerOut sync.Once
	workerCtx   context.Context
	workerStop  context.CancelFunc
	workerWG    sync.WaitGroup
)

func init() {
	sdk.Runtime.SetBefore(startWorkers)
}

// startWorkers launches the background writers once, off the startup path: a
// slow first round must not delay listen.
func startWorkers() {
	workerCtx, workerStop = context.WithCancel(context.Background())
	registerOut.Do(func() {
		sdk.Runtime.SetShutdown(func(ctx context.Context) {
			workerStop()
			done := make(chan struct{})
			go func() {
				var wg sync.WaitGroup
				wg.Add(1)
				go func() {
					defer wg.Done()
					workerWG.Wait()
				}()
				asynqMu.Lock()
				srv := asynqSrv
				asynqMu.Unlock()
				if srv != nil {
					wg.Add(1)
					go func() {
						defer wg.Done()
						srv.Shutdown()
					}()
				}
				wg.Wait()
				if err := runtime.CloseQueue(); err != nil {
					log.Warnf("nasub: Redis queue close failed: %s", err)
				}
				close(done)
			}()
			select {
			case <-done:
				log.Info("nasub: background workers stopped")
			case <-ctx.Done():
				log.Warn("nasub: background workers did not stop before the shutdown deadline")
			}
		})
	})
	// 看板不再有 writer：控制台改读本地统计（service/board.Stats 现查本地
	// 表），逐站点同步的 board worker 已随旧缓存包体系退场。
	keyPushOnce.Do(func() {
		startKeyPush(workerCtx)
		// 请求日志同步：每三分钟一轮，从有存活渠道的站点增量抄有归属的消费日志——
		// 密钥页「请求日志」明细与结算出账共同的数据源（结算等它的游标
		// 收全了才出账，见 Settlements.logsReady）。
		logs := &service.KeyLogSync{Service: workerService()}
		workerWG.Add(1)
		go func() {
			defer workerWG.Done()
			logs.StartContext(workerCtx)
		}()
	})
	settleOnce.Do(func() {
		// 结算出账：每 10 分钟一轮，把请求日志按「供应商 × UTC 自然日 × 模
		// 型」聚合成账单（折扣取站点推送规则）。昨天的账在 UTC 01:00 后的
		// 首轮才首出（日终 + 1h 给日志同步留收尾时宽）；出账前逐日验日志
		// 就绪，没收全的整日让路。最近两天全量重算对账、更早缺单补——
		// 「结算记录」页与供应商行弹窗的数据源。
		settle := &service.Settlements{Service: workerService()}
		workerWG.Add(1)
		go func() {
			defer workerWG.Done()
			settle.StartContext(workerCtx)
		}()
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
// queue), while Asynq is the「尽快」trigger that reconnects when configured
// Redis becomes available.
func startKeyPush(ctx context.Context) {
	push := &service.KeyPush{Service: workerService()}
	workerWG.Add(1)
	go func() {
		defer workerWG.Done()
		push.StartContext(ctx)
	}()
	workerWG.Add(1)
	go func() {
		defer workerWG.Done()
		ticker := time.NewTicker(asynqRetryInterval)
		defer ticker.Stop()
		for {
			if ctx.Err() != nil {
				return
			}
			if q := runtime.Queue(); q != nil {
				mux := asynq.NewServeMux()
				mux.HandleFunc(syncinfra.TaskKeyPush, keyPushTaskHandler(push))
				srv := asynq.NewServer(q.RedisOpt(), asynq.Config{
					Concurrency: 4,
					Queues:      map[string]int{syncinfra.QueueDefault: 1},
				})
				asynqMu.Lock()
				asynqSrv = srv
				asynqMu.Unlock()
				if err := srv.Run(mux); err != nil && ctx.Err() == nil {
					log.Errorf("nasub key push asynq server: %s", err)
				}
				asynqMu.Lock()
				if asynqSrv == srv {
					asynqSrv = nil
				}
				asynqMu.Unlock()
				if ctx.Err() != nil {
					return
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

// pushDispatcher 是 asynq kick 的分发目标（*service.KeyPush 满足）。接口
// 化只为把 handler 的载荷与分发语义做成可单测的纯函数——生产路径不走反射。
type pushDispatcher interface {
	ProcessGroup(ctx context.Context, siteId, ruleId int)
}

// keyPushTaskHandler 是 nasub:key_push 的 asynq 处理器：坏载荷直接丢弃
// （返回 nil 不进 asynq 重试/归档——sweep 每 30s 是投递保证，kick 只是加
// 速器，见 syncinfra/queue.go 的口径），好载荷分发到对应分组。
func keyPushTaskHandler(push pushDispatcher) func(taskCtx context.Context, t *asynq.Task) error {
	return func(taskCtx context.Context, t *asynq.Task) error {
		var p syncinfra.KeyPushPayload
		if err := json.Unmarshal(t.Payload(), &p); err != nil {
			return nil // 坏载荷直接丢弃——sweep 会兜底，不值得进归档
		}
		push.ProcessGroup(taskCtx, p.SiteId, p.RuleId)
		return nil
	}
}
