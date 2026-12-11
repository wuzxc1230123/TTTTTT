package service

import (
	"context"
	"testing"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/dto"
	commonmodels "go-admin/common/models"
)

// 失联渠道页的尺子测试（AdminLostChannels / LostSourceExpr）：六类来源
// 各一行入选且归类正确；边界行——攒批等待（pending 未试过）、自动禁用
// 语义=关（want=2+cached=3）、无快照兜底（cached=0）、健康行、摘出行
// （站点状态与本钥无关）、removed 行——一律不得入选。再验来源过滤、
// 供应商过滤与分页。
func TestAdminLostChannels(t *testing.T) {
	db := keysDB(t)
	svc := keysSvc(db)

	if err := db.Create(&models.Site{Id: 1, Name: "s1", BaseUrl: "http://s1", QuotaPerUnit: 500000}).Error; err != nil {
		t.Fatalf("seed site: %v", err)
	}
	if err := db.Create(&models.SupplyKey{Id: 11, SubmitId: "sub-1", Label: "批次A", OwnerUserId: 7}).Error; err != nil {
		t.Fatalf("seed supply key: %v", err)
	}
	if err := db.Create(&adminmodels.SysUser{UserId: 7, Username: "gys", NickName: "n"}).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}

	// 基准行 = 健康建成行（want=1/cached=1）；mut 按用例改差异面
	seed := func(id int, mut func(*models.SupplyKeyChannel)) {
		t.Helper()
		row := models.SupplyKeyChannel{
			Model:       commonmodels.Model{Id: id},
			SupplyKeyId: 11, SiteId: 1, RuleId: 1, ChannelType: "anthropic",
			ChannelName: "lost-n", State: models.SupplyKeyChannelCreated,
			WantStatus: models.SupplyKeyStatusOn, CachedStatus: models.SiteChannelStatusEnabled,
		}
		if mut != nil {
			mut(&row)
		}
		if err := db.Create(&row).Error; err != nil {
			t.Fatalf("seed channel %d: %v", id, err)
		}
	}
	// ---- 入选：六类来源（id 与断言按位对齐）----
	seed(101, func(r *models.SupplyKeyChannel) { r.State = models.SupplyKeyChannelFailed; r.Attempts = 8 })  // ① push_failed
	seed(102, func(r *models.SupplyKeyChannel) { r.State = models.SupplyKeyChannelPending; r.Attempts = 2 }) // ② push_retrying
	seed(103, func(r *models.SupplyKeyChannel) { r.RemoteDeleted = true; r.CachedStatus = 0 })               // ③ remote_deleted
	seed(104, func(r *models.SupplyKeyChannel) { r.StatusDirty = true })                                     // ④ delivery_pending
	seed(105, func(r *models.SupplyKeyChannel) {                                                             // ⑤ site_disabled（手动）
		r.CachedStatus = models.SiteChannelStatusDisabled
		r.CachedUpdatedAt = 1765300000
	})
	seed(106, func(r *models.SupplyKeyChannel) { r.CachedStatus = models.SiteChannelStatusAuto }) // ⑤ site_disabled（自动）
	seed(107, func(r *models.SupplyKeyChannel) {                                                  // ⑥ still_enabled
		r.WantStatus = models.SupplyKeyStatusOff
		r.CachedStatus = models.SiteChannelStatusEnabled
	})
	// ---- 边界：不得入选 ----
	seed(201, func(r *models.SupplyKeyChannel) { r.State = models.SupplyKeyChannelPending }) // 攒批等待：attempts=0 不判
	seed(202, func(r *models.SupplyKeyChannel) {                                             // 自动禁用语义=关：want=2+cached=3 不判
		r.WantStatus = models.SupplyKeyStatusOff
		r.CachedStatus = models.SiteChannelStatusAuto
	})
	seed(203, func(r *models.SupplyKeyChannel) { r.CachedStatus = 0 }) // 无快照兜底到意图：cached=0 不判
	seed(204, func(*models.SupplyKeyChannel) {})                       // 全对齐（want=1/cached=1）不判
	seed(205, func(r *models.SupplyKeyChannel) {                       // 停用对齐不判
		r.WantStatus = models.SupplyKeyStatusOff
		r.CachedStatus = models.SiteChannelStatusDisabled
	})
	seed(206, func(r *models.SupplyKeyChannel) { r.Excluded = true }) // 摘出行：站点状态与本钥无关，状态类不判
	seed(207, func(r *models.SupplyKeyChannel) {                      // removed 行不判（残留脏标也不捞）
		r.State = models.SupplyKeyChannelRemoved
		r.StatusDirty = true
	})
	seed(208, func(r *models.SupplyKeyChannel) { r.State = models.SupplyKeyChannelFailed; r.Abandoned = true }) // 已废弃行退场

	var total int64
	list := make([]dto.AdminLostChannelItem, 0)
	req := dto.AdminLostChannelGetReq{}
	if err := svc.AdminLostChannels(context.Background(), req, &list, &total); err != nil {
		t.Fatalf("AdminLostChannels: %v", err)
	}
	if total != 7 {
		t.Fatalf("应恰有 7 条失联（六类各一，站点停用含手动/自动两行），得 %d: %+v", total, list)
	}
	got := map[int]string{}
	for _, r := range list {
		got[r.Id] = r.LostSource
	}
	want := map[int]string{
		101: "push_failed", 102: "push_retrying", 103: "remote_deleted",
		104: "delivery_pending", 105: "site_disabled", 106: "site_disabled",
		107: "still_enabled",
	}
	for id, src := range want {
		if got[id] != src {
			t.Fatalf("行 %d 归类 = %q, want %q（全部: %v）", id, got[id], src, got)
		}
	}
	for _, id := range []int{201, 202, 203, 204, 205, 206, 207, 208} {
		if _, ok := got[id]; ok {
			t.Fatalf("边界行 %d 不应入选（全部: %v）", id, got)
		}
	}
	// 行面与渠道管理同族：定位列随行（标签/提交人/分类/快照时间）
	for _, r := range list {
		if r.Id == 105 {
			if r.Label != "批次A" || r.OwnerName != "gys" || r.SubmitId != "sub-1" ||
				r.ChannelType != "anthropic" || r.SiteName != "s1" || r.CachedUpdatedAt != 1765300000 {
				t.Fatalf("105 行定位列不对: %+v", r)
			}
		}
	}

	// 来源过滤：push_failed 只回 ①；白名单外（如 unknown）忽略 = 全部
	req.Source = "push_failed"
	list = make([]dto.AdminLostChannelItem, 0)
	if err := svc.AdminLostChannels(context.Background(), req, &list, &total); err != nil {
		t.Fatalf("AdminLostChannels(source): %v", err)
	}
	if total != 1 || len(list) != 1 || list[0].Id != 101 {
		t.Fatalf("source=push_failed 应只回 101，得 %d 条: %+v", total, list)
	}
	req.Source = "unknown"
	list = make([]dto.AdminLostChannelItem, 0)
	if err := svc.AdminLostChannels(context.Background(), req, &list, &total); err != nil {
		t.Fatalf("AdminLostChannels(source=unknown): %v", err)
	}
	if total != 7 {
		t.Fatalf("白名单外来源应忽略（回全部 7 条），得 %d", total)
	}

	// 供应商模糊过滤 + 分页（id DESC：第二页应是 104/103/102）
	req = dto.AdminLostChannelGetReq{Owner: "gys", PageIndex: 2, PageSize: 3}
	list = make([]dto.AdminLostChannelItem, 0)
	if err := svc.AdminLostChannels(context.Background(), req, &list, &total); err != nil {
		t.Fatalf("AdminLostChannels(page): %v", err)
	}
	if total != 7 || len(list) != 3 {
		t.Fatalf("分页应 7 条取 3，得 total=%d len=%d", total, len(list))
	}
	for i, wantID := range []int{104, 103, 102} {
		if list[i].Id != wantID {
			t.Fatalf("第 2 页第 %d 行 = %d, want %d（id DESC）", i+1, list[i].Id, wantID)
		}
	}
}
