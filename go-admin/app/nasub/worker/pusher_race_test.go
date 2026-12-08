package worker

import (
	"context"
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

// TestReadFailsResumeUnderTheLock 锁定点读失败簿的加锁纪律。readFails 是
// 一张「站点 → 各渠道失败次数」的两层 map，所有站点的刷新轮共用：一个站点
// 的第一次点读失败往外层 map 写入它的条目，另一个站点落库读到的行
// （applyRows）则把这些渠道的点读机会还回去。后者曾在锁外先读外层 map 的
// 长度、有条目才加锁——与邻站点开条目的写撞上，-race 报 DATA RACE，生产上
// 是 `fatal error: concurrent map read and map write`（runtime throw，
// recover 接不住，API 与 worker 同进程一起没）。不跑 -race 也撞得上：把旧
// 代码放回去，本用例单次运行约四分之三的概率直接崩。现在每一次读写都在
// p.mu 里。
func TestReadFailsResumeUnderTheLock(t *testing.T) {
	p, pool := flakyPusher(t, &flakyAPI{multiPageAPI: &multiPageAPI{}})
	ctx := context.Background()
	var wg sync.WaitGroup
	// 邻站点们：每个新站点的第一次失败都是外层 map 的一次写入。
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 6000; i++ {
			p.pointReadFailed(int64(1000+i), 9, true)
		}
	}()
	// 本站点：一轮又一轮落库读到的行（applyRows 的入口处把机会还回去）。
	for round := 0; round < 400; round++ {
		if err := p.applyRows(ctx, pool, nil, channelRows(9)); err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
	}
	wg.Wait()

	// 簿记本身：连读到放弃的渠道，被列表页读到一次就重新可以点读。
	for n := 0; n < pointGiveUp; n++ {
		p.pointReadFailed(87, 9, true)
	}
	if !p.pointGivenUp(87, 9) {
		t.Fatalf("the channel is not given up after %d failures in a row", pointGiveUp)
	}
	if err := p.applyRows(ctx, pool, nil, channelRows(9)); err != nil {
		t.Fatal(err)
	}
	if p.pointGivenUp(87, 9) {
		t.Fatal("the channel is still given up after a read landed it: applyRows did not hand its point reads back")
	}
}
