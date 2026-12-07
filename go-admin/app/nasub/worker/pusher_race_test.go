package worker

import (
	"sync"
	"testing"
	"time"
)

// TestPoolCursorConcurrentAccess 锁定 poolCursor 的并发纪律：两个
// goroutine 各刷各的池（各自的 poolLock 串行、跨池并行）时，对游标状态
// 的读写不得构成数据竞争。历史上这些字段是一批共享 map 的不同 key，只靠
// 每池一把的 poolLock 串行化——-race 下本用例直接报 DATA RACE，生产上
// 则是 `fatal error: concurrent map writes`（runtime throw，recover 接
// 不住，API 与 worker 一起死）。收进 per-pool 结构体后该类崩溃从结构上
// 消除；本用例保证它不回潮。
func TestPoolCursorConcurrentAccess(t *testing.T) {
	p := &Pusher{}
	const pools = 4
	const rounds = 200
	var wg sync.WaitGroup
	for poolID := int64(1); poolID <= pools; poolID++ {
		wg.Add(1)
		go func(id int64) {
			defer wg.Done()
			for round := 0; round < rounds; round++ {
				lk := p.poolLock(id)
				lk.Lock()
				c := p.cur(id)
				c.finger = "fp"
				c.tail = int64(round)
				c.tailTop = int64(round + 1)
				c.realtimeAt = int64(round)
				c.auditAt = int64(round)
				c.lastFull = time.Now()
				c.backlog = []int{round}
				c.probeCount = probeCounts{enabled: round, disabled: round / 2}
				if c.pass == nil {
					c.pass = &fullPass{started: time.Now(), page: round + 1, seen: map[int]bool{}}
				} else {
					c.pass.page++
					c.pass.dirtyAgain = round%2 == 0
				}
				c.loadedCur = true
				lk.Unlock()
			}
		}(poolID)
	}
	wg.Wait()
	for id := int64(1); id <= pools; id++ {
		c := p.cur(id)
		if c.finger != "fp" || !c.loadedCur || c.pass == nil || c.pass.page != rounds {
			t.Fatalf("pool %d cursor lost state: %+v", id, c)
		}
	}
}
