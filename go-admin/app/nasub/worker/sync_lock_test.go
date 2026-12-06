package worker

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
)

// 同站点互斥与同步间隔的守卫：RefreshOne（定期/事件轮入口）与 Resync（手动
// 全量复刻）共用 poolLock——同一站点的读调用区间不允许重叠（applyRows 的
// 「diff 判定→写库→提交哈希」三步只能由锁持有者执行）；间隔常量是同一渠道
// 两次同步的节奏，回退即回到「活跃 5 分钟、空闲 6 小时」的旧节拍。

// overlapTracker records each API call's [start, end] and answers whether any
// two spans intersected — serial callers only ever touch end-to-start.
type overlapTracker struct {
	mu    sync.Mutex
	spans [][2]time.Time
}

func (t *overlapTracker) span() func() {
	t.mu.Lock()
	start := time.Now()
	t.mu.Unlock()
	return func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		t.spans = append(t.spans, [2]time.Time{start, time.Now()})
	}
}

func (t *overlapTracker) hasOverlap() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	for i := range t.spans {
		for j := i + 1; j < len(t.spans); j++ {
			a, b := t.spans[i], t.spans[j]
			if a[0].Before(b[1]) && b[0].Before(a[1]) {
				return true
			}
		}
	}
	return false
}

// slowAPI wraps refreshAPI with a per-call delay and span tracking. It is
// deliberately not a FastBulkAPI, so the resync walks the list pages — the
// same read both paths race for. RecentDisabled is implemented here (the
// base fake lacks it).
type slowAPI struct {
	*refreshAPI
	disabled []newapi.ListedChannel
	disTotal int
	tracker  *overlapTracker
	delay    time.Duration
}

func (f *slowAPI) span() func() {
	done := f.tracker.span()
	time.Sleep(f.delay)
	return done
}

func (f *slowAPI) ChannelProbe(ctx context.Context, status int) (int, map[string]int, error) {
	defer f.span()()
	return f.refreshAPI.ChannelProbe(ctx, status)
}

func (f *slowAPI) LogTailPage(ctx context.Context, start, end int64, page int) (newapi.LogTailPage, error) {
	defer f.span()()
	return f.refreshAPI.LogTailPage(ctx, start, end, page)
}

func (f *slowAPI) Channel(ctx context.Context, id int) (newapi.Channel, error) {
	defer f.span()()
	return f.refreshAPI.Channel(ctx, id)
}

func (f *slowAPI) RecentEnabled(ctx context.Context, page int) ([]newapi.ListedChannel, int, error) {
	defer f.span()()
	return f.refreshAPI.RecentEnabled(ctx, page)
}

func (f *slowAPI) RecentDisabled(ctx context.Context, page int) ([]newapi.ListedChannel, int, error) {
	defer f.span()()
	if page > 1 {
		return nil, f.disTotal, nil
	}
	return f.disabled, f.disTotal, nil
}

func TestResyncAndRefreshSerializeOnPoolLock(t *testing.T) {
	tracker := &overlapTracker{}
	api := &slowAPI{
		refreshAPI: &refreshAPI{enabled: 1, disabled: 1, tail: []int{},
			list:      []newapi.ListedChannel{{Channel: newapi.Channel{ID: 11, Status: 1, UsedQuota: 500}}},
			listTotal: 1, rows: map[int]*newapi.Channel{}},
		disabled: []newapi.ListedChannel{{Channel: newapi.Channel{ID: 12, Status: 2}}},
		disTotal: 1,
		tracker:  tracker,
		delay:    30 * time.Millisecond,
	}
	// 并发双写共享内存库：busy_timeout 兜住 sqlite 的瞬时锁竞争；断言只看
	// API 调用区间（锁的性质），不看两侧任务各自的落库结果。
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:locktest-%d?mode=memory&cache=shared&_pragma=busy_timeout(10000)", refreshDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Channel{}, &models.ChannelPlacement{}, &models.BillCheck{}, &models.ResyncJob{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	db.Exec("CREATE TABLE IF NOT EXISTS sys_user (user_id INTEGER PRIMARY KEY, username TEXT)")
	p := &Pusher{DB: db,
		Pools: func() *connection.Pools {
			return connection.Fixed(&connection.Pool{ID: 95, Name: "t", QuotaPerUnit: 500000, API: api})
		},
		Every: time.Minute, stateRate: *budget(500)}
	seedPlacement(t, p.DB, 500, 95, "created", idPtr(11))
	job := models.ResyncJob{State: "running", StartedAt: time.Now().Unix()}
	if err := p.DB.Create(&job).Error; err != nil {
		t.Fatalf("seed job: %v", err)
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); p.RefreshOne(context.Background(), 95) }()
	go func() { defer wg.Done(); p.Resync(context.Background(), job) }()
	wg.Wait()

	if len(tracker.spans) < 4 {
		t.Fatalf("两条路径共 %d 次站点读，样本不足", len(tracker.spans))
	}
	if tracker.hasOverlap() {
		t.Fatalf("refresh 与 resync 的 %d 次站点读区间重叠：poolLock 互斥失效", len(tracker.spans))
	}
}

func TestSyncIntervalConstants(t *testing.T) {
	// 稳态节奏与全量对账保底：空闲渠道的定向刷新由自适应间隔拉长（上限
	// 30 分钟），全量对账每小时被圈一遍
	//（config 的 defaultChannelEvery=60 守卫在 extend_test.go 的默认值断言）。
	if stateEvery != 2*time.Minute {
		t.Fatalf("stateEvery = %v, want 2m", stateEvery)
	}
	if reconcileEvery != time.Hour {
		t.Fatalf("reconcileEvery = %v, want 1h", reconcileEvery)
	}
}
