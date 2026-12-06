package channels

import (
	"context"
	"testing"

	"go-admin/app/nasub/models"
	commonmodels "go-admin/common/models"
)

// channelGroupCatalog 的全量目录口径：名字全量查回（查看弹窗按 group_id 解析
// 分组名、渠道编辑弹窗按模板找基线，都要全量目录），停用集合单独汇出——
// Types() 据此给行带 group_enabled，上传级联把停用组过滤出方案胶囊；范围
// 按组归集，给目录侧行级模型摘除（与 matchClaims 同口径）。
func TestChannelGroupCatalog(t *testing.T) {
	db := syncSupplyDB(t)
	if err := db.AutoMigrate(&models.ChannelGroup{}); err != nil {
		t.Fatalf("migrate channel group: %v", err)
	}
	ctx := context.Background()
	rows := []models.ChannelGroup{
		{Model: commonmodels.Model{Id: 11}, Name: "Test2", ChannelType: 1, Enabled: true, Models: "gpt-4o,o3"},
		{Model: commonmodels.Model{Id: 12}, Name: "Test", ChannelType: 1, Enabled: false, Models: "gpt-4o,gpt-4o-mini"},
	}
	for i := range rows {
		if err := db.Create(&rows[i]).Error; err != nil {
			t.Fatalf("seed group %d: %v", rows[i].Id, err)
		}
	}

	cat := channelGroupCatalog(ctx, db)
	if cat.names[11] != "Test2" || cat.names[12] != "Test" {
		t.Fatalf("名字应全量查回（停用组也要能给显示侧解析）, 得 %v", cat.names)
	}
	if len(cat.disabled) != 1 || !cat.disabled[12] || cat.disabled[11] {
		t.Fatalf("停用集合应只含 12, 得 %v", cat.disabled)
	}
	if got := cat.scope[11]; len(got) != 2 || got[0] != "gpt-4o" || got[1] != "o3" {
		t.Fatalf("范围应按组归集并清洗, 得 %v", got)
	}
}
