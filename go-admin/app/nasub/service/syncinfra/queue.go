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
	"errors"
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

// Queue wraps the Asynq client. rdb 是攒批计数用的裸 Redis 连接（与队列同
// 一套连接配置；Asynq 客户端内部自管连接池，不共用句柄）。
type Queue struct {
	cfg    RedisConfig
	client *asynq.Client
	rdb    *redis.Client
}

// OpenQueue connects to Redis and verifies reachability with a short ping.
// Returns nil, nil when Addr is empty (sweep-only mode).
func OpenQueue(ctx context.Context, cfg RedisConfig) (*Queue, error) {
	if cfg.Addr == "" {
		return nil, nil
	}
	opt := asynq.RedisClientOpt{Addr: cfg.Addr, Password: cfg.Password, DB: cfg.DB}
	rdb := redis.NewClient(&redis.Options{
		Addr: cfg.Addr, Password: cfg.Password, DB: cfg.DB,
		DialTimeout: 3 * time.Second, ReadTimeout: 3 * time.Second, WriteTimeout: 3 * time.Second,
	})
	pctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := rdb.Ping(pctx).Err(); err != nil {
		_ = rdb.Close()
		return nil, fmt.Errorf("redis ping %s: %w", cfg.Addr, err)
	}
	return &Queue{cfg: cfg, client: asynq.NewClient(opt), rdb: rdb}, nil
}

// RedisOpt returns the asynq.RedisClientOpt for constructing the server side.
func (q *Queue) RedisOpt() asynq.RedisClientOpt {
	return asynq.RedisClientOpt{Addr: q.cfg.Addr, Password: q.cfg.Password, DB: q.cfg.DB}
}

// Close releases the client. Nil receiver is a no-op (sweep-only mode).
func (q *Queue) Close() error {
	if q == nil {
		return nil
	}
	var errs []error
	if q.client != nil {
		if err := q.client.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	if q.rdb != nil {
		if err := q.rdb.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// pushBatchKey 是一个 (站点,规则) 分流攒批计数器的 Redis 键。计数器只决
// 定「什么时候叫 worker 来看一眼」（触发时机）；攒批的事实源在数据库行
// 上（nasub_supply_key_channel 的 pending 行）——计数漂移/丢失最多让触发
// 慢一拍，sweep 兜底补上，推送不丢。
func pushBatchKey(siteId, ruleId int) string {
	return fmt.Sprintf("nasub:pushbatch:%d:%d", siteId, ruleId)
}

// IncrPushBatch 把该组的攒批计数原子加 delta（INCRBY：高并发提交不丢数、
// 不串行锁行），返回加后的值。sweep-only（无 Redis / nil 队列）恒 0——不
// 影响正确性，触发退回 sweep 节拍。错误交调用方记日志。
func (q *Queue) IncrPushBatch(ctx context.Context, siteId, ruleId int, delta int64) (int64, error) {
	if q == nil || q.rdb == nil {
		return 0, nil
	}
	return q.rdb.IncrBy(ctx, pushBatchKey(siteId, ruleId), delta).Result()
}

// ResetPushBatch 清零该组计数（阈值到点 kick 后调用）。并发下可能把紧邻
// 事务刚加的数一并清掉——无害：计数只是触发器不是账本，DB 行才是攒批事
// 实，worker 只按行凑整块。
func (q *Queue) ResetPushBatch(ctx context.Context, siteId, ruleId int) error {
	if q == nil || q.rdb == nil {
		return nil
	}
	return q.rdb.Del(ctx, pushBatchKey(siteId, ruleId)).Err()
}

// PushKicker 是上传提交后的分流计数与触发端口：Keys.Create 落库后按它给
// 每个命中的 (站点,规则) 计数，到分流阈值的那次 kick worker 立即冲刷并清
// 零。生产实现是 *Queue（Redis INCRBY，高并发原子）；测试可注入桩——接
// 口从 Queue 的三个方法自然长出，nil 接收者全部安全（sweep-only 模式）。
type PushKicker interface {
	IncrPushBatch(ctx context.Context, siteId, ruleId int, delta int64) (int64, error)
	ResetPushBatch(ctx context.Context, siteId, ruleId int) error
	EnqueueKeyPush(ctx context.Context, p KeyPushPayload) error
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
