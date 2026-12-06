package service

import (
	"context"
	"encoding/json"
	"testing"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/dto"
)

// 迁移的负载计数跟着渠道走。assigned_count 是「最少分配优先」挑代理的依
// 据：死代理的引用迁到替补之后，迁走的不减、接手的不加，挑选就会一直偏
// 向已经扛着迁来渠道的替补，而死代理恢复之后永远排在最前——分到它的新
// 渠道反而最多。
func TestProxyRefsMigrationMovesTheLoadCount(t *testing.T) {
	db := proxyPoolDB(t)
	ctx := context.Background()

	dead := models.ProxyPoolItem{Label: "dead", Scheme: "socks5", Host: "deadhost:1",
		Username: "u", Password: "p", Status: 2, AssignedCount: 5}
	standIn := models.ProxyPoolItem{Label: "alive", Scheme: "http", Host: "alivehost:2", Status: 1, AssignedCount: 2}
	for _, p := range []models.ProxyPoolItem{dead, standIn} {
		if err := db.Create(&p).Error; err != nil {
			t.Fatalf("seed proxy: %v", err)
		}
	}
	if err := db.Exec("UPDATE nasub_proxy_pool SET deleted_at = 0").Error; err != nil {
		t.Fatalf("fix proxy deleted_at: %v", err)
	}

	// refChannel 造一条引用死代理（池子来源，spec 里是完整 URL）的渠道。
	refChannel := func(id int) {
		t.Helper()
		spec := channels.Spec{Mode: "single"}
		spec.Extra.Setting = `{"proxy":"` + dead.URL() + `"}`
		raw, _ := json.Marshal(spec)
		if err := db.Create(&models.Channel{Id: id, OwnerUserId: 1, Spec: raw, WantStatus: 1}).Error; err != nil {
			t.Fatalf("seed channel %d: %v", id, err)
		}
		if err := db.Create(&models.ChannelPlacement{ChannelId: id, PoolId: 1, State: "created", NewapiChannelId: &([]int{id})[0]}).Error; err != nil {
			t.Fatalf("seed placement %d: %v", id, err)
		}
	}
	countOf := func(host string) int64 {
		t.Helper()
		var row models.ProxyPoolItem
		if err := db.Where("host = ?", host).First(&row).Error; err != nil {
			t.Fatalf("reload %s: %v", host, err)
		}
		return row.AssignedCount
	}
	var deadRow models.ProxyPoolItem
	if err := db.Where("host = ?", "deadhost:1").First(&deadRow).Error; err != nil {
		t.Fatalf("reload dead: %v", err)
	}

	// 两条渠道迁走：死代理 5 → 3，替补 2 → 4。
	refChannel(910)
	refChannel(911)
	if err := db.Exec("UPDATE nasub_channel SET deleted_at = 0").Error; err != nil {
		t.Fatalf("fix channel deleted_at: %v", err)
	}
	moved, err := ReplaceProxyRefs(ctx, db, []models.ProxyPoolItem{deadRow}, AliveProxyURLs(ctx, db))
	if err != nil || moved != 2 {
		t.Fatalf("moved = %d, %v, want 2", moved, err)
	}
	if got := countOf("deadhost:1"); got != 3 {
		t.Fatalf("dead proxy count = %d, want 3 — the two channels that left are no longer its load", got)
	}
	if got := countOf("alivehost:2"); got != 4 {
		t.Fatalf("stand-in count = %d, want 4 — it now carries the two moved channels", got)
	}

	// 计数比迁走的引用少（计数之前的老渠道）：减到 0 为止，不降到负数。
	if err := db.Model(&models.ProxyPoolItem{}).Where("host = ?", "deadhost:1").Update("assigned_count", 1).Error; err != nil {
		t.Fatal(err)
	}
	refChannel(912)
	refChannel(913)
	if err := db.Exec("UPDATE nasub_channel SET deleted_at = 0").Error; err != nil {
		t.Fatalf("fix channel deleted_at: %v", err)
	}
	if moved, err := ReplaceProxyRefs(ctx, db, []models.ProxyPoolItem{deadRow}, AliveProxyURLs(ctx, db)); err != nil || moved != 2 {
		t.Fatalf("moved = %d, %v, want 2", moved, err)
	}
	if got := countOf("deadhost:1"); got != 0 {
		t.Fatalf("dead proxy count = %d, want 0 — a count does not go negative", got)
	}
	if got := countOf("alivehost:2"); got != 6 {
		t.Fatalf("stand-in count = %d, want 6", got)
	}

	// 删除路径：代理行先删，引用照迁，替补照记——死代理那一笔落空不是错。
	refChannel(914)
	if err := db.Exec("UPDATE nasub_channel SET deleted_at = 0").Error; err != nil {
		t.Fatalf("fix channel deleted_at: %v", err)
	}
	s := proxyPoolSvc(db)
	res, err := s.Remove(ctx, dto.ProxyPoolIdReq{Id: deadRow.Id}, 7, "ops")
	if err != nil {
		t.Fatalf("remove: %v", err)
	}
	if res.Migrated != 1 {
		t.Fatalf("migrated = %d, want 1", res.Migrated)
	}
	if got := countOf("alivehost:2"); got != 7 {
		t.Fatalf("stand-in count = %d after the removal, want 7", got)
	}
}
