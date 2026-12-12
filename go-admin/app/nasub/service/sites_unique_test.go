package service

// sites_unique_test.go —— 站点唯一性口径（2026-12-12）：名称/地址在**启用
// 站点之间**唯一。禁用行不占名字/地址（「停用旧站 → 新建正确口径的新站」
// 的选错兜底路径依赖这一点）；重新启用时由 SetStatus 的冲突检查把关。
import (
	"context"
	"strings"
	"testing"

	"go-admin/app/nasub/models"
)

func TestSiteUniqueAmongEnabledAndEnableConflict(t *testing.T) {
	db := siteDB(t)
	svc := siteSvc(db)
	ctx := context.Background()
	site1 := models.Site{Name: "主站", BaseUrl: "https://a.example.com", Platform: models.PlatformNewAPIToken, Enabled: true, SettleMode: models.SettleModeLog}
	if err := db.Create(&site1).Error; err != nil {
		t.Fatal(err)
	}
	// 禁用态同地址行：不占登记位（站点2 稍后启用做冲突检查）。Enabled 有
	// default:true——Create 零值会被默认值顶掉（AGENTS.md gotcha），落库后
	// 显式 Update 关闸。
	site2 := models.Site{Name: "主站2", BaseUrl: "https://a.example.com", Platform: models.PlatformNewAPIToken, Enabled: false, SettleMode: models.SettleModeLog}
	if err := db.Create(&site2).Error; err != nil {
		t.Fatalf("disabled site should not occupy the url: %v", err)
	}
	if err := db.Model(&models.Site{}).Where("id = ?", site2.Id).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}

	// 启用态下同址/同名登记被拒（checkUnique 只对启用行查重）
	if err := svc.checkUnique(ctx, "主站2", "https://a.example.com", 0); err == nil || !strings.Contains(err.Error(), "站点地址已存在") {
		t.Fatalf("enabled same-url should conflict: %v", err)
	}
	// 旧站停用后：登记位释放
	if err := svc.SetStatus(ctx, int(site1.Id), false, 1, "tester"); err != nil {
		t.Fatal(err)
	}
	if err := svc.checkUnique(ctx, "主站2", "https://a.example.com", 0); err != nil {
		t.Fatalf("disabled site should not block registration: %v", err)
	}
	// 启用站点2：无启用冲突 → 放行；再启用站点1 → 与站点2 同址冲突被拒并点名
	if err := svc.SetStatus(ctx, int(site2.Id), true, 1, "tester"); err != nil {
		t.Fatalf("enable site2 with no conflict should pass: %v", err)
	}
	err := svc.SetStatus(ctx, int(site1.Id), true, 1, "tester")
	if err == nil || !strings.Contains(err.Error(), "启用冲突") || !strings.Contains(err.Error(), "主站2") {
		t.Fatalf("enable site1 should be rejected naming the conflict: %v", err)
	}
}
