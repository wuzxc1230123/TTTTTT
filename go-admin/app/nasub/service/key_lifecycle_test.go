package service

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/go-admin-team/go-admin-core/v2/logger"
	"github.com/go-admin-team/go-admin-core/v2/sdk/service"
	adminmodels "go-admin/app/admin/models"
	commonmodels "go-admin/common/models"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/dto"
	"go-admin/app/nasub/service/syncinfra"
)

// lifecycleDB 生命周期测试的库：站点/规则/模型/密钥之外，还要 sys_user 与
// 门户档案（家族可见性）。
func lifecycleDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := keysDB(t)
	if err := db.AutoMigrate(&adminmodels.SysUser{}, &models.PortalProfile{}); err != nil {
		t.Fatalf("migrate lifecycle: %v", err)
	}
	return db
}

// seedFamily 造一个供应商家族：7 = 供应商（Level 1），8 = 它创建的子供应
// 商（create_by = 7），9 = 别人家的供应商。
func seedFamily(t *testing.T, db *gorm.DB) {
	t.Helper()
	seed := []struct {
		id       int
		createBy int
		level    int
	}{
		{7, 0, models.LevelSupplier},
		{8, 7, models.LevelSub},
		{9, 0, models.LevelSupplier},
	}
	for _, s := range seed {
		u := adminmodels.SysUser{UserId: s.id, Username: "u", NickName: "n", CreateBy: s.createBy}
		if err := db.Create(&u).Error; err != nil {
			t.Fatalf("seed user %d: %v", s.id, err)
		}
		p := models.PortalProfile{UserId: s.id, Level: s.level}
		if err := db.Create(&p).Error; err != nil {
			t.Fatalf("seed profile %d: %v", s.id, err)
		}
	}
}

func keySvcOf(db *gorm.DB) *Keys {
	return &Keys{Service: service.Service{Orm: db, Log: logger.NewHelper(logger.DefaultLogger)}}
}

// 家族可见性：供应商看自己 + 子供应商的提交；子供应商只见自己；外人不
// 能管理别人的密钥。
func TestKeyFamilyScope(t *testing.T) {
	f := newFakeChannelSite(t)
	db := lifecycleDB(t)
	typeCode(t, db, "anthropic", 14)
	seedModelList(t, db, "anthropic", "claude-opus-4-5")
	enabledSiteWithRule(t, db, f.URL, "vip", 1, nil)
	seedFamily(t, db)

	s := keySvcOf(db)
	ctx := context.Background()
	if _, err := s.Create(ctx, 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeSingle, Key: "sk-a", RequestID: "req-f1",
	}); err != nil {
		t.Fatalf("submit: %v", err)
	}

	// 清单：供应商 7 能看到自己的提交；子供应商 8 只见自己的（可见性单向
	// ——供应商覆盖家族，子不反向）；外人 9 看不到
	list := make([]dto.SupplyKeyItem, 0)
	var count int64
	if err := s.List(ctx, 7, dto.SupplyKeyGetPageReq{}, &list, &count); err != nil {
		t.Fatalf("list supplier: %v", err)
	}
	if count != 1 {
		t.Fatalf("supplier count = %d, want 1", count)
	}
	if err := s.List(ctx, 8, dto.SupplyKeyGetPageReq{}, &list, &count); err != nil {
		t.Fatalf("list sub: %v", err)
	}
	if count != 0 {
		t.Fatalf("sub count = %d, want 0（子不反向看供应商）", count)
	}
	// 外人 9 看不到
	if err := s.List(ctx, 9, dto.SupplyKeyGetPageReq{}, &list, &count); err != nil {
		t.Fatalf("list outsider: %v", err)
	}
	if count != 0 {
		t.Fatalf("outsider count = %d, want 0", count)
	}

	// 管理：外人撤不了家族的密钥
	if err := s.Offline(ctx, 9, 1); err == nil || !strings.Contains(err.Error(), "密钥不存在") {
		t.Fatalf("foreign offline: err = %v", err)
	}
}

// 停用/启用：意图落库 + 脏标记，对账轮下发站点 SetStatus 后清标记。
func TestKeyLifecycleStatus(t *testing.T) {
	f := newFakeChannelSite(t)
	db := lifecycleDB(t)
	typeCode(t, db, "anthropic", 14)
	seedModelList(t, db, "anthropic", "claude-opus-4-5")
	enabledSiteWithRule(t, db, f.URL, "vip", 1, nil)

	s := keySvcOf(db)
	if _, err := s.Create(context.Background(), 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeBatch,
		Key: "sk-a\nsk-b", RequestID: "req-st",
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}
	markCreated(t, db)

	// 停用 key 1（一行一把密钥，split=1 → 各自成渠道）：主表 status=2，
	// 建成行意图落库后**当场下发站点**（同步推送），同伴 key 2 的行不受牵连
	synced, _, err := s.SetStatus(context.Background(), 7, 1, false)
	if err != nil || !synced {
		t.Fatalf("disable: synced %v err %v", synced, err)
	}
	var keyRow models.SupplyKey
	db.First(&keyRow, "id = ?", 1)
	if keyRow.Status != models.SupplyKeyStatusOff {
		t.Fatalf("key status = %d, want 2", keyRow.Status)
	}
	var subs []models.SupplyKeyChannel
	db.Where("supply_key_id = ?", 1).Find(&subs)
	for i := range subs {
		if subs[i].StatusDirty || subs[i].WantStatus != models.SupplyKeyStatusOff ||
			subs[i].CachedStatus != models.SupplyKeyStatusOff {
			t.Fatalf("row %d = dirty %v want %d cached %d", i, subs[i].StatusDirty, subs[i].WantStatus, subs[i].CachedStatus)
		}
	}
	var other models.SupplyKeyChannel
	db.Where("supply_key_id = ?", 2).First(&other)
	if other.StatusDirty {
		t.Fatal("sibling row must not be dirty")
	}
	f.mu.Lock()
	n := f.sets
	f.mu.Unlock()
	if n != 1 {
		t.Fatalf("site SetStatus calls = %d, want 1（当场同步，无需等对账轮）", n)
	}

	// 对账轮是兜底不是必经：同步已清账，再跑一轮不该重复下发
	resetSiteGuard()
	push := &KeyPush{Service: logSvc(db), nowf: func() int64 { return 1_800_000_000 }}
	push.ReconcileUpdates(context.Background())
	f.mu.Lock()
	n = f.sets
	f.mu.Unlock()
	if n != 1 {
		t.Fatalf("site SetStatus calls = %d after reconcile, want 1（幂等不重复）", n)
	}
}

// 后台渠道管理页的行级启停：落意图后当场同步下发站点（独占渠道渠道级
// SetStatus、聚批渠道摘钥/接回 SetKey 整串重写）；站点不可达时退回异步
// （脏标记保留，对账轮续推）；未建成/站点已删/不存在的行按人话拒绝。
// 守门限流同站调用至少间隔 1 秒——逐次 resetSiteGuard 让同步路径次次能走。
func TestAdminChannelStatus(t *testing.T) {
	f := newFakeChannelSite(t)
	db := lifecycleDB(t)
	typeCode(t, db, "anthropic", 14)
	seedModelList(t, db, "anthropic", "claude-opus-4-5")
	enabledSiteWithRule(t, db, f.URL, "vip", 2, nil) // split=2：3 把聚 2 块

	s := keySvcOf(db)
	ctx := context.Background()
	if _, err := s.Create(ctx, 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeBatch,
		Key: "sk-a\nsk-b\nsk-c", RequestID: "req-cst",
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}
	markCreated(t, db)
	// 渠道归属：块一（ch101）= sk-a + sk-b（聚批共享）；块二（ch102）=
	// sk-c（独占）——按块标站点渠道 id（markCreated 的逐行编号不适用聚批）
	var subs []models.SupplyKeyChannel
	db.Order("id ASC").Find(&subs)
	if len(subs) != 3 {
		t.Fatalf("sub rows = %d, want 3", len(subs))
	}
	chIds := []int{101, 101, 102}
	for i := range subs {
		if err := db.Model(&models.SupplyKeyChannel{}).Where("id = ?", subs[i].Id).
			Update("newapi_channel_id", chIds[i]).Error; err != nil {
			t.Fatalf("set channel id: %v", err)
		}
	}
	rowOf := func(id int) models.SupplyKeyChannel {
		var r models.SupplyKeyChannel
		db.First(&r, "id = ?", id)
		return r
	}
	keyStatusOf := func(id int) int {
		var k models.SupplyKey
		db.First(&k, "id = ?", id)
		return k.Status
	}

	// 独占渠道（ch102）停用：渠道级 SetStatus 当场下发——脏标清、快照同步；
	// 行是 key 3 的唯一一行，全行熄灯 → 密钥状态回卷停用
	resetSiteGuard()
	synced, _, err := s.AdminSetChannelStatus(ctx, subs[2].Id, false)
	if err != nil || !synced {
		t.Fatalf("disable solo: synced %v err %v", synced, err)
	}
	row := rowOf(subs[2].Id)
	if row.WantStatus != models.SupplyKeyStatusOff || row.StatusDirty || row.Excluded ||
		row.CachedStatus != models.SupplyKeyStatusOff {
		t.Fatalf("solo row = want %d dirty %v excluded %v cached %d",
			row.WantStatus, row.StatusDirty, row.Excluded, row.CachedStatus)
	}
	if ks := keyStatusOf(3); ks != models.SupplyKeyStatusOff {
		t.Fatalf("key 3 status = %d, want 2（唯一行熄灯回卷停用）", ks)
	}
	f.mu.Lock()
	sets := f.sets
	f.mu.Unlock()
	if sets != 1 {
		t.Fatalf("site SetStatus calls = %d, want 1", sets)
	}

	// 聚批渠道（ch101）停其一：有同伴 = 摘钥，SetKey 当场整串重写（不含
	// 本钥）——行保持 created、摘除标留着、脏标清
	resetSiteGuard()
	synced, _, err = s.AdminSetChannelStatus(ctx, subs[0].Id, false)
	if err != nil || !synced {
		t.Fatalf("disable pooled: synced %v err %v", synced, err)
	}
	row = rowOf(subs[0].Id)
	if !row.Excluded || row.StatusDirty || row.WantStatus != models.SupplyKeyStatusOff ||
		row.State != models.SupplyKeyChannelCreated {
		t.Fatalf("pooled row = excluded %v dirty %v want %d state %s",
			row.Excluded, row.StatusDirty, row.WantStatus, row.State)
	}
	if ks := keyStatusOf(1); ks != models.SupplyKeyStatusOff {
		t.Fatalf("key 1 status = %d, want 2（摘除即熄灯回卷停用）", ks)
	}
	f.mu.Lock()
	setKeys := f.setKeys
	f.mu.Unlock()
	if setKeys != 1 {
		t.Fatalf("site SetKey calls = %d, want 1", setKeys)
	}

	// 聚批渠道启用：接回——SetKey 带回本钥 + 渠道拨回启用，摘除标清掉
	resetSiteGuard()
	synced, _, err = s.AdminSetChannelStatus(ctx, subs[0].Id, true)
	if err != nil || !synced {
		t.Fatalf("rejoin: synced %v err %v", synced, err)
	}
	row = rowOf(subs[0].Id)
	if row.StatusDirty || row.Excluded || row.WantStatus != models.SupplyKeyStatusOn {
		t.Fatalf("after rejoin: dirty %v excluded %v want %d", row.StatusDirty, row.Excluded, row.WantStatus)
	}
	if ks := keyStatusOf(1); ks != models.SupplyKeyStatusOn {
		t.Fatalf("key 1 status = %d, want 1（接回点亮回卷启用）", ks)
	}
	f.mu.Lock()
	setKeys, sets = f.setKeys, f.sets
	f.mu.Unlock()
	if setKeys != 2 || sets != 2 {
		t.Fatalf("site calls = setKeys %d sets %d, want 2/2（接回重写 + 渠道拨回启用）", setKeys, sets)
	}

	// 站点停用：同步下发让路（synced=false 带原因），意图保留——重新启用
	// 站点后对账轮续推收口；意图行还亮着，密钥状态不被异步回卷误伤
	resetSiteGuard()
	db.Model(&models.Site{}).Where("id = ?", 1).Update("enabled", false)
	synced, note, err := s.AdminSetChannelStatus(ctx, subs[2].Id, true)
	if err != nil || synced || !strings.Contains(note, "站点已停用") {
		t.Fatalf("site-down sync = synced %v note %q err %v", synced, note, err)
	}
	if row := rowOf(subs[2].Id); !row.StatusDirty || row.WantStatus != models.SupplyKeyStatusOn {
		t.Fatalf("site-down row = dirty %v want %d, want dirty/1", row.StatusDirty, row.WantStatus)
	}
	if ks := keyStatusOf(3); ks != models.SupplyKeyStatusOn {
		t.Fatalf("key 3 status = %d, want 1（意图行还亮着，异步未达不误伤回卷）", ks)
	}
	db.Model(&models.Site{}).Where("id = ?", 1).Update("enabled", true)
	resetSiteGuard()
	clock := int64(1_800_000_000)
	push := &KeyPush{Service: logSvc(db), nowf: func() int64 { return clock }}
	push.ReconcileUpdates(ctx)
	if row := rowOf(subs[2].Id); row.StatusDirty || row.CachedStatus != models.SupplyKeyStatusOn {
		t.Fatalf("after async retry: dirty %v cached %d, want clean/1", row.StatusDirty, row.CachedStatus)
	}

	// 拒绝面：未建成（pending）、站点侧已删、不存在
	if _, err := s.Create(ctx, 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeSingle, Key: "sk-z", RequestID: "req-cst2",
	}); err != nil {
		t.Fatalf("upload2: %v", err)
	}
	var pending models.SupplyKeyChannel
	db.Where("supply_key_id = ?", 4).First(&pending)
	if _, _, err := s.AdminSetChannelStatus(ctx, pending.Id, false); err == nil ||
		!strings.Contains(err.Error(), "尚未建成") {
		t.Fatalf("pending row: err = %v", err)
	}
	db.Model(&models.SupplyKeyChannel{}).Where("id = ?", subs[1].Id).
		Update("remote_deleted", true)
	if _, _, err := s.AdminSetChannelStatus(ctx, subs[1].Id, false); err == nil ||
		!strings.Contains(err.Error(), "已删除") {
		t.Fatalf("remote-deleted row: err = %v", err)
	}
	if _, _, err := s.AdminSetChannelStatus(ctx, 9999, false); err == nil ||
		!strings.Contains(err.Error(), "渠道不存在") {
		t.Fatalf("missing row: err = %v", err)
	}
}

// 密钥级停启的两处补全：在途行（pending/pushing）也落 want_status（不然
// 回卷口径被未标记的在途行骗到）；启用把 failed 行一并拨回 pending（开关
// =「恢复服务」，失败行也是熄灯）。外加状态回读轮的定时收敛：全行熄灯
// 的密钥收成停用（「渠道都报错 → 密钥状态也该改」的落点），只有待推行的
// 新密钥不算熄灯。
func TestKeyStatusRollupAndRevive(t *testing.T) {
	f := newFakeChannelSite(t)
	db := lifecycleDB(t)
	typeCode(t, db, "anthropic", 14)
	seedModelList(t, db, "anthropic", "claude-opus-4-5")
	enabledSiteWithRule(t, db, f.URL, "vip", 1, nil)

	s := keySvcOf(db)
	ctx := context.Background()
	// 三把密钥三行：key 1 行转 failed（都报错）；key 2 行保持 pending
	// （在途）；key 3 行建成
	if _, err := s.Create(ctx, 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeBatch,
		Key: "sk-a\nsk-b\nsk-c", RequestID: "req-rv",
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}
	markCreated(t, db)
	db.Model(&models.SupplyKeyChannel{}).Where("supply_key_id = ?", 3).
		Update("newapi_channel_id", 101)
	db.Model(&models.SupplyKeyChannel{}).Where("supply_key_id = ?", 1).
		Updates(map[string]interface{}{"state": models.SupplyKeyChannelFailed, "last_error": "站点拒绝"})

	// 停用 key 2（行还在 pending）：在途行也落 want=2
	if _, _, err := s.AdminSetStatus(ctx, 2, false); err != nil {
		t.Fatalf("disable key 2: %v", err)
	}
	var row models.SupplyKeyChannel
	db.First(&row, "supply_key_id = ?", 2)
	if row.WantStatus != models.SupplyKeyStatusOff {
		t.Fatalf("pending row want = %d, want 2（在途行也落意图）", row.WantStatus)
	}

	// 定时收敛（回读轮末尾的停用向）：key 1 全行 failed → 停用；key 2
	// 唯一行 want=2 → 停用（在途意图就是熄灯）；key 3 建成且启用 → 不动
	(&KeyPush{Service: logSvc(db)}).rollupKeyStatuses(ctx)
	for _, tc := range []struct{ key, want int }{{1, models.SupplyKeyStatusOff}, {2, models.SupplyKeyStatusOff}, {3, models.SupplyKeyStatusOn}} {
		var k models.SupplyKey
		db.First(&k, "id = ?", tc.key)
		if k.Status != tc.want {
			t.Fatalf("key %d status = %d, want %d", tc.key, k.Status, tc.want)
		}
	}

	// 启用 key 1：failed 行拨回 pending（复活）——行内 want 回 1、attempts 清零
	if _, _, err := s.AdminSetStatus(ctx, 1, true); err != nil {
		t.Fatalf("enable key 1: %v", err)
	}
	row = models.SupplyKeyChannel{}
	db.First(&row, "supply_key_id = ?", 1)
	if row.State != models.SupplyKeyChannelPending || row.WantStatus != models.SupplyKeyStatusOn ||
		row.Attempts != 0 || row.LastError != "" {
		t.Fatalf("revived row = state %s want %d attempts %d err %q",
			row.State, row.WantStatus, row.Attempts, row.LastError)
	}
}

// 渠道消耗两口径（日志口径，与结算账单同源）：清单行带该站点渠道的请求
// 日志折美元（(站点, 渠道) 聚合——聚批渠道行上是整渠道的消耗，与同伴行
// 同值）；提交清单的汇总按站点折美元合计（日志按渠道归属，天然不按行
// 重复累计）。
func TestKeyChannelUsage(t *testing.T) {
	f := newFakeChannelSite(t)
	db := lifecycleDB(t)
	typeCode(t, db, "anthropic", 14)
	seedModelList(t, db, "anthropic", "claude-opus-4-5")
	enabledSiteWithRule(t, db, f.URL, "vip", 2, nil) // split=2：两把聚一块

	s := keySvcOf(db)
	ctx := context.Background()
	if _, err := s.Create(ctx, 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeBatch,
		Key: "sk-a\nsk-b", RequestID: "req-cu",
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}
	markCreated(t, db)
	var subs []models.SupplyKeyChannel
	db.Order("id ASC").Find(&subs)
	// 聚批共享 ch101；请求日志记在渠道 101 上（同步 worker 同款归属：
	// newapi_channel_id 记渠道号，归属快照抄渠道子表行），5000 配额 /
	// 500000 单位 = $0.01
	for i := range subs {
		db.Model(&models.SupplyKeyChannel{}).Where("id = ?", subs[i].Id).
			Update("newapi_channel_id", 101)
	}
	if err := db.Create(&models.KeyRequestLog{
		SiteId: 1, LogId: 1, CreatedAt: time.Now().Unix(),
		SupplyKeyId: subs[0].SupplyKeyId, ChannelRowId: subs[0].Id, NewapiChannelId: 101,
		OwnerUserId: 7, ModelName: "claude-opus-4-5", Quota: 5000,
	}).Error; err != nil {
		t.Fatalf("seed log: %v", err)
	}

	var chans []dto.AdminSupplyKeyChannelItem
	var count int64
	if err := s.AdminChannels(ctx, dto.AdminSupplyKeyChannelGetReq{}, &chans, &count); err != nil {
		t.Fatalf("admin channels: %v", err)
	}
	if len(chans) != 2 {
		t.Fatalf("admin channels rows = %d, want 2", len(chans))
	}
	for i := range chans {
		if chans[i].UsedUsd != 0.01 {
			t.Fatalf("row %d used usd = %v, want 0.01", i, chans[i].UsedUsd)
		}
	}

	var list []dto.AdminSupplyKeyItem
	if err := s.AdminList(ctx, dto.AdminSupplyKeyGetPageReq{}, &list, &count); err != nil {
		t.Fatalf("admin list: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("submits = %d, want 1", len(list))
	}
	if list[0].ChannelUsedUsd != 0.01 {
		t.Fatalf("submit channel used usd = %v, want 0.01（聚批去重整批只计一次）", list[0].ChannelUsedUsd)
	}
}

// 密钥级启停的多站点同步下发：一把密钥的行横跨两个站点，开关当场逐站
// 交付（每站一次守门/客户端）；某站停用时该站行退回异步（note 带原因、
// 意图保留），重新启用站点后对账轮续推收口。
func TestKeyStatusSyncPush(t *testing.T) {
	f1 := newFakeChannelSite(t)
	f2 := newFakeChannelSite(t)
	db := lifecycleDB(t)
	typeCode(t, db, "anthropic", 14)
	seedModelList(t, db, "anthropic", "claude-opus-4-5")
	enabledSiteWithRule(t, db, f1.URL, "vip", 1, nil)
	enabledSiteWithRule(t, db, f2.URL, "vip", 1, nil)

	s := keySvcOf(db)
	ctx := context.Background()
	if _, err := s.Create(ctx, 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeSingle, Key: "sk-a", RequestID: "req-sp",
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}
	markCreated(t, db)
	var subs []models.SupplyKeyChannel
	db.Order("site_id ASC").Find(&subs)
	if len(subs) != 2 {
		t.Fatalf("rows = %d, want 2（两个站点各一行）", len(subs))
	}
	// Create 的推送刚打过两个站点（守门计数新鲜），毫秒间隔的启停会先撞
	// 同站 ≥1s 限流——拨回守门再测启停交付（与第二段的 resetSiteGuard 同
	// 一理由）
	resetSiteGuard()

	// 停用：两站当场交付（synced=true），行行清账、快照同步
	synced, note, err := s.AdminSetStatus(ctx, 1, false)
	if err != nil || !synced || note != "" {
		t.Fatalf("disable: synced %v note %q err %v", synced, note, err)
	}
	for i := range subs {
		var row models.SupplyKeyChannel
		db.First(&row, "id = ?", subs[i].Id)
		if row.StatusDirty || row.WantStatus != models.SupplyKeyStatusOff ||
			row.CachedStatus != models.SupplyKeyStatusOff {
			t.Fatalf("row %d = dirty %v want %d cached %d", i, row.StatusDirty, row.WantStatus, row.CachedStatus)
		}
	}
	f1.mu.Lock()
	n1 := f1.sets
	f1.mu.Unlock()
	f2.mu.Lock()
	n2 := f2.sets
	f2.mu.Unlock()
	if n1 != 1 || n2 != 1 {
		t.Fatalf("site SetStatus calls = %d/%d, want 1/1（两站各一次）", n1, n2)
	}

	// 某站停用时的启用：好站当场交付、停用站退回异步（synced=false 带原
	// 因），意图保留——站点恢复后对账轮续推收口。resetSiteGuard：两次拨
	// 动毫秒间隔，守门限流（同站 ≥1s）会先拦在站点停用前面
	resetSiteGuard()
	db.Model(&models.Site{}).Where("id = ?", subs[1].SiteId).Update("enabled", false)
	synced, note, err = s.AdminSetStatus(ctx, 1, true)
	if err != nil || synced || !strings.Contains(note, "站点已停用") {
		t.Fatalf("site-down enable: synced %v note %q err %v", synced, note, err)
	}
	var r1, r2 models.SupplyKeyChannel
	db.First(&r1, "id = ?", subs[0].Id)
	db.First(&r2, "id = ?", subs[1].SiteId)
	if r1.StatusDirty || r1.WantStatus != models.SupplyKeyStatusOn {
		t.Fatalf("good-site row = dirty %v want %d, want clean/1", r1.StatusDirty, r1.WantStatus)
	}
	db.First(&r2, "id = ?", subs[1].Id)
	if !r2.StatusDirty || r2.WantStatus != models.SupplyKeyStatusOn {
		t.Fatalf("down-site row = dirty %v want %d, want dirty/1（意图保留）", r2.StatusDirty, r2.WantStatus)
	}
	db.Model(&models.Site{}).Where("id = ?", subs[1].SiteId).Update("enabled", true)
	resetSiteGuard()
	clock := int64(1_800_000_000)
	(&KeyPush{Service: logSvc(db), nowf: func() int64 { return clock }}).ReconcileUpdates(ctx)
	db.First(&r2, "id = ?", subs[1].Id)
	if r2.StatusDirty || r2.CachedStatus != models.SupplyKeyStatusOn {
		t.Fatalf("after retry: dirty %v cached %d, want clean/1", r2.StatusDirty, r2.CachedStatus)
	}
}

// 清脏 CAS（高并发意图不丢）：对账轮下发在途时行上落了新意图——旧值
// 的清理不许清掉新意图的脏标，下一轮按新值续推。
func TestStatusDirtyCASKeepsNewerIntent(t *testing.T) {
	f := newFakeChannelSite(t)
	db := lifecycleDB(t)
	typeCode(t, db, "anthropic", 14)
	seedModelList(t, db, "anthropic", "claude-opus-4-5")
	enabledSiteWithRule(t, db, f.URL, "vip", 1, nil)

	s := keySvcOf(db)
	ctx := context.Background()
	if _, err := s.Create(ctx, 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeSingle, Key: "sk-a", RequestID: "req-cas",
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}
	markCreated(t, db)

	// 模拟在途竞态：worker 已把行读进内存（want=1，准备下发启用），此刻
	// 管理端开关把库内意图改成停用
	var row models.SupplyKeyChannel
	db.First(&row, "id = ?", 1)
	db.Model(&models.SupplyKeyChannel{}).Where("id = ?", 1).
		Updates(map[string]interface{}{"want_status": 2, "status_dirty": true, "update_next_at": 1, "update_lease_token": "stale-claim"})
	row.UpdateLeaseToken = "stale-claim"
	var keyRow models.SupplyKey
	db.First(&keyRow, "id = ?", 1)
	box, err := runtime.MasterBox()
	if err != nil {
		t.Fatalf("box: %v", err)
	}
	var site models.Site
	db.First(&site, "id = ?", 1)
	resetSiteGuard()
	client, err := SiteClient(db, box, site)
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	// 行的内存副本 want=1（stale），下发的是 1——站点收到的也是 1
	(&KeyPush{Service: logSvc(db)}).reconcileRow(ctx, client, site.Id, row,
		map[int]models.SupplyKey{keyRow.Id: keyRow}, box, 1_800_000_000, "stale-claim")

	var after models.SupplyKeyChannel
	db.First(&after, "id = ?", 1)
	if !after.StatusDirty || after.WantStatus != models.SupplyKeyStatusOff {
		t.Fatalf("after stale delivery: dirty %v want %d, want dirty/2（新意图保脏不丢）", after.StatusDirty, after.WantStatus)
	}
	if after.CachedStatus == models.SiteChannelStatusEnabled {
		t.Fatal("stale delivery must not record cached status over newer intent")
	}
	// 下一轮按新意图续推：停用真正落站点、清账
	resetSiteGuard()
	(&KeyPush{Service: logSvc(db), nowf: func() int64 { return 1_800_000_100 }}).ReconcileUpdates(ctx)
	db.First(&after, "id = ?", 1)
	if after.StatusDirty || after.WantStatus != models.SupplyKeyStatusOff ||
		after.CachedStatus != models.SupplyKeyStatusOff {
		t.Fatalf("after retry: dirty %v want %d cached %d, want clean/2/2", after.StatusDirty, after.WantStatus, after.CachedStatus)
	}
}

// 换钥：本地重封（解得回新钥），聚批渠道的整批行都打换钥标记——下发时
// 整串重写；对账轮 SetKey 到站点后清标记。
func TestKeyLifecycleChangeKey(t *testing.T) {
	f := newFakeChannelSite(t)
	db := lifecycleDB(t)
	typeCode(t, db, "anthropic", 14)
	seedModelList(t, db, "anthropic", "claude-opus-4-5")
	enabledSiteWithRule(t, db, f.URL, "vip", 2, nil) // split=2：3 把聚 2 块

	if _, err := keySvcOf(db).Create(context.Background(), 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeBatch,
		Key: "sk-a\nsk-b\nsk-c", RequestID: "req-ck",
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}
	markCreated(t, db)
	// 渠道归属：块一（ch101）= sk-a + sk-b；块二（ch102）= sk-c ——按块标
	// 站点渠道 id（markCreated 的逐行编号不适用聚批）
	var subs []models.SupplyKeyChannel
	db.Order("id ASC").Find(&subs)
	chIds := []int{101, 101, 102}
	for i := range subs {
		if err := db.Model(&models.SupplyKeyChannel{}).Where("id = ?", subs[i].Id).
			Update("newapi_channel_id", chIds[i]).Error; err != nil {
			t.Fatalf("set channel id: %v", err)
		}
	}

	if err := keySvcOf(db).ChangeKey(context.Background(), 7, 1, "sk-NEW"); err != nil {
		t.Fatalf("change key: %v", err)
	}
	var keyRow models.SupplyKey
	db.First(&keyRow, "id = ?", 1)
	if keyRow.KeyUpdatedAt == 0 {
		t.Fatal("key_updated_at not stamped")
	}
	box, err := runtime.MasterBox()
	if err != nil {
		t.Fatalf("box: %v", err)
	}
	plain, err := box.Open("supply_key", keyRow.KeySealed)
	if err != nil || string(plain) != "sk-NEW" {
		t.Fatalf("reseal roundtrip = %q err %v", plain, err)
	}

	// 脏标记：ch101 的两行（含同伴 sk-b 的行）都脏；ch102 不脏
	subs = nil
	db.Order("id ASC").Find(&subs)
	if !subs[0].KeysDirty || !subs[1].KeysDirty || subs[2].KeysDirty {
		t.Fatalf("dirty flags = %v/%v/%v, want true/true/false", subs[0].KeysDirty, subs[1].KeysDirty, subs[2].KeysDirty)
	}

	// 对账轮下发：SetKey 只推脏的 ch101（整串 = 新钥 + 同伴钥）
	resetSiteGuard()
	push := &KeyPush{Service: logSvc(db), nowf: func() int64 { return 1_800_000_000 }}
	push.ReconcileUpdates(context.Background())
	f.mu.Lock()
	n := f.setKeys
	f.mu.Unlock()
	if n != 1 {
		t.Fatalf("site SetKey calls = %d, want 1（只推 ch101）", n)
	}
	subs = nil
	db.Order("id ASC").Find(&subs)
	for i := 0; i < 2; i++ {
		if subs[i].KeysDirty {
			t.Fatalf("row %d still dirty", i)
		}
	}
}

// 撤下：建成行待删（对账轮 DeleteChannel → removed），未建成行直接废弃。
func TestKeyLifecycleOffline(t *testing.T) {
	f := newFakeChannelSite(t)
	db := lifecycleDB(t)
	typeCode(t, db, "anthropic", 14)
	seedModelList(t, db, "anthropic", "claude-opus-4-5")
	enabledSiteWithRule(t, db, f.URL, "vip", 1, nil)

	if _, err := keySvcOf(db).Create(context.Background(), 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeBatch,
		Key: "sk-a\nsk-b", RequestID: "req-off",
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}
	markCreated(t, db)

	// 撤下 key 1：它的建成行待删（对账轮 DeleteChannel → removed）；同伴
	// key 2 的行不受牵连
	if err := keySvcOf(db).Offline(context.Background(), 7, 1); err != nil {
		t.Fatalf("offline: %v", err)
	}
	var subs []models.SupplyKeyChannel
	db.Order("id ASC").Find(&subs)
	if !subs[0].WantDelete || subs[1].WantDelete {
		t.Fatalf("want_delete = %v/%v, want true/false", subs[0].WantDelete, subs[1].WantDelete)
	}

	resetSiteGuard()
	push := &KeyPush{Service: logSvc(db), nowf: func() int64 { return 1_800_000_000 }}
	push.ReconcileUpdates(context.Background())
	f.mu.Lock()
	n := f.deletes
	f.mu.Unlock()
	if n != 1 {
		t.Fatalf("site DeleteChannel calls = %d, want 1", n)
	}
	subs = nil
	db.Order("id ASC").Find(&subs)
	if subs[0].State != models.SupplyKeyChannelRemoved || !subs[0].Abandoned {
		t.Fatalf("row 0 = %s abandoned %v, want removed/true", subs[0].State, subs[0].Abandoned)
	}

	// 日志归属不丢：removed 行仍在归属映射里（数据不丢失）
	owned := map[int]bool{}
	var all []models.SupplyKeyChannel
	db.Find(&all)
	for i := range all {
		if all[i].NewapiChannelId != nil {
			owned[*all[i].NewapiChannelId] = true
		}
	}
	if len(owned) != 2 {
		t.Fatalf("removed rows lost from ownership: %v", owned)
	}
}

// 状态回读：站点侧现状落快照（自动禁用点名、站点侧删除标记）。
func TestKeyStateReconcile(t *testing.T) {
	f := newFakeChannelSite(t)
	db := lifecycleDB(t)
	typeCode(t, db, "anthropic", 14)
	seedModelList(t, db, "anthropic", "claude-opus-4-5")
	enabledSiteWithRule(t, db, f.URL, "vip", 1, nil)

	if _, err := keySvcOf(db).Create(context.Background(), 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeBatch,
		Key: "sk-a\nsk-b", RequestID: "req-state",
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}
	markCreated(t, db)

	// 站点现状：101 被自动禁用（3），102 干脆不在清单里（总数小 = 完整翻
	// 完 → 站点侧已删除）
	f.mu.Lock()
	f.channels = []channelRowShape{
		{ID: 101, Name: "n1", Status: models.SiteChannelStatusAuto, UsedQuota: 12345},
	}
	f.mu.Unlock()

	resetSiteGuard()
	push := &KeyPush{Service: logSvc(db), nowf: func() int64 { return 1_800_000_000 }}
	push.ReconcileStates(context.Background())

	var subs []models.SupplyKeyChannel
	db.Order("id ASC").Find(&subs)
	if subs[0].CachedStatus != models.SiteChannelStatusAuto || subs[0].RemoteDeleted {
		t.Fatalf("row 0 cached=%d deleted=%v, want auto/false", subs[0].CachedStatus, subs[0].RemoteDeleted)
	}
	if subs[0].CachedUsedQuota != 12345 {
		t.Fatalf("row 0 quota = %d, want 12345", subs[0].CachedUsedQuota)
	}
	if !subs[1].RemoteDeleted || subs[1].CachedStatus != 0 {
		t.Fatalf("row 1 deleted=%v cached=%d, want true/0", subs[1].RemoteDeleted, subs[1].CachedStatus)
	}
}

// 渠道测试：建成行可测（跑站点真实模型调用），失败是结果不是错误。
func TestKeyTestRow(t *testing.T) {
	f := newFakeChannelSite(t)
	db := lifecycleDB(t)
	typeCode(t, db, "anthropic", 14)
	seedModelList(t, db, "anthropic", "claude-opus-4-5")
	enabledSiteWithRule(t, db, f.URL, "vip", 1, nil)

	if _, err := keySvcOf(db).Create(context.Background(), 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeSingle, Key: "sk-a", RequestID: "req-test",
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}
	markCreated(t, db)

	var sub models.SupplyKeyChannel
	db.First(&sub, "id = ?", 1)
	ok, msg, _, err := keySvcOf(db).TestRow(context.Background(), 7, sub.Id, "claude-opus-4-5")
	if err != nil || !ok || msg != "测试通过" {
		t.Fatalf("test row = ok %v msg %q err %v", ok, msg, err)
	}
	// 指定模型透传站点（模型测试弹窗逐模型调用）
	if f.testModel != "claude-opus-4-5" {
		t.Fatalf("test model = %q, want claude-opus-4-5", f.testModel)
	}
	// 空 model = 站点自选，不带 model 查询参数
	if _, _, _, err := keySvcOf(db).TestRow(context.Background(), 7, sub.Id, ""); err != nil {
		t.Fatalf("test row default model: %v", err)
	}
	if f.testModel != "" {
		t.Fatalf("default test model = %q, want empty", f.testModel)
	}
	// 未建成的行不可测
	if _, err := keySvcOf(db).Create(context.Background(), 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeSingle, Key: "sk-z", RequestID: "req-test2",
	}); err != nil {
		t.Fatalf("upload2: %v", err)
	}
	var pending models.SupplyKeyChannel
	db.Where("supply_key_id = ?", 2).First(&pending)
	if _, _, _, err := keySvcOf(db).TestRow(context.Background(), 7, pending.Id, ""); err == nil ||
		!strings.Contains(err.Error(), "尚未建成") {
		t.Fatalf("pending row test: err = %v", err)
	}
}

// 单写者租约：一个持有者，第二个实例被拒；TTL 过后易主。
func TestWorkerLease(t *testing.T) {
	db := keysDB(t)
	if err := db.AutoMigrate(&syncinfra.WorkerLease{}); err != nil {
		t.Fatalf("migrate lease: %v", err)
	}
	const NOW = int64(1_800_000_000)
	a := syncinfra.NewLease(db, "a", syncinfra.LeaseSlotPush)
	b := syncinfra.NewLease(db, "b", syncinfra.LeaseSlotPush)
	if !a.Acquire(NOW) {
		t.Fatal("first acquire must win")
	}
	if b.Acquire(NOW) {
		t.Fatal("second acquire must lose")
	}
	if b.Acquire(NOW + 1) {
		t.Fatal("within TTL the second must still lose")
	}
	// TTL 过后易主
	if !b.Acquire(NOW + int64(syncinfra.LeaseTTL/time.Second) + 1) {
		t.Fatal("after TTL the second must take over")
	}
	if a.Acquire(NOW + int64(syncinfra.LeaseTTL/time.Second) + 2) {
		t.Fatal("original holder must stay out after takeover")
	}
	// 同秒续租（MySQL 变更行数的回归线）：轮首拿到租约后，轮内的站点级
	// 续租在同一秒再调——写的是同值（held_until/holder 都没变），MySQL 的
	// RowsAffected 恒报 0，曾把「续租成功」误读成「租约易主」，让日志同步
	// 舰队每轮在第一个站点前整轮让路。续租必须仍报 true。
	if !b.Renew(NOW + int64(syncinfra.LeaseTTL/time.Second) + 1) {
		t.Fatal("same-second renewal must keep the lease")
	}
	if err := db.Migrator().DropTable(&syncinfra.WorkerLease{}); err != nil {
		t.Fatalf("drop lease table: %v", err)
	}
	if b.Renew(NOW + int64(syncinfra.LeaseTTL/time.Second) + 2) {
		t.Fatal("database error must fail closed instead of trusting cached ownership")
	}
}

// 站点守门：连续失败跳闸，开放期内拒绝；成功复位。
func TestSiteGuardTrip(t *testing.T) {
	resetSiteGuard()
	now := time.Unix(1_800_000_000, 0)
	for i := 0; i < 5; i++ {
		AllowSite(9, now.Add(time.Duration(i)*time.Minute))
		ReportSite(9, false, now.Add(time.Duration(i)*time.Minute))
	}
	// 连续 5 败即跳闸：开放窗口（30s）内拒绝，窗口过后放行
	for i := 0; i < 5; i++ {
		AllowSite(9, now.Add(time.Duration(i)*time.Minute))
		ReportSite(9, false, now.Add(time.Duration(i)*time.Minute))
	}
	last := now.Add(4 * time.Minute) // 最后一次失败的时刻
	if AllowSite(9, last.Add(10*time.Second)) {
		t.Fatal("tripped site must refuse within the open window")
	}
	// 开放期过后放行，成功复位
	if !AllowSite(9, now.Add(40*time.Minute)) {
		t.Fatal("after open window the site must be allowed")
	}
	ReportSite(9, true, now.Add(40*time.Minute))
	AllowSite(9, now.Add(41*time.Minute))
	ReportSite(9, false, now.Add(41*time.Minute))
	AllowSite(9, now.Add(42*time.Minute))
	ReportSite(9, false, now.Add(42*time.Minute))
	AllowSite(9, now.Add(43*time.Minute))
	ReportSite(9, false, now.Add(43*time.Minute))
	AllowSite(9, now.Add(44*time.Minute))
	ReportSite(9, false, now.Add(44*time.Minute))
	// 只 4 连败（复位后重新计）：不跳闸
	resetSiteGuard()
	for i := 0; i < 4; i++ {
		AllowSite(10, now.Add(time.Duration(i)*time.Minute))
		ReportSite(10, false, now.Add(time.Duration(i)*time.Minute))
	}
	if !AllowSite(10, now.Add(10*time.Minute)) {
		t.Fatal("below trip threshold must still allow")
	}
}

// 配置重推：建成行打配置脏标记；终态 failed 的行拨回 pending（补推）。
func TestKeyRepushConfig(t *testing.T) {
	f := newFakeChannelSite(t)
	db := lifecycleDB(t)
	typeCode(t, db, "anthropic", 14)
	seedModelList(t, db, "anthropic", "claude-opus-4-5")
	enabledSiteWithRule(t, db, f.URL, "vip", 1, nil)

	if _, err := keySvcOf(db).Create(context.Background(), 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeBatch,
		Key: "sk-a\nsk-b", RequestID: "req-rp",
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}
	markCreated(t, db)
	// 把 key 1 的行打成终态 failed（推送耗尽的样子）
	var subs []models.SupplyKeyChannel
	db.Order("id ASC").Find(&subs)
	if err := db.Model(&models.SupplyKeyChannel{}).Where("id = ?", subs[0].Id).
		Update("state", models.SupplyKeyChannelFailed).Error; err != nil {
		t.Fatalf("fail row: %v", err)
	}

	if err := keySvcOf(db).RepushConfig(context.Background(), 7, 1); err != nil {
		t.Fatalf("repush: %v", err)
	}
	subs = nil
	db.Order("id ASC").Find(&subs)
	if subs[0].State != models.SupplyKeyChannelPending || subs[0].Attempts != 0 || subs[0].LastError != "" {
		t.Fatalf("failed row = %s attempts %d err %q, want pending/0/empty", subs[0].State, subs[0].Attempts, subs[0].LastError)
	}
	// key 2 的建成行：配置重推打脏标记
	if err := keySvcOf(db).RepushConfig(context.Background(), 7, 2); err != nil {
		t.Fatalf("repush key2: %v", err)
	}
	subs = nil
	db.Order("id ASC").Find(&subs)
	if !subs[1].ConfigDirty {
		t.Fatalf("created row config_dirty = false")
	}
}

// 对账下发的业务拒绝（HTTP 200 + success=false）不是「站点已删除」：脏标
// 记保留退避，权限/校验修复后自动续推；remote_deleted 只由状态回读轮的
// 完整清单说了算。（旧判定把 4xx 也当已删，换钥撞权限时意图被静默丢弃。）
func TestKeyLifecycleRefusalKeepsIntent(t *testing.T) {
	f := newFakeChannelSite(t)
	f.refusePut = true
	db := lifecycleDB(t)
	typeCode(t, db, "anthropic", 14)
	seedModelList(t, db, "anthropic", "claude-opus-4-5")
	enabledSiteWithRule(t, db, f.URL, "vip", 1, nil)

	if _, err := keySvcOf(db).Create(context.Background(), 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeBatch,
		Key: "sk-a\nsk-b", RequestID: "req-refuse",
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}
	markCreated(t, db)
	if err := keySvcOf(db).ChangeKey(context.Background(), 7, 1, "sk-NEW"); err != nil {
		t.Fatalf("change key: %v", err)
	}

	resetSiteGuard()
	push := &KeyPush{Service: logSvc(db), nowf: func() int64 { return 1_800_000_000 }}
	push.ReconcileUpdates(context.Background())

	var subs []models.SupplyKeyChannel
	db.Order("id ASC").Find(&subs)
	if !subs[0].KeysDirty || subs[0].RemoteDeleted {
		t.Fatalf("row 0 dirty=%v remote_deleted=%v, want intent kept / not deleted",
			subs[0].KeysDirty, subs[0].RemoteDeleted)
	}
	if subs[0].UpdateNextAt == 0 {
		t.Fatal("row 0 update_next_at = 0, want deferred")
	}
	if subs[1].KeysDirty || subs[1].RemoteDeleted {
		t.Fatalf("sibling row dragged in: dirty=%v deleted=%v", subs[1].KeysDirty, subs[1].RemoteDeleted)
	}
}

// 状态回读确认渠道已被站点删除时，挂待撤的行就地收口 removed（渠道已不
// 在，撤下无对象可下发）；同伴行保持 created + remote_deleted 点名。
func TestReconcileStatesClosesWithdrawnOnDeleted(t *testing.T) {
	f := newFakeChannelSite(t)
	db := lifecycleDB(t)
	typeCode(t, db, "anthropic", 14)
	seedModelList(t, db, "anthropic", "claude-opus-4-5")
	enabledSiteWithRule(t, db, f.URL, "vip", 1, nil)

	if _, err := keySvcOf(db).Create(context.Background(), 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeBatch,
		Key: "sk-a\nsk-b", RequestID: "req-gone",
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}
	markCreated(t, db)
	if err := keySvcOf(db).Offline(context.Background(), 7, 1); err != nil {
		t.Fatalf("offline: %v", err)
	}

	// 站点清单为空且完整翻完 = 渠道被站点删了
	resetSiteGuard()
	push := &KeyPush{Service: logSvc(db), nowf: func() int64 { return 1_800_000_000 }}
	push.ReconcileStates(context.Background())

	var subs []models.SupplyKeyChannel
	db.Order("id ASC").Find(&subs)
	if subs[0].State != models.SupplyKeyChannelRemoved || !subs[0].Abandoned || subs[0].WantDelete {
		t.Fatalf("withdrawn row = %s abandoned %v want_delete %v, want removed/true/false",
			subs[0].State, subs[0].Abandoned, subs[0].WantDelete)
	}
	if subs[1].State != models.SupplyKeyChannelCreated || !subs[1].RemoteDeleted || subs[1].CachedStatus != 0 {
		t.Fatalf("sibling row = %s remote_deleted %v cached %d, want created/true/0",
			subs[1].State, subs[1].RemoteDeleted, subs[1].CachedStatus)
	}
}

// 后台「密钥管理」：全归属清单（提交人随行 + 过滤）与跨归属运维——可见
// 域在路由层，服务面无过滤；工作台各人仍只见自己。
func TestAdminKeysListAcrossOwners(t *testing.T) {
	f := newFakeChannelSite(t)
	db := lifecycleDB(t)
	typeCode(t, db, "anthropic", 14)
	seedModelList(t, db, "anthropic", "claude-opus-4-5")
	enabledSiteWithRule(t, db, f.URL, "vip", 1, nil)
	for _, u := range []adminmodels.SysUser{
		{UserId: 21, Username: "alpha"}, {UserId: 22, Username: "beta"}, {UserId: 23, Username: "gamma"},
	} {
		if err := db.Create(&u).Error; err != nil {
			t.Fatalf("seed user: %v", err)
		}
	}
	s := keySvcOf(db)
	for i, req := range []dto.SupplyKeyCreateReq{
		{ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeSingle, Key: "sk-1", RequestID: "req-a21", Label: "alpha 批"},
		{ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeSingle, Key: "sk-2", RequestID: "req-a22", Label: "beta 批"},
		{ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeSingle, Key: "sk-3", RequestID: "req-a23", Label: "gamma 批"},
	} {
		if _, err := s.Create(context.Background(), 21+i, req); err != nil {
			t.Fatalf("submit %d: %v", i, err)
		}
	}

	// 工作台：各人只见自己
	list := make([]dto.SupplyKeyItem, 0)
	var count int64
	if err := s.List(context.Background(), 21, dto.SupplyKeyGetPageReq{}, &list, &count); err != nil {
		t.Fatalf("list 21: %v", err)
	}
	if count != 1 {
		t.Fatalf("owner 21 count = %d, want 1", count)
	}

	// 后台：三家全见，归属人用户名随行
	admin := make([]dto.AdminSupplyKeyItem, 0)
	if err := s.AdminList(context.Background(), dto.AdminSupplyKeyGetPageReq{}, &admin, &count); err != nil {
		t.Fatalf("admin list: %v", err)
	}
	if count != 3 || len(admin) != 3 {
		t.Fatalf("admin count=%d len=%d, want 3/3", count, len(admin))
	}
	names := map[string]string{}
	for _, it := range admin {
		names[it.SubmitId] = it.OwnerName
	}
	if names["req-a21"] != "alpha" || names["req-a22"] != "beta" || names["req-a23"] != "gamma" {
		t.Fatalf("owner names = %v, want alpha/beta/gamma", names)
	}

	// 过滤：提交人用户名模糊
	admin = admin[:0]
	if err := s.AdminList(context.Background(), dto.AdminSupplyKeyGetPageReq{Owner: "bet"}, &admin, &count); err != nil {
		t.Fatalf("owner filter: %v", err)
	}
	if count != 1 || len(admin) != 1 || admin[0].SubmitId != "req-a22" {
		t.Fatalf("owner filter = %d rows, want only req-a22", count)
	}

	// 后台运维：跨归属停用与渠道明细
	if _, _, err := s.AdminSetStatus(context.Background(), 1, false); err != nil {
		t.Fatalf("admin disable: %v", err)
	}
	var keyRow models.SupplyKey
	db.First(&keyRow, "id = ?", 1)
	if keyRow.Status != models.SupplyKeyStatusOff {
		t.Fatalf("admin status = %d, want off", keyRow.Status)
	}
	chs := make([]dto.SupplyKeyChannelItem, 0)
	if err := s.AdminKeyChannels(context.Background(), dto.SupplyKeyChannelGetReq{SubmitId: "req-a21"}, &chs, &count); err != nil {
		t.Fatalf("admin channels: %v", err)
	}
	if count != 1 || len(chs) != 1 {
		t.Fatalf("admin channels = %d/%d, want 1/1", count, len(chs))
	}
}

// 聚批渠道的逐钥摘除素材：split=2，三把钥两块（ch101=sk-a+sk-b，ch102=sk-c）。
func excludeFixture(t *testing.T, db *gorm.DB) {
	t.Helper()
	markCreated(t, db)
	// 按块标站点渠道 id（markCreated 的逐行编号不适用聚批）
	subs := loadSubs(t, db)
	chIds := []int{101, 101, 102}
	for i := range subs {
		if err := db.Model(&models.SupplyKeyChannel{}).Where("id = ?", subs[i].Id).
			Update("newapi_channel_id", chIds[i]).Error; err != nil {
			t.Fatalf("set channel id: %v", err)
		}
	}
}

// 逐钥摘除：停用聚批渠道里的一把钥 = 摘出钥串（SetKey 重写不含本钥），
// 渠道不被停用（SetStatus 计数为零），同伴密钥的行不受牵连。
func TestKeyStatusExcludeWithSiblings(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	typeCode(t, db, "anthropic", 14)
	seedModelList(t, db, "anthropic", "claude-opus-4-5")
	enabledSiteWithRule(t, db, f.URL, "vip", 2, nil)
	if _, err := keySvcOf(db).Create(context.Background(), 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeBatch,
		Key: "sk-a\nsk-b\nsk-c", RequestID: "req-ex",
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}
	excludeFixture(t, db)

	if _, _, err := keySvcOf(db).SetStatus(context.Background(), 7, 1, false); err != nil {
		t.Fatalf("disable key 1: %v", err)
	}
	subs := loadSubs(t, db)
	if !subs[0].Excluded || !subs[0].StatusDirty || subs[0].WantStatus != models.SupplyKeyStatusOff {
		t.Fatalf("row 0 excluded=%v dirty=%v want=%d, want true/true/2",
			subs[0].Excluded, subs[0].StatusDirty, subs[0].WantStatus)
	}
	if subs[1].Excluded || subs[1].StatusDirty {
		t.Fatalf("sibling row dragged in: excluded=%v dirty=%v", subs[1].Excluded, subs[1].StatusDirty)
	}

	resetSiteGuard()
	push := &KeyPush{Service: logSvc(db), nowf: func() int64 { return 1_800_000_000 }}
	push.ReconcileUpdates(context.Background())

	puts := f.snapshotPuts()
	if len(puts) != 1 || puts[0].Key != "sk-b" {
		t.Fatalf("puts = %+v, want one rewrite with sk-b only（摘出 sk-a）", puts)
	}
	f.mu.Lock()
	sets := f.sets
	f.mu.Unlock()
	if sets != 0 {
		t.Fatalf("site SetStatus calls = %d, want 0（渠道不被停用）", sets)
	}
	subs = loadSubs(t, db)
	if subs[0].StatusDirty || !subs[0].Excluded {
		t.Fatalf("row 0 dirty=%v excluded=%v, want clean/still-excluded", subs[0].StatusDirty, subs[0].Excluded)
	}
}

// 接回：启用已摘出的钥 = 钥串重写带回本钥，摘除标清掉，渠道拨回启用。
func TestKeyStatusRejoinAfterExclude(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	typeCode(t, db, "anthropic", 14)
	seedModelList(t, db, "anthropic", "claude-opus-4-5")
	enabledSiteWithRule(t, db, f.URL, "vip", 2, nil)
	if _, err := keySvcOf(db).Create(context.Background(), 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeBatch,
		Key: "sk-a\nsk-b\nsk-c", RequestID: "req-rejoin",
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}
	excludeFixture(t, db)
	svc := keySvcOf(db)
	if _, _, err := svc.SetStatus(context.Background(), 7, 1, false); err != nil {
		t.Fatalf("disable: %v", err)
	}
	resetSiteGuard()
	push := &KeyPush{Service: logSvc(db), nowf: func() int64 { return 1_800_000_000 }}
	push.ReconcileUpdates(context.Background())

	// 意图：启用不翻摘除标（判别面留给对账轮——翻早了失败重试会走错分支）
	if _, _, err := svc.SetStatus(context.Background(), 7, 1, true); err != nil {
		t.Fatalf("enable: %v", err)
	}
	subs := loadSubs(t, db)
	if !subs[0].Excluded || !subs[0].StatusDirty || subs[0].WantStatus != models.SupplyKeyStatusOn {
		t.Fatalf("row 0 excluded=%v dirty=%v want=%d, want true/true/1",
			subs[0].Excluded, subs[0].StatusDirty, subs[0].WantStatus)
	}

	resetSiteGuard()
	push.ReconcileUpdates(context.Background())
	puts := f.snapshotPuts()
	if len(puts) != 2 || puts[1].Key != "sk-a\nsk-b" {
		t.Fatalf("puts last key = %q, want second rewrite carrying sk-a back", puts[len(puts)-1].Key)
	}
	f.mu.Lock()
	sets := f.sets
	f.mu.Unlock()
	if sets != 1 {
		t.Fatalf("site SetStatus calls = %d, want 1（接回后拨回启用）", sets)
	}
	subs = loadSubs(t, db)
	if subs[0].Excluded || subs[0].StatusDirty {
		t.Fatalf("row 0 excluded=%v dirty=%v, want rejoined/clean", subs[0].Excluded, subs[0].StatusDirty)
	}
}

// 换钥不碰已摘出的行：脏标记不落摘除行，重写钥串也不带它。
func TestChangeKeySkipsExcludedRows(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	typeCode(t, db, "anthropic", 14)
	seedModelList(t, db, "anthropic", "claude-opus-4-5")
	enabledSiteWithRule(t, db, f.URL, "vip", 2, nil)
	if _, err := keySvcOf(db).Create(context.Background(), 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeBatch,
		Key: "sk-a\nsk-b\nsk-c", RequestID: "req-ck-ex",
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}
	excludeFixture(t, db)
	svc := keySvcOf(db)
	if _, _, err := svc.SetStatus(context.Background(), 7, 1, false); err != nil {
		t.Fatalf("disable: %v", err)
	}
	resetSiteGuard()
	push := &KeyPush{Service: logSvc(db), nowf: func() int64 { return 1_800_000_000 }}
	push.ReconcileUpdates(context.Background())

	if err := svc.ChangeKey(context.Background(), 7, 2, "sk-b2"); err != nil {
		t.Fatalf("change key: %v", err)
	}
	subs := loadSubs(t, db)
	if subs[0].KeysDirty {
		t.Fatal("excluded row must not be dirtied by a sibling key change")
	}
	if !subs[1].KeysDirty {
		t.Fatal("changed key's row must be dirty")
	}

	resetSiteGuard()
	push.ReconcileUpdates(context.Background())
	puts := f.snapshotPuts()
	if len(puts) != 2 || puts[1].Key != "sk-b2" {
		t.Fatalf("puts last key = %q, want rewrite with sk-b2 only（摘除的 sk-a 不上站）", puts[len(puts)-1].Key)
	}
}

// 启用建成行已全部撤下的密钥：行拨回 pending 重走建渠道——开关的含义是
// 「恢复服务」。
func TestEnableAfterRemovalRepends(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	typeCode(t, db, "anthropic", 14)
	seedModelList(t, db, "anthropic", "claude-opus-4-5")
	siteId := enabledSiteWithRule(t, db, f.URL, "vip", 1, nil)
	if _, err := keySvcOf(db).Create(context.Background(), 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeBatch,
		Key: "sk-a\nsk-b\nsk-c", RequestID: "req-reup",
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}
	markCreated(t, db)
	svc := keySvcOf(db)
	if err := svc.Offline(context.Background(), 7, 1); err != nil {
		t.Fatalf("offline: %v", err)
	}
	resetSiteGuard()
	push := &KeyPush{Service: logSvc(db), nowf: func() int64 { return 1_800_000_000 }}
	push.ReconcileUpdates(context.Background())
	subs := loadSubs(t, db)
	if subs[0].State != models.SupplyKeyChannelRemoved {
		t.Fatalf("offline row = %s, want removed", subs[0].State)
	}

	if _, _, err := svc.SetStatus(context.Background(), 7, 1, true); err != nil {
		t.Fatalf("enable: %v", err)
	}
	subs = loadSubs(t, db)
	if subs[0].State != models.SupplyKeyChannelPending || subs[0].Abandoned || subs[0].NewapiChannelId != nil {
		t.Fatalf("re-enabled row = %s abandoned %v id %v, want pending/false/nil",
			subs[0].State, subs[0].Abandoned, subs[0].NewapiChannelId)
	}

	resetSiteGuard()
	keyPushSvc(db).ProcessGroup(context.Background(), siteId, subs[0].RuleId)
	creates, _ := f.snapshot()
	if len(creates) != 1 || creates[0].Channel.Key != "sk-a" {
		t.Fatalf("creates = %d, want one rebuild with sk-a", len(creates))
	}
	subs = loadSubs(t, db)
	if subs[0].State != models.SupplyKeyChannelCreated || subs[0].NewapiChannelId == nil {
		t.Fatalf("re-created row = %s id %v, want created/non-nil", subs[0].State, subs[0].NewapiChannelId)
	}
}

// 全链路兜底：摘出后撤下最后一个在串里的钥 = 整渠道删除（同伴摘除行一并
// 收口）；再启用同伴 = 行拨回 pending 重建渠道。
func TestExcludeThenOfflineLastActiveRebuilds(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	typeCode(t, db, "anthropic", 14)
	seedModelList(t, db, "anthropic", "claude-opus-4-5")
	siteId := enabledSiteWithRule(t, db, f.URL, "vip", 2, nil)
	if _, err := keySvcOf(db).Create(context.Background(), 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeBatch,
		Key: "sk-a\nsk-b", RequestID: "req-corner",
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}
	excludeFixture(t, db)
	svc := keySvcOf(db)
	// sk-b 摘出：ch101 里只剩 sk-a
	if _, _, err := svc.SetStatus(context.Background(), 7, 2, false); err != nil {
		t.Fatalf("disable key 2: %v", err)
	}
	resetSiteGuard()
	push := &KeyPush{Service: logSvc(db), nowf: func() int64 { return 1_800_000_000 }}
	push.ReconcileUpdates(context.Background())

	// 撤下 sk-a：未摘同伴为零 = 整渠道删除，两行一起收口
	if err := svc.Offline(context.Background(), 7, 1); err != nil {
		t.Fatalf("offline key 1: %v", err)
	}
	resetSiteGuard()
	push.ReconcileUpdates(context.Background())
	f.mu.Lock()
	deletes := f.deletes
	f.mu.Unlock()
	if deletes != 1 {
		t.Fatalf("site DeleteChannel calls = %d, want 1（最后在串的钥撤下走整删）", deletes)
	}
	subs := loadSubs(t, db)
	if subs[0].State != models.SupplyKeyChannelRemoved || subs[1].State != models.SupplyKeyChannelRemoved {
		t.Fatalf("rows = %s/%s, want removed/removed（含摘除行）", subs[0].State, subs[1].State)
	}

	// 启用 sk-b：行拨回 pending 重建
	if _, _, err := svc.SetStatus(context.Background(), 7, 2, true); err != nil {
		t.Fatalf("enable key 2: %v", err)
	}
	resetSiteGuard()
	keyPushSvc(db).ProcessGroup(context.Background(), siteId, subs[0].RuleId)
	creates, _ := f.snapshot()
	if len(creates) != 1 || creates[0].Channel.Key != "sk-b" {
		t.Fatalf("creates = %d, want rebuild with sk-b", len(creates))
	}
}

// 后台渠道管理：全局渠道清单——跨 owner 可见、每行指回提交（label/提交
// 人随行），state/siteId/channelType/label 过滤与分页。
func TestAdminChannelsList(t *testing.T) {
	f := newFakeChannelSite(t)
	db := lifecycleDB(t)
	typeCode(t, db, "anthropic", 14)
	seedModelList(t, db, "anthropic", "claude-opus-4-5")
	siteId := enabledSiteWithRule(t, db, f.URL, "vip", 1, nil)
	for _, u := range []adminmodels.SysUser{{UserId: 21, Username: "alpha"}, {UserId: 22, Username: "beta"}} {
		if err := db.Create(&u).Error; err != nil {
			t.Fatalf("seed user: %v", err)
		}
	}
	s := keySvcOf(db)
	if _, err := s.Create(context.Background(), 21, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeBatch, Key: "sk-a\nsk-b", RequestID: "req-c21", Label: "alpha batch",
	}); err != nil {
		t.Fatalf("submit 21: %v", err)
	}
	if _, err := s.Create(context.Background(), 22, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeSingle, Key: "sk-c", RequestID: "req-c22", Label: "beta batch",
	}); err != nil {
		t.Fatalf("submit 22: %v", err)
	}
	markCreated(t, db)
	// 第三行（req-c22 的）拨 removed：state 过滤的素材
	var last models.SupplyKeyChannel
	if err := db.Order("id DESC").First(&last).Error; err != nil {
		t.Fatalf("load last row: %v", err)
	}
	if err := db.Model(&models.SupplyKeyChannel{}).Where("id = ?", last.Id).
		Update("state", models.SupplyKeyChannelRemoved).Error; err != nil {
		t.Fatalf("flip removed: %v", err)
	}

	// 全局清单：3 行全见（跨 owner），ownerName/label/submitId 随行，新行在前
	list := make([]dto.AdminSupplyKeyChannelItem, 0)
	var count int64
	if err := s.AdminChannels(context.Background(), dto.AdminSupplyKeyChannelGetReq{}, &list, &count); err != nil {
		t.Fatalf("admin channels: %v", err)
	}
	if count != 3 || len(list) != 3 {
		t.Fatalf("channels = %d/%d, want 3/3", count, len(list))
	}
	if list[0].Id != last.Id || list[0].State != models.SupplyKeyChannelRemoved {
		t.Fatalf("first row = %+v, want newest (id %d) first", list[0], last.Id)
	}
	bySubmit := map[string]dto.AdminSupplyKeyChannelItem{}
	for _, it := range list {
		bySubmit[it.SubmitId] = it
	}
	if it := bySubmit["req-c21"]; !strings.HasPrefix(it.Label, "alpha batch") || it.OwnerName != "alpha" || it.SiteId != siteId || it.SiteName == "" {
		t.Fatalf("req-c21 row = %+v", it)
	}
	if it := bySubmit["req-c22"]; !strings.HasPrefix(it.Label, "beta batch") || it.OwnerName != "beta" {
		t.Fatalf("req-c22 row = %+v", it)
	}

	// state 过滤
	req := dto.AdminSupplyKeyChannelGetReq{State: models.SupplyKeyChannelCreated}
	if err := s.AdminChannels(context.Background(), req, &list, &count); err != nil {
		t.Fatalf("state filter: %v", err)
	}
	if count != 2 || len(list) != 2 {
		t.Fatalf("created filter = %d/%d, want 2/2", count, len(list))
	}
	req.State = models.SupplyKeyChannelRemoved
	if err := s.AdminChannels(context.Background(), req, &list, &count); err != nil {
		t.Fatalf("removed filter: %v", err)
	}
	if count != 1 || list[0].SubmitId != "req-c22" {
		t.Fatalf("removed filter = %d rows, want only req-c22", count)
	}

	// siteId 过滤：本站全见，陌生站为空
	req = dto.AdminSupplyKeyChannelGetReq{SiteId: siteId}
	if err := s.AdminChannels(context.Background(), req, &list, &count); err != nil {
		t.Fatalf("site filter: %v", err)
	}
	if count != 3 {
		t.Fatalf("site filter = %d, want 3", count)
	}
	req.SiteId = 999
	if err := s.AdminChannels(context.Background(), req, &list, &count); err != nil {
		t.Fatalf("strange site filter: %v", err)
	}
	if count != 0 || len(list) != 0 {
		t.Fatalf("strange site filter = %d/%d, want 0/0", count, len(list))
	}

	// channelType 过滤：本类全见，陌生类为空
	req = dto.AdminSupplyKeyChannelGetReq{ChannelType: "anthropic"}
	if err := s.AdminChannels(context.Background(), req, &list, &count); err != nil {
		t.Fatalf("type filter: %v", err)
	}
	if count != 3 {
		t.Fatalf("type filter = %d, want 3", count)
	}
	req.ChannelType = "glm-4"
	if err := s.AdminChannels(context.Background(), req, &list, &count); err != nil {
		t.Fatalf("strange type filter: %v", err)
	}
	if count != 0 {
		t.Fatalf("strange type filter = %d, want 0", count)
	}

	// label 模糊过滤
	req = dto.AdminSupplyKeyChannelGetReq{Label: "beta"}
	if err := s.AdminChannels(context.Background(), req, &list, &count); err != nil {
		t.Fatalf("label filter: %v", err)
	}
	if count != 1 || list[0].SubmitId != "req-c22" {
		t.Fatalf("label filter = %d rows, want only req-c22", count)
	}

	// 渠道名/供应商模糊过滤：渠道名按推送名找回，供应商按用户名圈定归属
	if err := db.Model(&models.SupplyKeyChannel{}).Where("id = ?", last.Id).
		Update("channel_name", "auto-findme-n9").Error; err != nil {
		t.Fatalf("rename channel: %v", err)
	}
	req = dto.AdminSupplyKeyChannelGetReq{ChannelName: "findme"}
	if err := s.AdminChannels(context.Background(), req, &list, &count); err != nil {
		t.Fatalf("channelName filter: %v", err)
	}
	if count != 1 || list[0].SubmitId != "req-c22" {
		t.Fatalf("channelName filter = %d rows, want only req-c22", count)
	}
	req = dto.AdminSupplyKeyChannelGetReq{Owner: "alpha"}
	if err := s.AdminChannels(context.Background(), req, &list, &count); err != nil {
		t.Fatalf("owner filter: %v", err)
	}
	if count != 2 {
		t.Fatalf("owner filter = %d, want alpha's 2 rows", count)
	}
	req = dto.AdminSupplyKeyChannelGetReq{Owner: "nobody"}
	if err := s.AdminChannels(context.Background(), req, &list, &count); err != nil {
		t.Fatalf("strange owner filter: %v", err)
	}
	if count != 0 {
		t.Fatalf("strange owner filter = %d, want 0", count)
	}

	// 时间范围（渠道行 updated_at）：窗口外查空，覆盖窗口回全量
	now := time.Now()
	req = dto.AdminSupplyKeyChannelGetReq{Start: now.Add(-time.Hour).Unix(), End: now.Add(-time.Minute).Unix()}
	if err := s.AdminChannels(context.Background(), req, &list, &count); err != nil {
		t.Fatalf("stale window: %v", err)
	}
	if count != 0 {
		t.Fatalf("stale window = %d, want 0", count)
	}
	req = dto.AdminSupplyKeyChannelGetReq{Start: now.Add(-time.Hour).Unix()}
	if err := s.AdminChannels(context.Background(), req, &list, &count); err != nil {
		t.Fatalf("wide window: %v", err)
	}
	if count != 3 {
		t.Fatalf("wide window = %d, want 3", count)
	}

	// 分页：每页 2 行第二页只剩 1 行，count 不变
	req = dto.AdminSupplyKeyChannelGetReq{}
	req.PageIndex = 2
	req.PageSize = 2
	if err := s.AdminChannels(context.Background(), req, &list, &count); err != nil {
		t.Fatalf("page 2: %v", err)
	}
	if count != 3 || len(list) != 1 {
		t.Fatalf("page 2 = %d/%d, want 3/1", count, len(list))
	}
}

// 清单可见域：默认只查自己的提交（家族必须显式 family=true 才放开——工
// 作台「密钥管理」页 self-only，子供应商管理弹窗才走家族）；ownerName/
// owner 只在可见域内收窄，够不着域外的人。
func TestKeyListScope(t *testing.T) {
	f := newFakeChannelSite(t)
	db := lifecycleDB(t)
	typeCode(t, db, "anthropic", 14)
	seedModelList(t, db, "anthropic", "claude-opus-4-5")
	enabledSiteWithRule(t, db, f.URL, "vip", 1, nil)
	seedFamily(t, db)
	for id, name := range map[int]string{7: "main", 8: "child-supplier", 9: "child-outsider"} {
		if err := db.Table("sys_user").Where("user_id = ?", id).Update("username", name).Error; err != nil {
			t.Fatal(err)
		}
	}
	s := keySvcOf(db)
	ctx := context.Background()
	for _, id := range []int{7, 8, 9} {
		if _, err := s.Create(ctx, id, dto.SupplyKeyCreateReq{ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeSingle, Key: "sk-test", RequestID: fmt.Sprintf("scope-%d", id)}); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		caller int
		family bool
		owner  int
		name   string
		count  int64
	}{
		{7, false, 0, "", 1},        // 默认 self-only：供应商也只回自己
		{8, false, 0, "", 1},        // 子供应商本来就只有自己
		{7, true, 0, "", 2},         // family：自己 + 名下子供应商（8）
		{8, true, 0, "", 1},         // 子供应商的家族只有自己
		{7, true, 0, "child", 1},    // ownerName 家族内模糊：只命中 8
		{7, true, 0, "outsider", 0}, // 9 不在 7 的家族里，名字再像也不回
		{7, true, 0, "missing", 0},  // 无命中
		{7, false, 0, "child", 0},   // self-only 下用户名过滤够不着别人
		{7, true, 8, "", 1},         // owner id 家族内精确：只回 8 的
		{7, true, 9, "", 0},         // owner id 在家族外：0
	} {
		var list []dto.SupplyKeyItem
		var count int64
		if err := s.List(ctx, tc.caller, dto.SupplyKeyGetPageReq{Family: tc.family, Owner: tc.owner, OwnerName: tc.name}, &list, &count); err != nil {
			t.Fatal(err)
		}
		if count != tc.count {
			t.Fatalf("caller=%d family=%v owner=%d name=%q count=%d want=%d", tc.caller, tc.family, tc.owner, tc.name, count, tc.count)
		}
	}
}

// 撤下→再启用的假复活防线（全量审计 2026-12-11 P0）：聚批渠道里部分撤下
// 的一把钥，行转 removed 时批次名原样保留；再启用后行拨回 pending——若沿
// 用旧推送名，pushChunk 的按名找回会命中仍存活的旧批次渠道（钥串在部分
// 撤下时已把本钥剔除），把行直接标成 created：页面全绿、本钥零服务。复
// 活必须换新推送名独立建渠道。
func TestReviveAfterPartialWithdrawRebuildsUnderFreshName(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	typeCode(t, db, "anthropic", 14)
	seedModelList(t, db, "anthropic", "claude-opus-4-5")
	siteId := enabledSiteWithRule(t, db, f.URL, "vip", 3, nil)
	if _, err := keySvcOf(db).Create(context.Background(), 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeBatch,
		Key: "sk-a\nsk-b\nsk-c", RequestID: "req-revive",
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}
	// 3 把钥一块聚批：一条 multi 渠道装下全部三钥
	resetSiteGuard()
	keyPushSvc(db).ProcessGroup(context.Background(), siteId, loadSubs(t, db)[0].RuleId)
	creates, _ := f.snapshot()
	if len(creates) != 1 || creates[0].Channel.Key != "sk-a\nsk-b\nsk-c" {
		t.Fatalf("initial create = %+v, want one batch channel with all three keys", creates)
	}
	oldName := creates[0].Channel.Name
	oldId := 101 // fake 的首个渠道 id（nextID 从 100 自增）
	subs := loadSubs(t, db)
	for _, s := range subs {
		if s.State != models.SupplyKeyChannelCreated || s.PushBatchName != oldName || *s.NewapiChannelId != oldId {
			t.Fatalf("batch row = state %s batch %q id %v, want created/%q/%d", s.State, s.PushBatchName, *s.NewapiChannelId, oldName, oldId)
		}
	}
	// 旧渠道按名可找回（部分撤下后渠道与同伴仍活着——假复活的前提）
	f.mu.Lock()
	f.search = []listedChannelShape{{ID: oldId, Name: oldName}}
	f.mu.Unlock()

	// 部分撤下 sk-a：同伴 sk-b/sk-c 保留，渠道整串重写不含本钥
	svc := keySvcOf(db)
	if err := svc.Offline(context.Background(), 7, 1); err != nil {
		t.Fatalf("offline key 1: %v", err)
	}
	resetSiteGuard()
	push := &KeyPush{Service: logSvc(db), nowf: func() int64 { return 1_800_000_000 }}
	push.ReconcileUpdates(context.Background())
	puts := f.snapshotPuts()
	if len(puts) == 0 || puts[len(puts)-1].Key != "sk-b\nsk-c" {
		t.Fatalf("partial withdraw rewrite = %+v, want key string without sk-a", puts)
	}
	subs = loadSubs(t, db)
	if subs[0].State != models.SupplyKeyChannelRemoved {
		t.Fatalf("withdrawn row state = %s, want removed", subs[0].State)
	}

	// 再启用：行拨回 pending，且换新推送名、清批次名、清旧渠道 id
	if _, _, err := svc.SetStatus(context.Background(), 7, 1, true); err != nil {
		t.Fatalf("enable: %v", err)
	}
	subs = loadSubs(t, db)
	revived := subs[0]
	if revived.State != models.SupplyKeyChannelPending || revived.NewapiChannelId != nil {
		t.Fatalf("revived row = state %s id %v, want pending/nil", revived.State, revived.NewapiChannelId)
	}
	if revived.PushBatchName != "" {
		t.Fatalf("revived row keeps old batch name %q（假复活的门之一）", revived.PushBatchName)
	}
	if revived.ChannelName == oldName {
		t.Fatalf("revived row keeps old channel name %q（假复活的门之二：fresh 路径会重新冻结成批次名）", oldName)
	}

	// 重推：按名找回只能命中自己的新名（找不不到旧渠道），独立建渠道装回本钥
	resetSiteGuard()
	keyPushSvc(db).ProcessGroup(context.Background(), siteId, revived.RuleId)
	creates, _ = f.snapshot()
	if len(creates) != 2 {
		t.Fatalf("creates after revive = %d, want 2（旧批次渠道之外独立重建；旧名找回不得吞掉重建）", len(creates))
	}
	rebuilt := creates[1]
	if rebuilt.Mode != "single" || rebuilt.Channel.Key != "sk-a" || rebuilt.Channel.Name == oldName {
		t.Fatalf("rebuilt channel = mode %s key %q name %q, want single/sk-a/new name", rebuilt.Mode, rebuilt.Channel.Key, rebuilt.Channel.Name)
	}
	subs = loadSubs(t, db)
	if subs[0].State != models.SupplyKeyChannelCreated || subs[0].PushBatchName != rebuilt.Channel.Name ||
		*subs[0].NewapiChannelId == oldId {
		t.Fatalf("revived row after re-push = %+v, want created under fresh name/id", subs[0])
	}
}

// Offline 收口不变量：撤下后不存在「还在待建/在途且没挂着待撤标记」的行
// ——六种起态（pending 无批次/pending 带批次/pushing 无批次/pushing 带批
// 次/created/failed）全部被两条 UPDATE 覆盖。两条 UPDATE 的顺序是正确性
// 的一部分（先收口再打标：认领夹在两条之间时，先收口让 CAS 落空、后收
// 口则两不沾边——见 offlineKeyCore 注释），这里把终态性质钉死，谁改谓词
// 或顺序改出逃逸窗口当场红。
func TestOfflineLeavesNoUnmarkedLiveRows(t *testing.T) {
	db := keysDB(t)
	if err := db.Create(&models.SupplyKey{
		Model: commonmodels.Model{Id: 1}, OwnerUserId: 7, ChannelType: "anthropic", Label: "l", SubmitId: "req-off-inv",
	}).Error; err != nil {
		t.Fatalf("seed key: %v", err)
	}
	chanId := 900
	states := []struct {
		state string
		batch string
	}{
		{models.SupplyKeyChannelPending, ""},
		{models.SupplyKeyChannelPending, "b-x"},
		{models.SupplyKeyChannelPushing, ""},
		{models.SupplyKeyChannelPushing, "b-x"},
		{models.SupplyKeyChannelCreated, "b-x"},
		{models.SupplyKeyChannelFailed, ""},
	}
	for i, s := range states {
		row := models.SupplyKeyChannel{
			Model: commonmodels.Model{Id: i + 1}, SupplyKeyId: 1, SiteId: 1, RuleId: 1,
			State: s.state, PushBatchName: s.batch, ChannelName: "n-" + s.state,
		}
		if s.state == models.SupplyKeyChannelCreated {
			id := chanId + i
			row.NewapiChannelId = &id
		}
		if err := db.Create(&row).Error; err != nil {
			t.Fatalf("seed row %d: %v", i, err)
		}
	}

	if err := keySvcOf(db).offlineKeyCore(context.Background(), 1); err != nil {
		t.Fatalf("offline: %v", err)
	}
	// 不变量：没有任何行处于「pending/pushing 且未挂待撤标记且未废弃」
	var escaped int64
	if err := db.Model(&models.SupplyKeyChannel{}).
		Where("supply_key_id = ? AND state IN ? AND want_delete = ? AND abandoned = false", 1,
			[]string{models.SupplyKeyChannelPending, models.SupplyKeyChannelPushing}, false).
		Count(&escaped).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if escaped != 0 {
		t.Fatalf("escaped live rows = %d, want 0（撤下后不许有无标记的待建/在途行）", escaped)
	}
	// 逐态断言终局：pending 无批次 → removed；带批次 → want_delete；
	// pushing 两种 → want_delete；created → want_delete；failed → 废弃
	var rows []models.SupplyKeyChannel
	db.Where("supply_key_id = ?", 1).Order("id ASC").Find(&rows)
	byId := map[int]models.SupplyKeyChannel{}
	for _, r := range rows {
		byId[r.Id] = r
	}
	if r := byId[1]; r.State != models.SupplyKeyChannelRemoved || !r.Abandoned {
		t.Fatalf("pending-no-batch row = %s/%v, want removed/abandoned", r.State, r.Abandoned)
	}
	for _, id := range []int{2, 3, 4, 5} {
		if r := byId[id]; !r.WantDelete {
			t.Fatalf("row %d want_delete = false, want true（打标覆盖）", id)
		}
	}
	if r := byId[6]; !r.Abandoned {
		t.Fatalf("failed row abandoned = false, want true")
	}
}
