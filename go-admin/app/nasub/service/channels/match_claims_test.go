package channels

import (
	"context"
	"testing"

	"go-admin/app/nasub/models"
)

// matchClaims 的运行时模型口径：类型级停用摘除（可选模型页只停用不删除，
// 模板保存校验不回溯存量行）+ 分组范围交集（分组调小不回溯存量模板）——
// 两条都是保存校验的提交侧镜像；摘完为空的声明自然匹配不出渠道。
func TestMatchClaims(t *testing.T) {
	disabled := map[string]bool{"m-off": true}
	scope := []string{"gpt-4o", "o3"}

	// 无停用无范围 = 原样保序
	if got := matchClaims("gpt-4o,o3,gpt-4o-mini", nil, nil); got != "gpt-4o,o3,gpt-4o-mini" {
		t.Fatalf("无口径应原样保序, 得 %q", got)
	}
	// 停用名摘除，其余保序
	if got := matchClaims("gpt-4o,m-off,o3", disabled, nil); got != "gpt-4o,o3" {
		t.Fatalf("停用名应摘除, 得 %q", got)
	}
	// 分组范围交集：越界名摘除
	if got := matchClaims("gpt-4o,gpt-4o-mini,o3", nil, scope); got != "gpt-4o,o3" {
		t.Fatalf("越界名应摘除, 得 %q", got)
	}
	// 双口径叠加
	if got := matchClaims("gpt-4o,m-off,gpt-4o-mini,o3", disabled, scope); got != "gpt-4o,o3" {
		t.Fatalf("停用与越界都应摘除, 得 %q", got)
	}
	// 全被摘 = 空串（模板不命中，而非报错）
	if got := matchClaims("m-off", disabled, nil); got != "" {
		t.Fatalf("全被摘应为空串, 得 %q", got)
	}
	// 空范围 = 不限制（仅停用口径生效）
	if got := matchClaims("gpt-4o,o3", disabled, nil); got != "gpt-4o,o3" {
		t.Fatalf("空范围不得误摘, 得 %q", got)
	}
}

// typeDisabledByType 的读取口径：按类型号归集 Disabled 名单，查无行 = 未
// 配置（空表放行，保存校验仍是底线）。
func TestTypeDisabledByType(t *testing.T) {
	db := syncSupplyDB(t)
	if err := db.AutoMigrate(&models.TypeModels{}); err != nil {
		t.Fatalf("migrate type models: %v", err)
	}
	ctx := context.Background()
	if err := db.Create(&models.TypeModels{ChannelType: 1, Models: "gpt-4o,m-off", Disabled: "m-off"}).Error; err != nil {
		t.Fatalf("seed type models: %v", err)
	}

	got := typeDisabledByType(ctx, db)
	if !got[1]["m-off"] || got[1]["gpt-4o"] {
		t.Fatalf("类型 1 的停用集应只含 m-off, 得 %v", got[1])
	}
	if len(got[14]) != 0 {
		t.Fatalf("未配置类型应为空集, 得 %v", got[14])
	}
}
