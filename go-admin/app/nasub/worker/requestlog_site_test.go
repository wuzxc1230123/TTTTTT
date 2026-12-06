package worker

import (
	"context"
	"testing"
	"time"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/requestlog"
	"go-admin/app/nasub/service/syncinfra"
)

// 每站点独立同步分组的隔离性：一个站点的流卡住（站点慢、积压大），别的
// 站点照常在自己的分组里把整轮读完——串行扫池子的旧形状做不到这一点，
// 一个大站点把 2 分钟预算花完，后面所有站点的那一轮就被推出十分钟节奏。
// 两个分组合用同一个 Syncer 并发跑，也是它并发安全的证明（-race 下运行）。

// blockingStream is a site whose export never answers until released.
type blockingStream struct {
	*streamAPI
	entered chan struct{}
	release chan struct{}
}

func (b *blockingStream) StreamLogs(ctx context.Context, start, end int64, fn func(newapi.LogRow) error) (newapi.ExportStat, error) {
	select {
	case <-b.entered:
	default:
		close(b.entered)
	}
	<-b.release
	return b.streamAPI.StreamLogs(ctx, start, end, fn)
}

func TestRequestLogSitePassIsIsolatedPerSite(t *testing.T) {
	now := time.Now().Unix()
	// 行都放在窗口内部（worker 的真实时钟可能还停在 now 这一秒，now-30 是
	// 窗口上界本身，now-30 及更新的行会被窗口拒掉）。
	healthy := site(now, consume(int64(2001), now-45, 55, 500))
	healthy.rows = append(healthy.rows, consume(int64(2002), now-40, 55, 500))
	stuck := &blockingStream{
		streamAPI: site(now, consume(int64(1001), now-50, 55, 500)),
		entered:   make(chan struct{}),
		release:   make(chan struct{}),
	}

	db := refreshDB(t)
	if err := db.AutoMigrate(&models.RequestLog{}, &models.RequestLogCursor{}); err != nil {
		t.Fatalf("migrate the request log tables: %v", err)
	}
	set := connection.Fixed(
		&connection.Pool{ID: 91, Name: "stuck", QuotaPerUnit: 500000, API: stuck},
		&connection.Pool{ID: 92, Name: "healthy", QuotaPerUnit: 500000, API: healthy},
	)
	p := &Pusher{
		DB:     db,
		Pools:  func() *connection.Pools { return set },
		Budget: syncinfra.NewStrictBudget(500, time.Hour),
		Egress: syncinfra.NewEgressPool(nil),
	}
	p.ensureMaps()
	p.LogSync = &requestlog.Syncer{DB: db, Keep: requestlog.DefaultKeepDays * 24 * time.Hour}
	seedOwned(t, p, 9101, 91, 55, 3, 9)
	seedOwned(t, p, 9201, 92, 55, 3, 9)

	stuckDone := make(chan struct{})
	go func() {
		defer close(stuckDone)
		p.RequestLogSitePass(context.Background(), 91)
	}()
	select {
	case <-stuck.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the stuck site's stream never started")
	}

	// 卡住的站点占着它自己的分组：健康站点的这一拍照常完成。
	healthyDone := make(chan struct{})
	go func() {
		defer close(healthyDone)
		p.RequestLogSitePass(context.Background(), 92)
	}()
	select {
	case <-healthyDone:
	case <-time.After(10 * time.Second):
		t.Fatal("the healthy site's pass waited behind the stuck site: the sites are not isolated")
	}
	var n92 int64
	p.DB.Model(&models.RequestLog{}).Where("pool_id = ?", int64(92)).Count(&n92)
	if n92 != 2 {
		t.Fatalf("pool 92 stored %d rows while pool 91 was stuck, want 2", n92)
	}

	close(stuck.release)
	select {
	case <-stuckDone:
	case <-time.After(10 * time.Second):
		t.Fatal("the stuck site's pass never finished after release")
	}
	var n91 int64
	p.DB.Model(&models.RequestLog{}).Where("pool_id = ?", int64(91)).Count(&n91)
	if n91 != 1 {
		t.Fatalf("pool 91 stored %d rows after release, want 1", n91)
	}
	if c := cursorRow(t, p, 92); c.CursorAt < now-30 || c.CursorAt > time.Now().Unix()-30 {
		t.Fatalf("pool 92 cursor = %d, want it current (about %d)", c.CursorAt, now-30)
	}
}
