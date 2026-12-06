package main

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/go-admin-team/go-admin-core/v2/sdk"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/channels"
	common "go-admin/common/models"
)

// 播种 → 真实失联查询（service/channels LostChannels）闭环：五类失联来源
// 各一条、收敛对照行不出现在失联页、外部归因随行；「以站点为准」裁决只写
// 本地（want=快照实值、旗与归因清空）。
func TestSeedLostBatchScenarios(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:seedlost-%d?mode=memory&cache=shared", lostRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	for _, m := range []any{&models.Pool{}, &models.Supply{}, &models.Channel{}, &models.ChannelPlacement{}, &models.BillCheck{}} {
		if err := db.AutoMigrate(m); err != nil {
			t.Fatalf("migrate %T: %v", m, err)
		}
	}
	pool := models.Pool{Model: common.Model{Id: seedPoolID}, Name: "mock-site", QuotaPerUnit: defaultQPU}
	if err := db.Create(&pool).Error; err != nil {
		t.Fatalf("seed pool: %v", err)
	}

	if err := seedLostBatch(db, 1, pool); err != nil {
		t.Fatalf("seedLostBatch: %v", err)
	}
	// 幂等：重复播种不报错、不重复建批次
	if err := seedLostBatch(db, 1, pool); err != nil {
		t.Fatalf("re-seed: %v", err)
	}
	var supCount int64
	db.Model(&models.Supply{}).Where("label LIKE ?", lostSeedPrefix+"%").Count(&supCount)
	if supCount != 1 {
		t.Fatalf("重复播种应只保留一份批次, 得 %d", supCount)
	}

	// 走真实失联查询（runtime 注入，与 service 包测试同款）
	sdk.Runtime.SetDbByTenant("*", db)
	defer func() { sdk.Runtime.SetDbByTenant("*", nil) }()

	lost, truncated, err := channels.Service{}.LostChannels(context.Background(), channels.Caller{AllData: true}, 200)
	if err != nil {
		t.Fatalf("LostChannels: %v", err)
	}
	if truncated {
		t.Fatalf("6 行不应截断")
	}
	if len(lost) != 5 {
		t.Fatalf("失联页应有 5 行（五类来源；收敛对照行不出现）, 得 %d", len(lost))
	}
	wantSources := map[int]string{910101: "push_pending", 910102: "external", 910103: "auto_disabled", 910104: "batch_diverged", 910105: "unknown"}
	got := map[int]channels.LostChannel{}
	for _, r := range lost {
		got[r.ChannelID] = r
	}
	for id, source := range wantSources {
		r, ok := got[id]
		if !ok {
			t.Fatalf("渠道 %d 应在失联页", id)
		}
		if r.LostSource != source {
			t.Fatalf("渠道 %d 来源 = %q, want %q", id, r.LostSource, source)
		}
	}
	for _, r := range lost {
		if strings.Contains(r.Name, "收敛对照") {
			t.Fatalf("收敛对照行不应出现在失联页: %+v", r)
		}
	}
	if got[910102].ExternalBy != "ops-alice" || got[910102].ExternalAt == 0 {
		t.Fatalf("站点改动行应带操作人与时间, 得 %+v", got[910102])
	}

	// 「以站点为准」：站点改动行采纳后 want=快照实值(2)、旗与归因清空
	svc := channels.Service{}
	if err := svc.AdoptRemote(context.Background(), channels.Caller{AllData: true}, 910102, 1, "tester"); err != nil {
		t.Fatalf("AdoptRemote: %v", err)
	}
	var ch models.Channel
	if err := db.First(&ch, "id = ?", 910102).Error; err != nil {
		t.Fatalf("reload channel: %v", err)
	}
	if ch.WantStatus != 2 || ch.CachedStatus == nil || *ch.CachedStatus != 2 {
		t.Fatalf("采纳后 want 应等于快照实值 2, 得 want=%d cached=%v", ch.WantStatus, ch.CachedStatus)
	}
	var pl models.ChannelPlacement
	if err := db.Where("channel_id = ?", 910102).First(&pl).Error; err != nil {
		t.Fatalf("reload placement: %v", err)
	}
	if pl.StatusDirty || pl.ExternalNote != "" {
		t.Fatalf("采纳后旗与归因应清空, 得 dirty=%v note=%q", pl.StatusDirty, pl.ExternalNote)
	}

	// 账单核对候选在库（每日 sweep 的输入）
	var bc models.BillCheck
	if err := db.Where("channel_id = ?", 910102).First(&bc).Error; err != nil || !bc.Done {
		t.Fatalf("应存在已关闭的账单核对, err=%v row=%+v", err, bc)
	}
}

var lostRun atomic.Int64
