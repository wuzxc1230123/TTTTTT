package worker

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
)

// 代理池心跳：一真一假两个「代理」过同一轮探测——可用路径走一个最小
// SOCKS5 CONNECT 服务转发到探测端点（204），死亡路径指一个没人的端口。
// 断言状态翻转、FailCount 累加与清零（代理恢复）、last_check_at 落库，
// 以及 HTTP >= 400 也判死（探测端点换 500 再跑一轮）。

var proxyDBRun atomic.Int64

func proxyHeartbeatDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:proxyhb-%s-%d?mode=memory&cache=shared", t.Name(), proxyDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.ProxyPoolItem{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func TestProxyHeartbeatRound(t *testing.T) {
	db := proxyHeartbeatDB(t)
	ctx := context.Background()

	// 探测端点：先回 204，第二轮换 500（HTTP >= 400 判死）
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer good.Close()
	defer bad.Close()

	socks := startSocks5(t)

	live := models.ProxyPoolItem{Label: "live", Scheme: "socks5", Host: socks, Status: 0}
	dead := models.ProxyPoolItem{Label: "dead", Scheme: "socks5", Host: "127.0.0.1:1", Status: 0, FailCount: 2}
	if err := db.Create(&live).Error; err != nil {
		t.Fatalf("seed live: %v", err)
	}
	if err := db.Create(&dead).Error; err != nil {
		t.Fatalf("seed dead: %v", err)
	}

	proxyProbeRound(ctx, db, good.URL)

	var liveRow, deadRow models.ProxyPoolItem
	if err := db.First(&liveRow, live.Id).Error; err != nil {
		t.Fatalf("reload live: %v", err)
	}
	if err := db.First(&deadRow, dead.Id).Error; err != nil {
		t.Fatalf("reload dead: %v", err)
	}
	// 可用：状态 1、失败清零、有检测时间；死亡：状态 2、FailCount 从 2 累到 3、留原因
	if liveRow.Status != 1 || liveRow.FailCount != 0 || liveRow.LastError != "" || liveRow.LastCheckAt == 0 {
		t.Fatalf("live row = %+v, want status 1 / cleared failures / checked", liveRow)
	}
	if deadRow.Status != 2 || deadRow.FailCount != 3 || deadRow.LastError == "" || deadRow.LastCheckAt == 0 {
		t.Fatalf("dead row = %+v, want status 2 / fail_count 3 / error kept", deadRow)
	}

	// 恢复语义：死代理指到活端点再跑一轮 → 清零回可用
	if err := db.Model(&models.ProxyPoolItem{}).Where("id = ?", dead.Id).
		Update("host", socks).Error; err != nil {
		t.Fatalf("revive dead host: %v", err)
	}
	proxyProbeRound(ctx, db, good.URL)
	if err := db.First(&deadRow, dead.Id).Error; err != nil {
		t.Fatalf("reload revived: %v", err)
	}
	if deadRow.Status != 1 || deadRow.FailCount != 0 || deadRow.LastError != "" {
		t.Fatalf("revived row = %+v, want status 1 / zeroed", deadRow)
	}

	// HTTP >= 400 是失败：第一轮只记账（状态不变——一次没探到不判死，见
	// proxyDeadFailures），第二轮才翻不可用；都带 HTTP 原因。
	proxyProbeRound(ctx, db, bad.URL)
	if err := db.First(&liveRow, live.Id).Error; err != nil {
		t.Fatalf("reload live after one bad round: %v", err)
	}
	if liveRow.Status != 1 || liveRow.FailCount != 1 || liveRow.LastError != "HTTP 500" {
		t.Fatalf("live row after one bad round = %+v, want still alive with the failure counted", liveRow)
	}
	proxyProbeRound(ctx, db, bad.URL)
	if err := db.First(&liveRow, live.Id).Error; err != nil {
		t.Fatalf("reload live after bad: %v", err)
	}
	if liveRow.Status != 2 || liveRow.FailCount != 2 || liveRow.LastError != "HTTP 500" {
		t.Fatalf("live row after 500 = %+v, want dead with HTTP 500", liveRow)
	}
}

// 判死要连续失败。此前一次没探到就标死，同一拍的心跳随即把引用它的渠道
// 全迁走——每一条都是要推到站点的渠道改动；一次网络抖动就是一轮迁移。
func TestProxyHeartbeatDeclaresDeadOnlyAfterConsecutiveFailures(t *testing.T) {
	db := proxyHeartbeatDB(t)
	ctx := context.Background()

	var failing atomic.Bool
	probe := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failing.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer probe.Close()
	socks := startSocks5(t)

	rows := map[string]models.ProxyPoolItem{
		"fresh": {Label: "fresh", Scheme: "socks5", Host: socks, Status: 0}, // 从未探过
		"known": {Label: "known", Scheme: "socks5", Host: socks, Status: 1}, // 一直可用
		"bogus": {Label: "bogus", Scheme: "bogus", Host: "proxy.invalid:80", Status: 1},
	}
	for name, row := range rows {
		if err := db.Create(&row).Error; err != nil {
			t.Fatalf("seed %s: %v", name, err)
		}
		rows[name] = row
	}
	load := func(name string) models.ProxyPoolItem {
		t.Helper()
		var got models.ProxyPoolItem
		if err := db.First(&got, rows[name].Id).Error; err != nil {
			t.Fatalf("reload %s: %v", name, err)
		}
		return got
	}

	// 偶发的一次失败：两条真代理只记账，状态保持原样；拨不出去的脏行当场判死。
	failing.Store(true)
	proxyProbeRound(ctx, db, probe.URL)
	if got := load("fresh"); got.Status != 0 || got.FailCount != 1 || got.LastError != "HTTP 500" {
		t.Fatalf("after one failure fresh = %+v, want still unprobed with the failure counted", got)
	}
	if got := load("known"); got.Status != 1 || got.FailCount != 1 || got.LastError != "HTTP 500" {
		t.Fatalf("after one failure known = %+v, want still alive with the failure counted", got)
	}
	if got := load("bogus"); got.Status != 2 || got.FailCount != 1 || got.LastError == "" {
		t.Fatalf("after one failure bogus = %+v, want dead at once — the row cannot dial at all", got)
	}
	var dead int64
	db.Model(&models.ProxyPoolItem{}).Where("status = 2 AND label <> ?", "bogus").Count(&dead)
	if dead != 0 {
		t.Fatalf("%d real proxies declared dead by one dropped probe — the heartbeat would move their channels", dead)
	}

	// 下一轮探到了：计数清零，谁也没被迁走。
	failing.Store(false)
	proxyProbeRound(ctx, db, probe.URL)
	for _, name := range []string{"fresh", "known"} {
		if got := load(name); got.Status != 1 || got.FailCount != 0 || got.LastError != "" {
			t.Fatalf("after the recovery %s = %+v, want alive with the count cleared", name, got)
		}
	}

	// 连续两轮失败才判死。
	failing.Store(true)
	proxyProbeRound(ctx, db, probe.URL)
	proxyProbeRound(ctx, db, probe.URL)
	for _, name := range []string{"fresh", "known"} {
		if got := load(name); got.Status != 2 || got.FailCount != proxyDeadFailures {
			t.Fatalf("after two failed rounds %s = %+v, want dead with %d failures", name, got, proxyDeadFailures)
		}
	}

	// 死了之后再探到：立刻回可用。
	failing.Store(false)
	proxyProbeRound(ctx, db, probe.URL)
	if got := load("known"); got.Status != 1 || got.FailCount != 0 {
		t.Fatalf("after the recovery from dead = %+v, want alive again", got)
	}
}

// startSocks5 起一个最小 SOCKS5 服务（无鉴权 CONNECT + 双向管道），返回
// 127.0.0.1:port。够心跳探测用，不实现规范里其余部分。
func startSocks5(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen socks: %v", err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go serveSocks5(c)
		}
	}()
	return ln.Addr().String()
}

func serveSocks5(c net.Conn) {
	defer c.Close()
	// 握手：客户端来的方法里挑 NO AUTH（0x00）
	hdr := make([]byte, 2)
	if _, err := io.ReadFull(c, hdr); err != nil {
		return
	}
	if _, err := io.ReadFull(c, make([]byte, hdr[1])); err != nil {
		return
	}
	if _, err := c.Write([]byte{0x05, 0x00}); err != nil {
		return
	}
	// 请求：只接 CONNECT（0x01），地址按 ATYP 解
	req := make([]byte, 4)
	if _, err := io.ReadFull(c, req); err != nil || req[1] != 0x01 {
		return
	}
	var host string
	switch req[3] {
	case 0x01: // IPv4
		b := make([]byte, 4)
		if _, err := io.ReadFull(c, b); err != nil {
			return
		}
		host = net.IP(b).String()
	case 0x03: // 域名
		l := make([]byte, 1)
		if _, err := io.ReadFull(c, l); err != nil {
			return
		}
		b := make([]byte, l[0])
		if _, err := io.ReadFull(c, b); err != nil {
			return
		}
		host = string(b)
	case 0x04: // IPv6
		b := make([]byte, 16)
		if _, err := io.ReadFull(c, b); err != nil {
			return
		}
		host = net.IP(b).String()
	default:
		return
	}
	pb := make([]byte, 2)
	if _, err := io.ReadFull(c, pb); err != nil {
		return
	}
	port := strconv.Itoa(int(pb[0])<<8 | int(pb[1]))
	upstream, err := net.DialTimeout("tcp", net.JoinHostPort(host, port), 5*time.Second)
	if err != nil {
		// 通用失败（0x01）——客户端（探测）把它当错误
		_, _ = c.Write([]byte{0x05, 0x01, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}
	defer upstream.Close()
	// 成功（0x00），绑死地址回零
	if _, err := c.Write([]byte{0x05, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0}); err != nil {
		return
	}
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(upstream, c); done <- struct{}{} }()
	go func() { _, _ = io.Copy(c, upstream); done <- struct{}{} }()
	<-done
}
