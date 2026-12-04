package channels

import (
	"context"
	"encoding/json"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
)

// shapeUpdateRequest：批次修改的请求归一——与上号同一把尺子。模式留空归一
// 为 single；标识留空沿用原标识；改模式必须连同新密钥；代理一行；extra
// 不收 setting。
func TestShapeUpdateRequest(t *testing.T) {
	old := models.Supply{Label: "客户A", Mode: "multi_to_single", MultiKeyMode: "random"}

	sh, err := shapeUpdateRequest(UpdateRequest{Label: " 客户B ", Key: "sk-1\nsk-2",
		Mode: "multi_to_single", MultiKeyMode: "polling", Models: " gpt-4o , gpt-4o ,o3"}, old)
	if err != nil {
		t.Fatalf("shape: %v", err)
	}
	if sh.label != "客户B" || sh.mode != "multi_to_single" || sh.key != "sk-1\nsk-2" {
		t.Errorf("归一失真: %+v", sh)
	}
	if got := sh.want; len(got) != 2 || got[0] != "gpt-4o" || got[1] != "o3" {
		t.Errorf("want = %v; want [gpt-4o o3]（去重保序）", got)
	}

	// 标识留空沿用原标识；模式留空归一 single
	sh, err = shapeUpdateRequest(UpdateRequest{Key: "sk-1", Models: "m",
		Proxy: " socks5://127.0.0.1:1080 "}, models.Supply{Label: "旧标识", Mode: "single"})
	if err != nil || sh.label != "旧标识" || sh.mode != "single" || sh.proxyLine != "socks5://127.0.0.1:1080" {
		t.Errorf("留空沿用失败: %+v, %v", sh, err)
	}

	// 密钥留空时改模式：拒绝（密钥是模式的载体，系统不保存密钥）
	if _, err := shapeUpdateRequest(UpdateRequest{Mode: "single", Models: "m"}, old); err == nil {
		t.Error("聚合批次改回单个但没给新密钥，应被拒")
	}
	// 密钥留空且模式/策略原样：放行（只改模型/中继等）
	if _, err := shapeUpdateRequest(UpdateRequest{Models: "m"}, old); err != nil {
		t.Errorf("原样模式 + 空密钥应放行: %v", err)
	}

	// batch（一行一渠道）不是匹配口径的形状
	if _, err := shapeUpdateRequest(UpdateRequest{Key: "a\nb", Mode: "batch", Models: "m"},
		models.Supply{Mode: "single"}); err == nil {
		t.Error("batch 应被拒")
	}
	// 代理多行 / 非法代理 / extra 夹带 setting / 空模型
	if _, err := shapeUpdateRequest(UpdateRequest{Key: "k", Models: "m",
		Proxy: "socks5://a:1\nsocks5://b:2"}, models.Supply{}); err == nil {
		t.Error("多行代理应被拒")
	}
	if _, err := shapeUpdateRequest(UpdateRequest{Key: "k", Models: "m", Proxy: "ftp://x"},
		models.Supply{}); err == nil {
		t.Error("非法代理应被拒")
	}
	if _, err := shapeUpdateRequest(UpdateRequest{Key: "k", Models: "m",
		Extra: json.RawMessage(`{"setting":"{}"}`)}, models.Supply{}); err == nil {
		t.Error("extra.setting 应被拒（代理/RPM 走专用字段）")
	}
	if _, err := shapeUpdateRequest(UpdateRequest{Key: "k", Models: " , "},
		models.Supply{}); err == nil {
		t.Error("空模型应被拒")
	}
}

// supplyExtraFor：供应商剥 base_url（上游地址不下发），管理员全量；非对象
// 的 extra 原样返回。
func TestSupplyExtraFor(t *testing.T) {
	full := json.RawMessage(`{"base_url":"https://res.example","other":"2024-02-01","model_mapping":"{}"}`)
	if got := supplyExtraFor(true, full); string(got) != `{"model_mapping":"{}","other":"2024-02-01"}` {
		t.Errorf("供应商 extra = %s; base_url 必须被剥掉", got)
	}
	if got := supplyExtraFor(false, full); string(got) != string(full) {
		t.Errorf("管理员 extra 应原样: %s", got)
	}
	if got := supplyExtraFor(true, nil); got != nil {
		t.Errorf("空 extra 应原样: %s", got)
	}
}

// createChannels：supply.Id > 0（批次修改挂子表到既有主表）只挂链不建行，
// WantStatus 随 NewChannel（0 = 启用兜底）。
func TestCreateChannelsAttachesToExistingSupply(t *testing.T) {
	db := existingSupplyDB(t)
	ctx := context.Background()
	root := &models.Supply{OwnerUserId: 7, AdminId: 7, Label: "客户A", Type: 1, Mode: "single"}
	if err := db.Create(root).Error; err != nil {
		t.Fatalf("seed supply: %v", err)
	}
	before := int64(0)
	if err := db.Model(&models.Supply{}).Where("id = ?", root.Id).Count(&before).Error; err != nil || before != 1 {
		t.Fatalf("supply rows = %d, %v", before, err)
	}

	ref := &models.Supply{}
	ref.Id = root.Id
	ids, err := createChannels(ctx, db, []NewChannel{
		{OwnerUserID: 7, AdminID: 7, TemplateID: 3, Label: "客户A", Name: "客户A-1",
			Spec: json.RawMessage(`{}`), PoolID: 9, NewAPIID: 601, WantStatus: 2},
		{OwnerUserID: 7, AdminID: 7, TemplateID: 4, Label: "客户A", Name: "客户A-2",
			Spec: json.RawMessage(`{}`), PoolID: 9, NewAPIID: 602},
	}, ref)
	if err != nil {
		t.Fatalf("createChannels: %v", err)
	}
	after := int64(0)
	if err := db.Model(&models.Supply{}).Where("id = ?", root.Id).Count(&after).Error; err != nil || after != 1 {
		t.Fatalf("只挂链不建行失败: supply rows = %d, %v", after, err)
	}
	var rows []models.Channel
	if err := db.Where("supply_id = ?", root.Id).Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("children = %d; want 2", len(rows))
	}
	for i, r := range rows {
		if r.Id != ids[i] {
			t.Fatalf("ids 顺序失配: %v vs %v", ids, rows)
		}
		want := 1
		if i == 0 {
			want = 2
		}
		if r.WantStatus != want {
			t.Errorf("channel %d want_status = %d; want %d", r.Id, r.WantStatus, want)
		}
	}
}

var existingSupplyDBRun atomic.Int64

func existingSupplyDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), existingSupplyDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Supply{}, &models.Channel{}, &models.ChannelPlacement{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}
