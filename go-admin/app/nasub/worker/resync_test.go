package worker

import (
	"context"
	"testing"
	"time"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
)

// 全量复刻执行器的数据测试：启用类走 bulk search（2000 行/页），停用类走
// 状态列表页；命中的本地投放把远端行刷进快照列与投放缓存，站点侧停用的
// 自动挂账单核对，任务台账随页收口。

// resyncAPI is the refresh fake plus the bulk endpoints the walker uses.
type resyncAPI struct {
	*refreshAPI
	bulk            []newapi.ListedChannel // /search 的启用类（全量）
	bulkTotal       int
	disabled        []newapi.ListedChannel
	disTotal        int
	bulkCalls, disCalls int
}

func (f *resyncAPI) BulkChannelsByStatus(ctx context.Context, status, typeFilter, page, pageSize int) ([]newapi.ListedChannel, int, error) {
	f.bulkCalls++
	if status != 1 {
		return nil, 0, nil
	}
	if page > 1 {
		return nil, f.bulkTotal, nil
	}
	return f.bulk, f.bulkTotal, nil
}

func (f *resyncAPI) RecentDisabled(ctx context.Context, page int) ([]newapi.ListedChannel, int, error) {
	f.disCalls++
	if page > 1 {
		return nil, f.disTotal, nil
	}
	return f.disabled, f.disTotal, nil
}

func resyncPusher(t *testing.T, api *resyncAPI, poolID int64) *Pusher {
	t.Helper()
	pool := &connection.Pool{ID: poolID, Name: "t", QuotaPerUnit: 500000, API: api}
	set := connection.Fixed(pool)
	p := &Pusher{DB: refreshDB(t), Pools: func() *connection.Pools { return set },
		Every: time.Minute, stateRate: *budget(500)}
	if err := p.DB.AutoMigrate(&models.ResyncJob{}); err != nil {
		t.Fatalf("migrate resync job: %v", err)
	}
	return p
}

func openJob(t *testing.T, p *Pusher) models.ResyncJob {
	t.Helper()
	job := models.ResyncJob{State: "running", StartedAt: time.Now().Unix()}
	if err := p.DB.Create(&job).Error; err != nil {
		t.Fatalf("seed job: %v", err)
	}
	return job
}

func jobRow(t *testing.T, p *Pusher, id int) models.ResyncJob {
	t.Helper()
	var row models.ResyncJob
	if err := p.DB.First(&row, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	return row
}

func TestResyncWalkerRefreshesSnapshots(t *testing.T) {
	fapi := &resyncAPI{refreshAPI: &refreshAPI{enabled: 1, disabled: 0, tail: []int{}, rows: map[int]*newapi.Channel{}}}
	p := resyncPusher(t, fapi, 91)
	seedPlacement(t, p.DB, 500, 91, "created", idPtr(11))

	fapi.bulk = []newapi.ListedChannel{{Channel: newapi.Channel{ID: 11, Status: 1, UsedQuota: 777}}}
	fapi.bulkTotal = 1

	p.Resync(context.Background(), openJob(t, p))

	var ch models.Channel
	if err := p.DB.First(&ch, "id = ?", 500).Error; err != nil {
		t.Fatal(err)
	}
	if ch.CachedUsedQuota == nil || *ch.CachedUsedQuota != 777 {
		t.Fatalf("bulk 复刻未落快照列: cached_used_quota = %v, want 777", ch.CachedUsedQuota)
	}
	if ch.CachedStatus == nil || *ch.CachedStatus != 1 {
		t.Fatalf("bulk 复刻未落状态: cached_status = %v, want 1", ch.CachedStatus)
	}
	row := jobRow(t, p, 1)
	if row.State != "done" || row.DonePages < 2 || row.Refreshed < 1 {
		t.Fatalf("任务台账未收口: %+v, want done / >=2 页 / >=1 行", row)
	}
}

func TestResyncWalkerRegistersDisabledBillWatch(t *testing.T) {
	fapi := &resyncAPI{refreshAPI: &refreshAPI{enabled: 1, disabled: 1, tail: []int{}, rows: map[int]*newapi.Channel{}}}
	p := resyncPusher(t, fapi, 92)
	seedPlacement(t, p.DB, 500, 92, "created", idPtr(11))
	seedPlacement(t, p.DB, 501, 92, "created", idPtr(12))

	fapi.bulk = []newapi.ListedChannel{{Channel: newapi.Channel{ID: 11, Status: 1, UsedQuota: 100}}}
	fapi.bulkTotal = 1
	fapi.disabled = []newapi.ListedChannel{{Channel: newapi.Channel{ID: 12, Status: 2, UsedQuota: 900}}}
	fapi.disTotal = 1

	p.Resync(context.Background(), openJob(t, p))

	var ch models.Channel
	if err := p.DB.First(&ch, "id = ?", 501).Error; err != nil {
		t.Fatal(err)
	}
	if ch.CachedStatus == nil || *ch.CachedStatus != 2 {
		t.Fatalf("停用类未落快照: cached_status = %v, want 2", ch.CachedStatus)
	}
	if ch.CachedUsedQuota == nil || *ch.CachedUsedQuota != 900 {
		t.Fatalf("停用渠道消耗未落快照: cached_used_quota = %v, want 900", ch.CachedUsedQuota)
	}
	var watch models.BillCheck
	if err := p.DB.Where("channel_id = ?", 501).First(&watch).Error; err != nil {
		t.Fatalf("站点侧停用未挂账单核对: %v", err)
	}
	if watch.Done || watch.Reason != "disabled" {
		t.Fatalf("账单核对行不对: %+v", watch)
	}
}
