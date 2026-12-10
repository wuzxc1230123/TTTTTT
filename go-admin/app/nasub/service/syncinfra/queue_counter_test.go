package syncinfra

import (
	"context"
	"testing"

	"github.com/alicebob/miniredis/v2"
)

// PushBatch 计数器（Redis 原子 INCRBY/DEL）对着真 Redis 协议验：累加语义、
// 清零语义、以及 sweep-only（nil 队列 / addr 空）的安全退位。计数键只在
// 有 Redis 的部署存在；漂移无害的口径见 queue.go 的注释。
func TestQueuePushBatchCounter(t *testing.T) {
	mr := miniredis.RunT(t)
	q, err := OpenQueue(context.Background(), RedisConfig{Addr: mr.Addr()})
	if err != nil {
		t.Fatalf("open queue: %v", err)
	}
	defer func() { _ = q.Close() }()

	ctx := context.Background()
	// 累加：两笔并发语义的顺序调用（3 + 2 = 5）
	if n, err := q.IncrPushBatch(ctx, 1, 2, 3); err != nil || n != 3 {
		t.Fatalf("incr 3 = %d err %v, want 3/nil", n, err)
	}
	if n, err := q.IncrPushBatch(ctx, 1, 2, 2); err != nil || n != 5 {
		t.Fatalf("incr 2 = %d err %v, want 5/nil", n, err)
	}
	// 键按 (站点,规则) 隔离：另一组互不掺和
	if n, err := q.IncrPushBatch(ctx, 1, 9, 1); err != nil || n != 1 {
		t.Fatalf("incr other rule = %d err %v, want 1/nil", n, err)
	}
	if !mr.Exists(pushBatchKey(1, 2)) || !mr.Exists(pushBatchKey(1, 9)) {
		t.Fatal("counter keys missing in redis")
	}
	// 清零：DEL 后重新从 0 计
	if err := q.ResetPushBatch(ctx, 1, 2); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if n, err := q.IncrPushBatch(ctx, 1, 2, 4); err != nil || n != 4 {
		t.Fatalf("incr after reset = %d err %v, want 4/nil", n, err)
	}
}

// sweep-only 退位：addr 空 → OpenQueue 给 nil；nil 队列的计数方法全部
// 零值安全（不报错、不计数）——Create 侧据此跳过触发，推送走 sweep。
func TestQueuePushBatchCounterSweepOnly(t *testing.T) {
	q, err := OpenQueue(context.Background(), RedisConfig{})
	if err != nil || q != nil {
		t.Fatalf("open with empty addr = %v, %v; want nil, nil", q, err)
	}
	var nilQueue *Queue
	if n, err := nilQueue.IncrPushBatch(context.Background(), 1, 2, 1); err != nil || n != 0 {
		t.Fatalf("nil incr = %d err %v, want 0/nil", n, err)
	}
	if err := nilQueue.ResetPushBatch(context.Background(), 1, 2); err != nil {
		t.Fatalf("nil reset err = %v, want nil", err)
	}
	if err := nilQueue.EnqueueKeyPush(context.Background(), KeyPushPayload{}); err != nil {
		t.Fatalf("nil enqueue err = %v, want nil", err)
	}
}
