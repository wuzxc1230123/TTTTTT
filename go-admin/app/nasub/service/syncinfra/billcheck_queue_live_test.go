package syncinfra

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/hibiken/asynq"
)

// 对着真 Redis + 真 Asynq 走一遍续期（NASUB_TEST_REDIS=host:port 时才跑）。
// 处理器运行期间，Asynq 一直持有本任务身份的键：同名入队被当作重复拒掉，
// 而这个拒绝在入队处是静默的——账单核对的续期此前正是这么丢的。带着
// 到点时刻的身份入队则落得下来。
func TestBillCheckFollowUpSurvivesTheRunningTask(t *testing.T) {
	addr := os.Getenv("NASUB_TEST_REDIS")
	if addr == "" {
		t.Skip("set NASUB_TEST_REDIS=host:port to run against a real Redis")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	q, err := OpenQueue(ctx, RedisConfig{Addr: addr})
	if err != nil {
		t.Fatalf("open queue: %v", err)
	}
	inspector := asynq.NewInspector(q.RedisOpt())
	defer inspector.Close()
	_ = inspector.DeleteQueue(QueueHigh, true)
	defer inspector.DeleteQueue(QueueHigh, true)

	const channel = 4242
	payload := BillCheckPayload{PoolID: 1, ChannelID: channel, NewAPIID: 7}
	fire := time.Now().Add(time.Hour).Truncate(time.Second)
	followUp := BillCheckRequeueID(payload, fire)
	if followUp == "billcheck:4242" {
		t.Fatal("the follow-up shares the running task's id")
	}

	srv := q.NewServer(1)
	mux := asynq.NewServeMux()
	var once sync.Once
	ran := make(chan error, 1)
	mux.HandleFunc(TaskBillCheck, func(hctx context.Context, task *asynq.Task) error {
		once.Do(func() {
			// 处理器内部：本任务身份的键还持着。
			if err := q.EnqueueBillCheck(hctx, payload, time.Hour); err != nil {
				ran <- err
				return
			}
			if err := q.RequeueBillCheck(hctx, payload, fire); err != nil {
				ran <- err
				return
			}
			ran <- nil
		})
		return nil
	})
	go func() { _ = srv.Run(mux) }() //nolint:errcheck // the test shuts it down below
	defer srv.Shutdown()

	if err := q.EnqueueBillCheck(ctx, payload, 0); err != nil {
		t.Fatalf("enqueue the first read: %v", err)
	}
	select {
	case err := <-ran:
		if err != nil {
			t.Fatalf("inside the handler: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("the task never ran")
	}
	srv.Shutdown() // the handler has returned: its own id is released by now

	// 处理器返回之后收尾有一瞬：等键落定。
	deadline := time.Now().Add(5 * time.Second)
	for {
		info, err := inspector.GetTaskInfo(QueueHigh, followUp)
		if err == nil {
			if info.State != asynq.TaskStateScheduled {
				t.Fatalf("follow-up state = %v, want scheduled", info.State)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the follow-up %q is not queued: %v — the chain ends after its first read", followUp, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	for {
		_, err := inspector.GetTaskInfo(QueueHigh, "billcheck:4242")
		if errors.Is(err, asynq.ErrTaskNotFound) {
			return // the enqueue under the running task's own id was refused, silently
		}
		if time.Now().After(deadline) {
			t.Fatalf("a task under the running task's own id = %v, want none", err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}
