package worker

import (
	"context"
	"testing"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/newapi"
)

// applyRows 的批次派生挂钩：快照落库后按子渠道实况回写批次主表行（仅主表，
// 不级联 want）。站点自动禁用（3，语义=关）把批次翻停用；恢复启用翻回来。
// 审计记 system（audit 包的 worker 约定）。
func TestApplyRowsSyncsSupplyStatus(t *testing.T) {
	api := &refreshAPI{}
	p, pool := refreshPusher(t, api, 71)
	if err := p.DB.AutoMigrate(&models.Supply{}, &models.AuditLog{}); err != nil {
		t.Fatalf("migrate supply/audit: %v", err)
	}
	if err := p.DB.Create(&models.Supply{Id: 5, Status: 1}).Error; err != nil {
		t.Fatalf("seed supply: %v", err)
	}
	sid := 5
	if err := p.DB.Create(&models.Channel{Id: 500, SupplyId: &sid, WantStatus: 1, Name: "ch500"}).Error; err != nil {
		t.Fatalf("seed channel: %v", err)
	}
	if err := p.DB.Create(&models.ChannelPlacement{ChannelId: 500, PoolId: 71, State: "created", NewapiChannelId: idPtr(11)}).Error; err != nil {
		t.Fatalf("seed placement: %v", err)
	}
	ctx := context.Background()
	p.ensureMaps() // snapshots 的去重缓存随生命周期惰性初始化，直驱 applyRows 先补上
	want := map[int]int{11: 500}

	// 站点报错自动禁用（3）：实况全关 → 批次翻 2
	rows := map[int]*newapi.Channel{11: {ID: 11, Status: 3}}
	if err := p.applyRows(ctx, pool, want, rows); err != nil {
		t.Fatalf("applyRows disabled: %v", err)
	}
	var sp models.Supply
	if err := p.DB.First(&sp, "id = 5").Error; err != nil {
		t.Fatalf("reload supply: %v", err)
	}
	if sp.Status != 2 {
		t.Fatalf("快照 3（全关）应把批次翻成 2, 得 %d", sp.Status)
	}
	var audits int64
	if err := p.DB.Model(&models.AuditLog{}).Where("action = ?", "supply.auto_status").Count(&audits).Error; err != nil {
		t.Fatalf("count audit: %v", err)
	}
	if audits != 1 {
		t.Fatalf("真实翻转应写 1 条 system 审计, 得 %d", audits)
	}

	// 站点恢复启用：有一条 want=1 的「启用」→ 批次翻回 1
	rows = map[int]*newapi.Channel{11: {ID: 11, Status: 1}}
	if err := p.applyRows(ctx, pool, want, rows); err != nil {
		t.Fatalf("applyRows enabled: %v", err)
	}
	if err := p.DB.First(&sp, "id = 5").Error; err != nil {
		t.Fatalf("reload supply: %v", err)
	}
	if sp.Status != 1 {
		t.Fatalf("恢复启用后批次应翻回 1, 得 %d", sp.Status)
	}
	if audits := countAudit(t, p.DB, "supply.auto_status"); audits != 2 {
		t.Fatalf("两次真实翻转应共 2 条审计, 得 %d", audits)
	}
}

func countAudit(t *testing.T, db *gorm.DB, action string) int64 {
	t.Helper()
	var n int64
	if err := db.Model(&models.AuditLog{}).Where("action = ?", action).Count(&n).Error; err != nil {
		t.Fatalf("count audit %s: %v", action, err)
	}
	return n
}
