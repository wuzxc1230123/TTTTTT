package channels

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/connection"
)

// 站点禁用（accept_new = false）的联动闸门：「站点禁用 → 模板不可选/不可用
// /不再推送」。选择面走 DisabledPoolIDs + FilterTemplatesTakingNew（Types
// 的数据源收窄），推送面走 pushablePool（推送前运行时复核），重试走
// RetryPlacement 的 ErrPoolNoNew。测试直接打 sqlite 内存库与 Fake 站点集。

var gateDBRun atomic.Int64

func gateDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), gateDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Pool{}, &models.Channel{}, &models.ChannelPlacement{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// DisabledPoolIDs + FilterTemplatesTakingNew：禁用站点的模板从选择面整体退场
// （Types 的级联随之收窄），启用站点的模板原样保留；空禁用集原样返回。
func TestDisabledPoolIDsFiltersTemplates(t *testing.T) {
	db := gateDB(t)
	for _, p := range []models.Pool{
		{Name: "open", BaseUrl: "https://open.example", AcceptNew: true},
		{Name: "closed", BaseUrl: "https://closed.example", AcceptNew: false},
	} {
		if err := db.Create(&p).Error; err != nil {
			t.Fatalf("seed pool %s: %v", p.Name, err)
		}
	}
	var closed models.Pool
	if err := db.First(&closed, "name = ?", "closed").Error; err != nil {
		t.Fatalf("load closed pool: %v", err)
	}
	var open models.Pool
	if err := db.First(&open, "name = ?", "open").Error; err != nil {
		t.Fatalf("load open pool: %v", err)
	}

	disabled, err := DisabledPoolIDs(context.Background(), db)
	if err != nil {
		t.Fatalf("DisabledPoolIDs: %v", err)
	}
	if len(disabled) != 1 {
		t.Fatalf("应只有 1 个禁用站点, 得 %v", disabled)
	}
	if _, ok := disabled[int64(closed.Id)]; !ok {
		t.Fatalf("禁用集合应含站点 %d, 得 %v", closed.Id, disabled)
	}

	ts := []Template{{ID: 10, PoolID: int64(open.Id)}, {ID: 11, PoolID: int64(closed.Id)}}
	got := FilterTemplatesTakingNew(ts, disabled)
	if len(got) != 1 || got[0].ID != 10 {
		t.Fatalf("禁用站点的模板应被过滤, 得 %+v", got)
	}
	if got := FilterTemplatesTakingNew(ts, nil); len(got) != 2 {
		t.Fatalf("空禁用集应原样返回, 得 %+v", got)
	}
}

// pushablePool：推送前复核——健康站点放行；已禁/失联/缺失分别给出与定型
// 阶段同款的拒绝文案。
func TestPushablePool(t *testing.T) {
	healthy := &connection.Pool{ID: 1, AcceptNew: true}
	disabled := &connection.Pool{ID: 2}
	down := &connection.Pool{ID: 3, Reason: "ping refused"}
	pools := connection.Fixed(healthy, disabled, down)

	if p, msg := pushablePool(pools, 1); msg != "" || p != healthy {
		t.Fatalf("健康站点应放行: %v, %q", p, msg)
	}
	if _, msg := pushablePool(pools, 2); msg != poolNoNewMsg {
		t.Fatalf("已禁站点应拒 %q, 得 %q", poolNoNewMsg, msg)
	}
	if _, msg := pushablePool(pools, 3); msg != poolDownMsg {
		t.Fatalf("失联站点应拒 %q, 得 %q", poolDownMsg, msg)
	}
	if _, msg := pushablePool(pools, 9); msg != poolDownMsg {
		t.Fatalf("缺失站点应按失联拒, 得 %q", msg)
	}
}

// RetryPlacement：disabled 站点的失败投放拒绝重试（ClaimJob 永不认领的
// pending 死端，当场给原因），投放行原样；启用站点照常重试。
func TestRetryPlacementPoolGate(t *testing.T) {
	db := gateDB(t)
	ctx := context.Background()
	// 复用同一个 *gorm.DB 根实例时，上个 finisher 的条件会串进下条语句
	//（gorm 语句污染）——NewDB 会话才是真正的干净语句起点。
	sdb := func() *gorm.DB { return db.Session(&gorm.Session{NewDB: true}) }
	for _, p := range []models.Pool{
		{Name: "closed", BaseUrl: "https://closed.example", AcceptNew: false},
		{Name: "open", BaseUrl: "https://open.example", AcceptNew: true},
	} {
		if err := sdb().Create(&p).Error; err != nil {
			t.Fatalf("seed pool %s: %v", p.Name, err)
		}
	}
	var closed, open models.Pool
	if err := sdb().First(&closed, "name = ?", "closed").Error; err != nil {
		t.Fatalf("load closed: %v", err)
	}
	if err := sdb().First(&open, "name = ?", "open").Error; err != nil {
		t.Fatalf("load open: %v", err)
	}
	seed := func(channelID int, poolID int64) {
		t.Helper()
		if err := sdb().Create(&models.Channel{Id: channelID, OwnerUserId: 1}).Error; err != nil {
			t.Fatalf("seed channel %d: %v", channelID, err)
		}
		pl := models.ChannelPlacement{ChannelId: channelID, PoolId: poolID, State: "failed",
			Attempts: 2, LastError: "boom", NextAttemptAt: time.Now().Unix()}
		if err := sdb().Create(&pl).Error; err != nil {
			t.Fatalf("seed placement %d: %v", channelID, err)
		}
	}

	seed(70, int64(closed.Id))
	if err := RetryPlacement(ctx, sdb(), 70, int64(closed.Id)); !errors.Is(err, ErrPoolNoNew) {
		t.Fatalf("disabled 站点重试应 ErrPoolNoNew, 得 %v", err)
	}
	var pl models.ChannelPlacement
	if err := sdb().First(&pl, "channel_id = ?", 70).Error; err != nil {
		t.Fatalf("load placement 70: %v", err)
	}
	if pl.State != "failed" {
		t.Fatalf("被拒的重试不得改动投放行, state = %s", pl.State)
	}

	seed(71, int64(open.Id))
	if err := RetryPlacement(ctx, sdb(), 71, int64(open.Id)); err != nil {
		t.Fatalf("enabled 站点重试应放行: %v", err)
	}
	// 复用的 dest 结构体带着上一次读到的联合主键——gorm 会把它并进查询条件
	//（channel_id=70 AND pool_id=1 混进 71 的查询）。清零再读。
	pl = models.ChannelPlacement{}
	if err := sdb().First(&pl, "channel_id = ?", 71).Error; err != nil {
		t.Fatalf("load placement 71: %v", err)
	}
	if pl.State != "pending" || pl.Attempts != 0 || pl.LastError != "" {
		t.Fatalf("重试应复位投放行, 得 %+v", pl)
	}
}

// EnabledTemplates：模板禁用 = 只退出「新增匹配」的选择面（上号/上传表单）。
// 存量渠道的测试/修改/结算/同步不经过模板的 enabled 位（Service.Test 与
// TestDirect 只走渠道冻结的 spec + 站点投放，EffectiveRates 用全量清单），
// 照常工作——这里钉匹配侧的闸：停用模板不再命中。
func TestEnabledTemplatesExcludesDisabled(t *testing.T) {
	db := gateDB(t)
	if err := db.AutoMigrate(&models.Template{}); err != nil {
		t.Fatalf("migrate template: %v", err)
	}
	fresh := func() *gorm.DB { return db.Session(&gorm.Session{NewDB: true}) }
	tpls := []models.Template{
		{Name: "on-tpl", ChannelType: 1, Models: "gpt-4o", Enabled: true},
		{Name: "off-tpl", ChannelType: 1, Models: "gpt-4o", Enabled: false},
		{Name: "other-type", ChannelType: 3, Models: "claude", Enabled: true},
	}
	for i := range tpls {
		if err := fresh().Create(&tpls[i]).Error; err != nil {
			t.Fatalf("seed template %s: %v", tpls[i].Name, err)
		}
	}
	got, err := EnabledTemplates(context.Background(), fresh(), 1)
	if err != nil {
		t.Fatalf("EnabledTemplates: %v", err)
	}
	if len(got) != 1 || got[0].Name != "on-tpl" {
		t.Fatalf("类型 1 应只剩启用模板, 得 %+v", got)
	}
	// 编辑路径（SetKey 等）用全量清单：停用模板仍在——存量渠道按它校验模型范围。
	all, err := ListTemplates(context.Background(), fresh(), false)
	if err != nil {
		t.Fatalf("ListTemplates(false): %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("全量清单应含停用模板, 得 %d 条", len(all))
	}
}
