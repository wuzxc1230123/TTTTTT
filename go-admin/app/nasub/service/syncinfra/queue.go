// Package syncinfra is the nasub module's async-delivery plumbing: the Asynq
// queue over Redis that carries「尽快触发」kicks for the key-push worker.
//
// 最终一致的真源在数据库（nasub_supply_key_channel 的状态机 + 定期对账
// sweep）：队列消息丢了、Redis 宕了、worker 重启了，都只是触发变慢，推送
// 本身不会丢——sweep 按到期行把欠的账补上。不配 Redis（addr 空）时整条队
// 列退场，模块照常工作，只是每次推送都等 sweep 的节拍。
package syncinfra

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
)

// QueueDefault is the only queue this module needs: key-push kicks are small
// and few, they share one lane.
const QueueDefault = "default"

// TaskKeyPush kicks the push worker to process one (site, rule) group now.
const TaskKeyPush = "nasub:key_push"

// KeyPushPayload identifies the group to process.
type KeyPushPayload struct {
	SiteId int `json:"site_id"`
	RuleId int `json:"rule_id"`
}

// RedisConfig captures Redis connection settings for the queue.
type RedisConfig struct {
	Addr     string
	Password string
	DB       int
}

// Queue wraps the Asynq client. The rdb handle of the old queue (cursor
// stores, budgets) is gone with the sync system it served — the kick queue
// needs nothing beyond Asynq itself.
type Queue struct {
	cfg    RedisConfig
	client *asynq.Client
}

// OpenQueue connects to Redis and verifies reachability with a short ping.
// Returns nil, nil when Addr is empty (sweep-only mode).
func OpenQueue(ctx context.Context, cfg RedisConfig) (*Queue, error) {
	if cfg.Addr == "" {
		return nil, nil
	}
	opt := asynq.RedisClientOpt{Addr: cfg.Addr, Password: cfg.Password, DB: cfg.DB}
	probe := redis.NewClient(&redis.Options{
		Addr: cfg.Addr, Password: cfg.Password, DB: cfg.DB,
		DialTimeout: 3 * time.Second, ReadTimeout: 3 * time.Second, WriteTimeout: 3 * time.Second,
	})
	pctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := probe.Ping(pctx).Err(); err != nil {
		_ = probe.Close()
		return nil, fmt.Errorf("redis ping %s: %w", cfg.Addr, err)
	}
	_ = probe.Close()
	return &Queue{cfg: cfg, client: asynq.NewClient(opt)}, nil
}

// RedisOpt returns the asynq.RedisClientOpt for constructing the server side.
func (q *Queue) RedisOpt() asynq.RedisClientOpt {
	return asynq.RedisClientOpt{Addr: q.cfg.Addr, Password: q.cfg.Password, DB: q.cfg.DB}
}

// Close releases the client. Nil receiver is a no-op (sweep-only mode).
func (q *Queue) Close() error {
	if q == nil || q.client == nil {
		return nil
	}
	return q.client.Close()
}

// EnqueueKeyPush fires one kick. Best effort by contract: the sweep is the
// delivery guarantee, an enqueue error only slows this particular group
// until the next sweep tick, so the error goes back for the caller's log.
//
// 不设固定任务 ID：重复 kick 无害（认领幂等，没欠账的组是空转一拍），而
// 固定 ID 会踩旧队列踩过的坑——失败任务进归档态被 Asynq 按其 ID 扣住最长
// 90 天，同 ID 的后续任务一律被当重复静默拒绝，那一组就再也不触发。
// MaxRetry(0) 同因：重试的节奏归数据库的退避列管，不归队列。
func (q *Queue) EnqueueKeyPush(ctx context.Context, p KeyPushPayload) error {
	if q == nil {
		return nil
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	task := asynq.NewTask(TaskKeyPush, raw)
	_, err = q.client.EnqueueContext(ctx, task,
		asynq.Queue(QueueDefault), asynq.MaxRetry(0), asynq.Timeout(5*time.Minute))
	return err
}
