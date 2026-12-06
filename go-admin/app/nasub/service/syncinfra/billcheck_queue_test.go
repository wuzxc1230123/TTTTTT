package syncinfra

import (
	"context"
	"testing"
	"time"
)

// 账单核对续期的任务身份。处理器自己的下一棒不能复用本任务的身份：Asynq
// 在处理器返回之前一直持有那个键，同名入队会被当作重复丢弃——而这个丢弃
// 是静默的，核对链在第一读之后就断了。续期的身份带着到点时刻：同一读的
// 两条路径（链自己、与它撞车的任务）落到同一个任务上。
func TestBillCheckRequeueID(t *testing.T) {
	p := BillCheckPayload{PoolID: 1, ChannelID: 42, NewAPIID: 7}
	due := time.Unix(1_700_000_000, 0)

	id := BillCheckRequeueID(p, due)
	if id != "billcheck:42:1700000000" {
		t.Fatalf("id = %q", id)
	}
	if id == "billcheck:42" {
		t.Fatal("the follow-up must never carry the running task's own id: Asynq still holds it")
	}
	if BillCheckRequeueID(p, due.Add(time.Second)) == id {
		t.Fatal("follow-ups due at different moments must be different tasks")
	}
	if BillCheckRequeueID(BillCheckPayload{PoolID: 1, ChannelID: 43, NewAPIID: 7}, due) == id {
		t.Fatal("the id leaked to another channel")
	}
	if BillCheckRequeueID(p, due) != id {
		t.Fatal("the same read asked twice must land on the same task")
	}
}

// 没有 Redis（本地、测试）：入队与续期都是空操作，不报错。
func TestBillCheckEnqueueWithoutRedisIsANoOp(t *testing.T) {
	ctx := context.Background()
	p := BillCheckPayload{PoolID: 1, ChannelID: 42}
	var none *Queue
	if err := none.EnqueueBillCheck(ctx, p, 0); err != nil {
		t.Fatalf("nil queue enqueue: %v", err)
	}
	if err := none.RequeueBillCheck(ctx, p, time.Now()); err != nil {
		t.Fatalf("nil queue requeue: %v", err)
	}
	bare := &Queue{}
	if err := bare.RequeueBillCheck(ctx, p, time.Time{}); err != nil {
		t.Fatalf("queue without a client requeue: %v", err)
	}
}
