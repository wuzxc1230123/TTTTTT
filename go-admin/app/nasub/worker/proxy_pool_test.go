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

	// HTTP >= 400 判死：探测端点换成 500，两行都翻不可用并带 HTTP 原因
	proxyProbeRound(ctx, db, bad.URL)
	if err := db.First(&liveRow, live.Id).Error; err != nil {
		t.Fatalf("reload live after bad: %v", err)
	}
	if liveRow.Status != 2 || liveRow.LastError != "HTTP 500" {
		t.Fatalf("live row after 500 = %+v, want dead with HTTP 500", liveRow)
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
