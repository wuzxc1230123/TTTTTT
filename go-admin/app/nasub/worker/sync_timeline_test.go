package worker

import (
	"encoding/json"
	"testing"
	"time"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/newapi"
)

// 推送成功后的同步时间线（数据测试）：渠道上号成功（created 投放）后，
// 不需要任何人工干预，worker 的定期轮会把站点实况刷进快照列
// （cached_status / cached_used_quota / cached_updated_at）与投放缓存行
// （state_json）；站点侧禁用后自动挂账单核对行，延迟入账的消耗回填两处
// 缓存，账单读数稳定后收口。每一步都对库断言，回答「推送成功后会不会
// 定期更新数据（含账单状态）」。

func TestPushedChannelSyncTimeline(t *testing.T) {
	api := &refreshAPI{enabled: 1, disabled: 0, tail: []int{}, rows: map[int]*newapi.Channel{}}
	p, pool := refreshPusher(t, api, 91)
	// 推送成功：created 投放，站点渠道 id 11，当前零消耗。
	seedPlacement(t, p.DB, 500, 91, "created", idPtr(11))
	api.rows[11] = &newapi.Channel{ID: 11, Status: 1, UsedQuota: 0}

	// 阶段 1：推完后的第一轮全量 —— 快照列与投放缓存行落库。
	api.list = []newapi.ListedChannel{{Channel: newapi.Channel{ID: 11, Status: 1, UsedQuota: 0}}}
	api.listTotal = 1
	round(t, p, pool)
	var ch models.Channel
	if err := p.DB.First(&ch, "id = ?", 500).Error; err != nil {
		t.Fatal(err)
	}
	if ch.CachedStatus == nil || *ch.CachedStatus != 1 {
		t.Fatalf("第一轮: cached_status = %v, want 1", ch.CachedStatus)
	}
	if ch.CachedUsedQuota == nil || *ch.CachedUsedQuota != 0 {
		t.Fatalf("第一轮: cached_used_quota = %v, want 0", ch.CachedUsedQuota)
	}
	if ch.CachedUpdatedAt == nil || *ch.CachedUpdatedAt == 0 {
		t.Fatalf("第一轮没有写快照（cached_updated_at 为空）")
	}
	stamp := *ch.CachedUpdatedAt
	var pl models.ChannelPlacement
	if err := p.DB.Where("channel_id = ?", 500).First(&pl).Error; err != nil {
		t.Fatal(err)
	}
	if len(pl.StateJson) == 0 || pl.StateAt == 0 {
		t.Fatalf("第一轮没有落投放缓存行 state_json")
	}

	// 阶段 2：站点消耗增长到 500（log tail 命中该渠道）—— 稳态 targeted
	// 轮只点读被命中的渠道，把新数刷进两处缓存：定期更新成立。
	api.rows[11] = &newapi.Channel{ID: 11, Status: 1, UsedQuota: 500}
	api.tail = []int{11}
	round(t, p, pool)
	ch = models.Channel{}
	if err := p.DB.First(&ch, "id = ?", 500).Error; err != nil {
		t.Fatal(err)
	}
	if ch.CachedUsedQuota == nil || *ch.CachedUsedQuota != 500 {
		t.Fatalf("消耗未定期同步: cached_used_quota = %v, want 500", ch.CachedUsedQuota)
	}
	pl = models.ChannelPlacement{}
	if err := p.DB.Where("channel_id = ?", 500).First(&pl).Error; err != nil {
		t.Fatal(err)
	}
	var cached newapi.Channel
	if err := json.Unmarshal(pl.StateJson, &cached); err != nil || cached.UsedQuota != 500 {
		t.Fatalf("投放缓存行未同步: state_json.UsedQuota = %v err = %v, want 500", cached.UsedQuota, err)
	}

	// 阶段 3：站点无变化 —— 空闲轮不重写（快照守卫），数不回退也不空转。
	time.Sleep(1100 * time.Millisecond) // 时间戳是秒粒度
	round(t, p, pool)
	ch = models.Channel{}
	if err := p.DB.First(&ch, "id = ?", 500).Error; err != nil {
		t.Fatal(err)
	}
	if *ch.CachedUpdatedAt != stamp {
		t.Fatalf("空闲轮重写了快照: %d -> %d", stamp, *ch.CachedUpdatedAt)
	}

	// 阶段 4：站点侧禁用（enabled 页消失、disabled 计数漂移触发全量）——
	// 缺席进 backlog，点读确认 status=2，快照更新并自动挂账单核对。
	api.list = nil
	api.listTotal = 0
	api.disabled = 1
	api.tail = nil
	api.rows[11] = &newapi.Channel{ID: 11, Status: 2, UsedQuota: 900} // 禁用前最后冲刺消耗
	round(t, p, pool)                                                // 漂移全量：11 缺席 → backlog
	if ids := p.cur(91).backlog; len(ids) != 1 || ids[0] != 11 {
		t.Fatalf("缺席渠道未进 backlog: %v", p.cur(91).backlog)
	}
	round(t, p, pool) // mop-up：点读确认禁用
	ch = models.Channel{}
	if err := p.DB.First(&ch, "id = ?", 500).Error; err != nil {
		t.Fatal(err)
	}
	if ch.CachedStatus == nil || *ch.CachedStatus != 2 {
		t.Fatalf("禁用未同步: cached_status = %v, want 2", ch.CachedStatus)
	}
	if ch.CachedUsedQuota == nil || *ch.CachedUsedQuota != 900 {
		t.Fatalf("禁用时的消耗未同步: cached_used_quota = %v, want 900", ch.CachedUsedQuota)
	}
	var row models.BillCheck
	if err := p.DB.Where("channel_id = ?", 500).First(&row).Error; err != nil {
		t.Fatalf("站点侧禁用没有自动挂账单核对: %v", err)
	}
	if row.Done || row.Reason != "disabled" || row.PoolId != 91 || row.NewApiId != 11 {
		t.Fatalf("账单核对行不符合预期: %+v", row)
	}

	// 阶段 5：账单核对（每 2 分钟一读）—— 延迟入账的消耗 950 回填两处缓存；
	// 读数与上次不同，稳定计数归零，核对行保持打开。
	statAPI := &statCountAPI{refreshAPI: api, stat: newapi.LogStat{Quota: 950}}
	pool.API = statAPI
	p.DB.Model(&models.BillCheck{}).Where("channel_id = ?", 500).
		Update("due_at", time.Now().Unix()-1)
	round(t, p, pool)
	ch = models.Channel{}
	if err := p.DB.First(&ch, "id = ?", 500).Error; err != nil {
		t.Fatal(err)
	}
	if ch.CachedUsedQuota == nil || *ch.CachedUsedQuota != 950 {
		t.Fatalf("延迟入账未回填快照列: cached_used_quota = %v, want 950", ch.CachedUsedQuota)
	}
	pl = models.ChannelPlacement{}
	if err := p.DB.Where("channel_id = ?", 500).First(&pl).Error; err != nil {
		t.Fatal(err)
	}
	cached = newapi.Channel{}
	if err := json.Unmarshal(pl.StateJson, &cached); err != nil || cached.UsedQuota != 950 {
		t.Fatalf("延迟入账未回填投放缓存行: state_json.UsedQuota = %v err = %v, want 950", cached.UsedQuota, err)
	}
	if err := p.DB.Where("channel_id = ?", 500).First(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.Done || row.LastQuota != 950 || row.StableRead != 0 {
		t.Fatalf("第一次核对后核对行状态不对: %+v, want open / 950 / 0", row)
	}

	// 阶段 6：读数稳定 —— 连续两次相同读数（950 == 950），第一次只累计计数。
	p.DB.Model(&models.BillCheck{}).Where("channel_id = ?", 500).
		Update("due_at", time.Now().Unix()-1)
	round(t, p, pool)
	if err := p.DB.Where("channel_id = ?", 500).First(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.Done || row.StableRead != 1 {
		t.Fatalf("一次相同读数就收口: done=%v stable_read=%d, want open / 1", row.Done, row.StableRead)
	}

	// 阶段 7：第二次相同读数且过了 settle floor（首次发现回拨 1 小时）——
	// 核对收口（done），最终账面定格 950。
	p.DB.Model(&models.BillCheck{}).Where("channel_id = ?", 500).Updates(map[string]any{
		"due_at":     time.Now().Unix() - 1,
		"first_seen": time.Now().Add(-time.Hour).Unix(),
	})
	round(t, p, pool)
	if err := p.DB.Where("channel_id = ?", 500).First(&row).Error; err != nil {
		t.Fatal(err)
	}
	if !row.Done || row.LastQuota != 950 || row.StableRead != 2 {
		t.Fatalf("账单稳定后未收口: %+v, want done / 950 / 2", row)
	}
	ch = models.Channel{}
	if err := p.DB.First(&ch, "id = ?", 500).Error; err != nil {
		t.Fatal(err)
	}
	if ch.CachedUsedQuota == nil || *ch.CachedUsedQuota != 950 {
		t.Fatalf("收口后账面被改动: cached_used_quota = %v, want 950", ch.CachedUsedQuota)
	}
}
