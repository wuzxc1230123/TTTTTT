package worker

import (
	"context"
	"testing"
	"time"
)

// loopGuard：panic 烧掉一轮而不是进程。第一次调用 panic，退避重启后第二次
// 调用进入常驻等待；ctx 取消后守卫退出。正常返回按异常退出同口径处理——
// 这里的任务本该 `for ctx.Err() == nil` 常驻，提前返回就是出了问题。
func TestLoopGuardRestartsAfterPanic(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// 退避收到毫秒级：测试走完 panic→重启→退市的全过程。
	oldBackoff := loopRestartBackoff
	loopRestartBackoff = time.Millisecond
	t.Cleanup(func() { loopRestartBackoff = oldBackoff })
	calls := 0
	entered := make(chan int, 4)
	done := make(chan struct{})
	go func() {
		defer close(done)
		loopGuard(ctx, "test", func() {
			calls++
			entered <- calls
			if calls == 1 {
				panic("boom")
			}
			<-ctx.Done() // 第二次起按常驻循环的口径：ctx 取消才返回
		})
	}()

	// 第一次进入即 panic，退避后重启出第二次调用。
	if c := <-entered; c != 1 {
		t.Fatalf("first call = %d, want 1", c)
	}
	select {
	case c := <-entered:
		if c != 2 {
			t.Fatalf("second call = %d, want 2 (the panic must restart the loop)", c)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("loopGuard did not restart after the panic (calls=%d)", calls)
	}

	// 常驻的第二次调用随 ctx 取消返回：守卫跟着退出，不再重启。
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("loopGuard did not exit after ctx was cancelled")
	}
	if calls < 2 {
		t.Fatalf("calls = %d, want >= 2 (one panic, one restart)", calls)
	}
}
