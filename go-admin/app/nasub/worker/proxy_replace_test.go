package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/channels"
)

// 心跳判死后的渠道自愈：replaceDeadProxyRefs 找到引用死代理的渠道，把出口
// 代理换成池里的可用代理（本地改 spec + config_dirty，reconcile 补推）。
// - 只动池子来源的引用（spec 里有死代理完整 URL），用户自填的同 host 行不碰；
// - 没有可用替补时不动；
// - 幂等：迁移过的渠道 spec 不再含死代理 URL，第二轮不再命中。
var replaceDBRun atomic.Int64

func TestReplaceDeadProxyRefs(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), replaceDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.ProxyPoolItem{}, &models.Channel{}, &models.ChannelPlacement{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	dead := models.ProxyPoolItem{Label: "dead", Scheme: "socks5", Host: "deadhost:1",
		Username: "u", Password: "p", Status: 2}
	alive := models.ProxyPoolItem{Label: "alive", Scheme: "socks5", Host: "alivehost:2", Status: 1}
	for i, p := range []models.ProxyPoolItem{dead, alive} {
		p.Id = i + 1
		if err := db.Create(&p).Error; err != nil {
			t.Fatalf("seed proxy: %v", err)
		}
	}
	// sqlite + soft_delete 零值会写成 NULL：补 0 与生产行为对齐（自动条件
	// 是 deleted_at = 0），否则种子行被软删过滤看不见。
	if err := db.Exec("UPDATE nasub_proxy_pool SET deleted_at = 0").Error; err != nil {
		t.Fatalf("fix proxy deleted_at: %v", err)
	}
	// 渠道 1 引用死代理（池子来源，spec 里有完整 URL）；渠道 2 引用用户自填的
	// 同 host 行（无凭据、格式不同）——不该被碰。
	deadURL := dead.URL()
	ch1 := channels.Spec{Mode: "single"}
	ch1.Extra.Setting = `{"proxy":"` + deadURL + `"}`
	ch1Raw, _ := json.Marshal(ch1)
	ch2 := channels.Spec{Mode: "single"}
	ch2.Extra.Setting = `{"proxy":"socks5://deadhost:1"}`
	ch2Raw, _ := json.Marshal(ch2)
	for i, raw := range [][]byte{ch1Raw, ch2Raw} {
		id := 900 + i
		if err := db.Create(&models.Channel{Id: id, OwnerUserId: 1, Spec: raw, WantStatus: 1}).Error; err != nil {
			t.Fatalf("seed channel %d: %v", id, err)
		}
		if err := db.Create(&models.ChannelPlacement{ChannelId: id, PoolId: 1, State: "created", NewapiChannelId: &([]int{7, 8}[i])}).Error; err != nil {
			t.Fatalf("seed placement %d: %v", id, err)
		}
	}
	if err := db.Exec("UPDATE nasub_channel SET deleted_at = 0").Error; err != nil {
		t.Fatalf("fix channel deleted_at: %v", err)
	}
	if err := db.Exec("UPDATE nasub_channel_placement SET deleted_at = 0").Error; err != nil {
		t.Fatalf("fix placement deleted_at: %v", err)
	}

	replaceDeadProxyRefs(context.Background(), db)

	readSpec := func(id int) (string, bool) {
		var row models.Channel
		if err := db.First(&row, "id = ?", id).Error; err != nil {
			t.Fatalf("reload channel %d: %v", id, err)
		}
		var sp channels.Spec
		if json.Unmarshal(row.Spec, &sp) != nil {
			t.Fatalf("spec %d 非法", id)
		}
		return sp.Extra.Setting, sp.Extra.Setting != "" && !contains(sp.Extra.Setting, deadURL) && contains(sp.Extra.Setting, "alivehost:2")
	}

	// 渠道 900：死代理 URL 被换成可用代理
	setting1, ok1 := readSpec(900)
	if !ok1 {
		t.Fatalf("渠道 900 应换到可用代理, setting=%q", setting1)
	}
	// 渠道 901：用户自填行不碰
	setting2, _ := readSpec(901)
	if setting2 != `{"proxy":"socks5://deadhost:1"}` {
		t.Fatalf("用户自填的代理行不应被改, setting=%q", setting2)
	}
	// 意图通道：config_dirty 已置位（reconcile 补推）
	var pl models.ChannelPlacement
	if err := db.Where("channel_id = ?", 900).First(&pl).Error; err != nil {
		t.Fatalf("reload placement: %v", err)
	}
	if !pl.ConfigDirty {
		t.Fatalf("渠道 900 应标 config_dirty（reconcile 补推 setting）")
	}

	// 幂等：再跑一轮，spec 稳定（死代理 URL 已不在，不再命中）
	replaceDeadProxyRefs(context.Background(), db)
	if s, ok := readSpec(900); !ok {
		t.Fatalf("第二轮后渠道 900 的替换应保持, setting=%q", s)
	}
}

func contains(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
