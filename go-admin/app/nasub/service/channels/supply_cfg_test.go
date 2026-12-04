package channels

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
)

// 修改弹窗的主表回填源：supplyCfgs 按批次 id 取出提交表单原样（模型清单/
// 模型映射/出口代理/RPM），缺行缺席——老路径渠道没有主表，不报错。

var cfgDBRun atomic.Int64

func TestSupplyCfgsAnswersPrefillConfig(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), cfgDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Supply{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	sp := models.Supply{Label: "MOCK-批次A", Type: 1, Models: "gpt-4o,gpt-4o-mini",
		Mode: "single", ModelMapping: `{"gpt-4o":"gpt-4o-2024-08-06"}`,
		Proxy: "socks5://127.0.0.1:1080", RpmLimit: 600, RpmRampMinutes: 5, Status: 1}
	if err := db.Create(&sp).Error; err != nil {
		t.Fatalf("seed supply: %v", err)
	}

	cfgs := supplyCfgs(context.Background(), db, []int{int(sp.Id), 404})
	got := cfgs[int(sp.Id)]
	if got == nil {
		t.Fatalf("supply %d 的回填配置缺席", sp.Id)
	}
	if got.Models != sp.Models || got.ModelMapping != sp.ModelMapping ||
		got.Proxy != sp.Proxy || got.RpmLimit != 600 || got.RpmRampMinutes != 5 {
		t.Fatalf("回填配置不符: %+v", got)
	}
	if cfgs[404] != nil {
		t.Fatalf("缺席行不应为 nil: %+v", cfgs[404])
	}
	if out := supplyCfgs(context.Background(), db, nil); len(out) != 0 {
		t.Fatalf("空入参应返回空表: %v", out)
	}
}
