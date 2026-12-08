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
	if id != "billcheck:42:at1700000000" {
		t.Fatalf("id = %q", id)
	}
	if id == billCheckID(p, due) {
		t.Fatal("the follow-up must never carry a slice id of the running task's kind: Asynq still holds it")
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

// 任务身份按时间片（idSlice）：同一片里的两次请求落到同一个任务——同一次
// 读的重复请求照旧合并；下一片换新身份——被 Asynq 归档的任务把身份占 90
// 天，固定身份（poolsync:7 / billcheck:42）一旦归档，这个池/渠道此后每次
// 入队都被静默拒掉。归档的墓碑现在最多堵一拍。
func TestTaskIDsAreSliced(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	p := BillCheckPayload{PoolID: 1, ChannelID: 42, NewAPIID: 7}
	for name, id := range map[string]func(time.Time) string{
		"pool sync":  func(at time.Time) string { return poolSyncID(7, at) },
		"bill check": func(at time.Time) string { return billCheckID(p, at) },
	} {
		first := id(now)
		if got := id(now.Add(idSlice - time.Nanosecond)); got != first {
			t.Errorf("%s: two asks inside one slice must share a task, got %q and %q", name, first, got)
		}
		if got := id(now.Add(idSlice)); got == first {
			t.Errorf("%s: the next slice must get a fresh id, both %q", name, got)
		}
	}
	// 不同主体互不相干。
	if poolSyncID(8, now) == poolSyncID(7, now) {
		t.Fatal("the id leaked to another pool")
	}
	if billCheckID(BillCheckPayload{PoolID: 1, ChannelID: 43}, now) == billCheckID(p, now) {
		t.Fatal("the id leaked to another channel")
	}
	// 续期身份（到点时刻）与时间片身份不同名，即便数字撞上也绝不是同一个任务。
	if BillCheckRequeueID(p, now) == billCheckID(p, now) {
		t.Fatal("a follow-up must never share an id with a slice-named ask")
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
