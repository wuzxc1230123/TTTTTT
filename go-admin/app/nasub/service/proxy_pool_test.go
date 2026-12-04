package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/dto"
)

// 代理池：批量入库的解析/校验/去重（批内 + 库内）、删除、列表过滤。
// 心跳探测（状态翻转）在 worker/proxy_pool_test.go。

var proxyPoolDBRun int

func proxyPoolDB(t *testing.T) *gorm.DB {
	t.Helper()
	proxyPoolDBRun++
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:proxypool-%s-%d?mode=memory&cache=shared", t.Name(), proxyPoolDBRun)), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	// Channel/ChannelPlacement 给删除迁移用例（Remove 把引用渠道迁到可用
	// 替补，会改 spec、标 config_dirty、写审计）。
	if err := db.AutoMigrate(&models.ProxyPoolItem{}, &models.AuditLog{}, &models.Channel{}, &models.ChannelPlacement{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func proxyPoolSvc(db *gorm.DB) *ProxyPool {
	return &ProxyPool{Service: service.Service{Orm: db}}
}

func TestProxyPoolCreateAndDedup(t *testing.T) {
	db := proxyPoolDB(t)
	s := proxyPoolSvc(db)
	ctx := context.Background()

	// 一批五条：四条合法（socks5 带凭据/备注、socks5h、http、https——协议
	// 与 newapi.WithProxy 同规则），一条与首条同 host:port（协议不同也算
	// 重复——去重键是端点不是协议/账号）
	res, err := s.Create(ctx, dto.ProxyPoolAddReq{Items: []dto.ProxyPoolAddItem{
		{Label: " 香港 01 ", Url: "socks5://u:p@1.2.3.4:1080"},
		{Url: "socks5h://5.6.7.8:1080"},
		{Url: "http://5.6.7.8:8080"},
		{Url: "https://6.6.6.6:3128"},
		{Url: "http://other@1.2.3.4:1080"},
	}}, 7, "ops")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if res.Added != 4 || len(res.Skipped) != 1 {
		t.Fatalf("result = added %d, skipped %v; want 4/1", res.Added, res.Skipped)
	}
	if len(res.Skipped) == 1 && res.Skipped[0].Reason != "本批重复" {
		t.Fatalf("skipped = %v, want 批内重复（同端点跨协议）", res.Skipped)
	}

	var rows []models.ProxyPoolItem
	if err := db.Order("id").Find(&rows).Error; err != nil || len(rows) != 4 {
		t.Fatalf("rows = %v, %v; want 4", rows, err)
	}
	a, b, c, d := rows[0], rows[1], rows[2], rows[3]
	if a.Label != "香港 01" || a.Scheme != "socks5" || a.Host != "1.2.3.4:1080" ||
		a.Username != "u" || a.Password != "p" || a.CreateBy != 7 {
		t.Fatalf("row a = %+v, want trimmed label, parsed scheme/host/credentials", a)
	}
	if b.Scheme != "socks5h" || b.Host != "5.6.7.8:1080" || b.Username != "" || b.Password != "" {
		t.Fatalf("row b = %+v, want socks5h no-auth", b)
	}
	if c.Scheme != "http" || c.Host != "5.6.7.8:8080" || d.Scheme != "https" || d.Host != "6.6.6.6:3128" {
		t.Fatalf("rows c/d = %+v / %+v, want http 与 https 各一条", c, d)
	}
	// URL() 拼回（审计回显/探测拨号同一实现）
	if a.URL() != "socks5://u:p@1.2.3.4:1080" || b.URL() != "socks5h://5.6.7.8:1080" ||
		c.URL() != "http://5.6.7.8:8080" || d.URL() != "https://6.6.6.6:3128" {
		t.Fatalf("URL() = %q / %q / %q / %q", a.URL(), b.URL(), c.URL(), d.URL())
	}
	// 心跳字段初值：未检测
	if a.Status != 0 || a.LastCheckAt != 0 || a.FailCount != 0 {
		t.Fatalf("fresh row = %+v, want status 0 / unchecked", a)
	}

	// 再入库：一条已在池中（同端点跨协议也命中）、一条新端点（落库）
	res, err = s.Create(ctx, dto.ProxyPoolAddReq{Items: []dto.ProxyPoolAddItem{
		{Label: "again", Url: "http://x@1.2.3.4:1080"},
		{Url: "socks5://9.9.9.9:1080"},
	}}, 7, "ops")
	if err != nil {
		t.Fatalf("second create: %v", err)
	}
	if res.Added != 1 || len(res.Skipped) != 1 || res.Skipped[0].Reason != "已在池中" {
		t.Fatalf("second result = %+v, want 1 added + 1 已在池中", res)
	}

	// 校验面：空批 / 全非法 → ValidationError（不落库）
	if _, err := s.Create(ctx, dto.ProxyPoolAddReq{}, 7, "ops"); err == nil {
		t.Fatal("empty items: want error")
	}
	if _, err := s.Create(ctx, dto.ProxyPoolAddReq{Items: []dto.ProxyPoolAddItem{
		{Url: "socks5://"},
		{Url: "ftp://1.2.3.4:21"},
	}}, 7, "ops"); err == nil {
		t.Fatal("all-invalid: want error")
	} else {
		var ve ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("all-invalid: want ValidationError, got %T", err)
		}
	}
	var n int64
	db.Model(&models.ProxyPoolItem{}).Count(&n)
	if n != 5 {
		t.Fatalf("count = %d, want 5 (4 + 1)", n)
	}
}

func TestProxyPoolRemove(t *testing.T) {
	db := proxyPoolDB(t)
	s := proxyPoolSvc(db)
	ctx := context.Background()
	if _, err := s.Create(ctx, dto.ProxyPoolAddReq{Items: []dto.ProxyPoolAddItem{{Url: "socks5://1.2.3.4:1080"}}}, 7, "ops"); err != nil {
		t.Fatalf("create: %v", err)
	}
	var row models.ProxyPoolItem
	if err := db.First(&row).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	res, err := s.Remove(ctx, dto.ProxyPoolIdReq{Id: row.Id}, 7, "ops")
	if err != nil {
		t.Fatalf("remove: %v", err)
	}
	// 池里没有可用替补（就这一条还是死行）且没有引用渠道：删除成功、
	// 迁移 / 清空数都为 0
	if res == nil || res.Migrated != 0 || res.Cleared != 0 {
		t.Fatalf("remove result = %+v, want migrated 0 and cleared 0 (no refs)", res)
	}
	var n int64
	db.Model(&models.ProxyPoolItem{}).Count(&n)
	if n != 0 {
		t.Fatalf("count after remove = %d, want 0", n)
	}
	// 不存在的行：业务错（前端 404 面），不是 500
	if _, err := s.Remove(ctx, dto.ProxyPoolIdReq{Id: row.Id + 100}, 7, "ops"); err == nil {
		t.Fatal("remove missing: want error")
	} else {
		var ve ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("remove missing: want ValidationError, got %T", err)
		}
	}
}

// TestProxyPoolRemoveMigratesRefs 删除即更换：引用被删代理的渠道当场迁到
// 池内可用替补（与心跳判死同一实现），返回迁移条数；用户自填的同 host 行
// 不碰。
func TestProxyPoolRemoveMigratesRefs(t *testing.T) {
	db := proxyPoolDB(t)
	s := proxyPoolSvc(db)
	ctx := context.Background()

	dead := models.ProxyPoolItem{Label: "dead", Scheme: "socks5", Host: "deadhost:1",
		Username: "u", Password: "p", Status: 2}
	alive := models.ProxyPoolItem{Label: "alive", Scheme: "http", Host: "alivehost:2", Status: 1}
	for _, p := range []models.ProxyPoolItem{dead, alive} {
		if err := db.Create(&p).Error; err != nil {
			t.Fatalf("seed proxy: %v", err)
		}
	}
	// sqlite + soft_delete 零值会写成 NULL：补 0 与生产行为对齐（自动条件
	// 是 deleted_at = 0），否则种子行被软删过滤看不见。
	if err := db.Exec("UPDATE nasub_proxy_pool SET deleted_at = 0").Error; err != nil {
		t.Fatalf("fix proxy deleted_at: %v", err)
	}

	// 渠道 900 引用死代理（池子来源，spec 里有完整 URL，替补是 http 协议
	// ——迁移允许跨协议换）；渠道 901 引用用户自填的同 host 行——不该被碰。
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

	var deadRow models.ProxyPoolItem
	if err := db.Where("host = ?", "deadhost:1").First(&deadRow).Error; err != nil {
		t.Fatalf("reload dead: %v", err)
	}
	res, err := s.Remove(ctx, dto.ProxyPoolIdReq{Id: deadRow.Id}, 7, "ops")
	if err != nil {
		t.Fatalf("remove: %v", err)
	}
	if res.Migrated != 1 {
		t.Fatalf("migrated = %d, want 1", res.Migrated)
	}

	readSetting := func(id int) string {
		var row models.Channel
		if err := db.First(&row, "id = ?", id).Error; err != nil {
			t.Fatalf("reload channel %d: %v", id, err)
		}
		var sp channels.Spec
		if json.Unmarshal(row.Spec, &sp) != nil {
			t.Fatalf("spec %d 非法", id)
		}
		return sp.Extra.Setting
	}
	// 渠道 900：死代理 URL 被换成可用替补（http），placement 标了 config_dirty
	if s1 := readSetting(900); !strings.Contains(s1, "alivehost:2") || strings.Contains(s1, deadURL) {
		t.Fatalf("渠道 900 应迁到可用替补, setting=%q", s1)
	}
	var pl models.ChannelPlacement
	if err := db.Where("channel_id = ?", 900).First(&pl).Error; err != nil {
		t.Fatalf("reload placement: %v", err)
	}
	if !pl.ConfigDirty {
		t.Fatalf("渠道 900 应标 config_dirty（reconcile 补推 setting）")
	}
	// 渠道 901：用户自填行不碰
	if s2 := readSetting(901); s2 != `{"proxy":"socks5://deadhost:1"}` {
		t.Fatalf("用户自填的代理行不应被改, setting=%q", s2)
	}
}

// TestProxyPoolRemoveClearsRefsWhenNoAlive 删除且池内没有可用替补：引用渠
// 道的出口代理重置为空（改为直连）——代理行已删，引用留着只会一直拨错；
// RPM 字段原样保留，用户自填的其他代理行不碰；spec 改动 + config_dirty +
// 审计（proxy.clear）与迁移同口径。
func TestProxyPoolRemoveClearsRefsWhenNoAlive(t *testing.T) {
	db := proxyPoolDB(t)
	s := proxyPoolSvc(db)
	ctx := context.Background()

	// 池里就一条死代理：没有可用替补
	dead := models.ProxyPoolItem{Label: "dead", Scheme: "socks5", Host: "deadhost:1",
		Username: "u", Password: "p", Status: 2}
	if err := db.Create(&dead).Error; err != nil {
		t.Fatalf("seed proxy: %v", err)
	}
	if err := db.Exec("UPDATE nasub_proxy_pool SET deleted_at = 0").Error; err != nil {
		t.Fatalf("fix proxy deleted_at: %v", err)
	}

	// 渠道 900：代理恰为死行完整 URL，还带 RPM 字段（清代理时要保留）；
	// 渠道 901：用户自填的其他代理——不碰。
	deadURL := dead.URL()
	ch1 := channels.Spec{Mode: "single"}
	ch1.Extra.Setting = `{"proxy":"` + deadURL + `","rpm_limit":60,"rpm_ramp_minutes":10}`
	ch1Raw, _ := json.Marshal(ch1)
	ch2 := channels.Spec{Mode: "single"}
	ch2.Extra.Setting = `{"proxy":"socks5://other:1080"}`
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

	res, err := s.Remove(ctx, dto.ProxyPoolIdReq{Id: dead.Id}, 7, "ops")
	if err != nil {
		t.Fatalf("remove: %v", err)
	}
	if res.Migrated != 0 || res.Cleared != 1 {
		t.Fatalf("remove result = %+v, want migrated 0, cleared 1", res)
	}

	// 渠道 900：代理清空、RPM 原样保留（canonical 重排，只剩 rpm 两字段）
	var row models.Channel
	if err := db.First(&row, "id = ?", 900).Error; err != nil {
		t.Fatalf("reload channel 900: %v", err)
	}
	var sp channels.Spec
	if json.Unmarshal(row.Spec, &sp) != nil {
		t.Fatal("spec 900 非法")
	}
	var st struct {
		Proxy          string `json:"proxy"`
		RpmLimit       int    `json:"rpm_limit"`
		RpmRampMinutes int    `json:"rpm_ramp_minutes"`
	}
	if json.Unmarshal([]byte(sp.Extra.Setting), &st) != nil {
		t.Fatalf("setting 900 非法: %q", sp.Extra.Setting)
	}
	if st.Proxy != "" || st.RpmLimit != 60 || st.RpmRampMinutes != 10 {
		t.Fatalf("渠道 900 代理应清空、RPM 保留, setting=%q", sp.Extra.Setting)
	}
	// placement 标了 config_dirty（reconcile 补推直连后的 setting）
	var pl models.ChannelPlacement
	if err := db.Where("channel_id = ?", 900).First(&pl).Error; err != nil {
		t.Fatalf("reload placement: %v", err)
	}
	if !pl.ConfigDirty {
		t.Fatal("渠道 900 应标 config_dirty（reconcile 补推 setting）")
	}
	// 渠道 901：用户自填行不碰
	var row2 models.Channel
	if err := db.First(&row2, "id = ?", 901).Error; err != nil {
		t.Fatalf("reload channel 901: %v", err)
	}
	var sp2 channels.Spec
	if json.Unmarshal(row2.Spec, &sp2) != nil || sp2.Extra.Setting != `{"proxy":"socks5://other:1080"}` {
		t.Fatalf("用户自填的代理行不应被改, setting=%q", sp2.Extra.Setting)
	}
	// 审计留档：proxy.clear 一条（system），被清的 URL 在明细里
	var n int64
	db.Model(&models.AuditLog{}).Where("action = ?", "proxy.clear").Count(&n)
	if n != 1 {
		t.Fatalf("proxy.clear 审计条数 = %d, want 1", n)
	}
	var al models.AuditLog
	if err := db.Where("action = ?", "proxy.clear").First(&al).Error; err != nil {
		t.Fatalf("load audit: %v", err)
	}
	if !strings.Contains(string(al.Detail), deadURL) {
		t.Fatalf("审计明细应含被清代理 URL, detail=%s", string(al.Detail))
	}
}

func TestProxyPoolListFilters(t *testing.T) {
	db := proxyPoolDB(t)
	s := proxyPoolSvc(db)
	ctx := context.Background()
	if _, err := s.Create(ctx, dto.ProxyPoolAddReq{Items: []dto.ProxyPoolAddItem{
		{Label: "香港", Url: "socks5://u:p@1.1.1.1:1080"},
		{Label: "东京", Url: "socks5h://2.2.2.2:1080"},
		{Url: "socks5://3.3.3.3:1080"},
	}}, 7, "ops"); err != nil {
		t.Fatalf("create: %v", err)
	}
	// 造心跳结果：1 可用、2 不可用、3 未检测
	db.Model(&models.ProxyPoolItem{}).Where("label = ?", "香港").Update("status", 1)
	db.Model(&models.ProxyPoolItem{}).Where("label = ?", "东京").Update("status", 2)

	list := make([]dto.ProxyPoolView, 0)
	var count int64
	// 全量：id 倒序；凭据不回显，hasAuth 只标记有无
	if err := s.List(ctx, dto.ProxyPoolGetPageReq{}, &list, &count); err != nil {
		t.Fatalf("list: %v", err)
	}
	if count != 3 || len(list) != 3 || list[0].Id < list[1].Id {
		t.Fatalf("list = %v (count %d), want 3 rows id desc", list, count)
	}
	if hk := list[2]; hk.Label != "香港" || !hk.HasAuth {
		t.Fatalf("view = %+v, want 香港 with hasAuth (credentials never echoed)", hk)
	}
	if tk := list[1]; tk.Label != "东京" || tk.HasAuth {
		t.Fatalf("view = %+v, want 东京 without auth", tk)
	}
	// label 命中备注或 host
	if err := s.List(ctx, dto.ProxyPoolGetPageReq{Label: "2.2.2"}, &list, &count); err != nil || count != 1 || list[0].Label != "东京" {
		t.Fatalf("host filter = %v/%d %v", list, count, err)
	}
	// 状态过滤：alive/dead/unknown
	if err := s.List(ctx, dto.ProxyPoolGetPageReq{Status: "alive"}, &list, &count); err != nil || count != 1 || list[0].Label != "香港" {
		t.Fatalf("alive filter = %v/%d %v", list, count, err)
	}
	if err := s.List(ctx, dto.ProxyPoolGetPageReq{Status: "dead"}, &list, &count); err != nil || count != 1 || list[0].Label != "东京" {
		t.Fatalf("dead filter = %v/%d %v", list, count, err)
	}
	if err := s.List(ctx, dto.ProxyPoolGetPageReq{Status: "unknown"}, &list, &count); err != nil || count != 1 || list[0].Label != "" {
		t.Fatalf("unknown filter = %v/%d %v", list, count, err)
	}
	// 分页
	if err := s.List(ctx, dto.ProxyPoolGetPageReq{Label: "socks5"}, &list, &count); err != nil || count != 0 {
		t.Fatalf("label as url filter = %v/%d, want 0 (label matches label/host only)", list, count)
	}
}
