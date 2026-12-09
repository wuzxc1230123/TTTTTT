package newapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// writeJSON 是 fake 端点统一的消息写出器。
func writeJSON(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}

// fakeJWT 三段式 JWT（payload 带 exp），给 access token 一个可解析的兜底。
func fakeJWT(exp int64) string {
	payload, _ := json.Marshal(map[string]any{"exp": exp})
	return "eyJhbGciOiJub25lIn0." + base64URL(payload) + ".sig"
}

func base64URL(b []byte) string {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	var out []byte
	for i := 0; i < len(b); i += 3 {
		n := len(b) - i
		if n > 3 {
			n = 3
		}
		c0, c1, c2 := b[i], byte(0), byte(0)
		if n > 1 {
			c1 = b[i+1]
		}
		if n > 2 {
			c2 = b[i+2]
		}
		out = append(out, alphabet[c0>>2], alphabet[(c0&0x03)<<4|c1>>4])
		if n > 1 {
			out = append(out, alphabet[(c1&0x0f)<<2|c2>>6])
		}
		if n > 2 {
			out = append(out, alphabet[c2&0x3f])
		}
	}
	return string(out)
}

// loginOK 是登录端点的成功应答：发 access JWT、会话 id 与轮换刷新 cookie。
// n 同时进 cookie 值与会话 id，断言好认。
func loginOK(w http.ResponseWriter, n int) {
	now := time.Now()
	http.SetCookie(w, &http.Cookie{Name: refreshCookieName, Value: fmt.Sprintf("r%d", n), Path: "/"})
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"data": map[string]any{
			"access_token":      fakeJWT(now.Add(15 * time.Minute).Unix()),
			"access_expires_at": now.Add(15 * time.Minute).Unix(),
			"session":           map[string]any{"sid": fmt.Sprintf("s%d", n)},
		},
	})
}

// refreshOK 是刷新端点的成功应答：换新 access 并轮换出新 cookie（值带
// -refreshed 后缀，断言轮换被捕获）。
func refreshOK(w http.ResponseWriter) {
	now := time.Now()
	http.SetCookie(w, &http.Cookie{Name: refreshCookieName, Value: "r-refreshed", Path: "/"})
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"data": map[string]any{
			"access_token":      fakeJWT(now.Add(15 * time.Minute).Unix()),
			"access_expires_at": now.Add(15 * time.Minute).Unix(),
			"session":           map[string]any{"sid": "s-refreshed"},
		},
	})
}

// ping 一次探测（渠道清单），带计数回调。
func pingN(t *testing.T, c *Client, onChannel func()) error {
	t.Helper()
	return c.Ping(context.Background())
}

// token 模式：静态令牌原样作 Bearer，两次探测零登录零刷新。
func TestTokenModeReusesTheStaticToken(t *testing.T) {
	var logins, refreshes, pings int
	mux := http.NewServeMux()
	mux.HandleFunc("/api/channel/", func(w http.ResponseWriter, r *http.Request) {
		pings++
		if auth := r.Header.Get("Authorization"); auth != "Bearer sk-test-token" {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"success": false, "message": "bad auth"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"success": true, "data": map[string]any{"items": []any{}}})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewTokenClient(srv.URL, "sk-test-token")
	for i := 0; i < 2; i++ {
		if err := c.Ping(context.Background()); err != nil {
			t.Fatalf("ping %d: %v", i+1, err)
		}
	}
	if logins != 0 || refreshes != 0 || pings != 2 {
		t.Fatalf("logins=%d refreshes=%d pings=%d, want 0/0/2", logins, refreshes, pings)
	}
}

// 登录模式：一次登录，后续探测复用缓存 JWT——15 分钟内不刷新也不重登。
func TestLoginModeLogsInOnceAndReusesTheJWT(t *testing.T) {
	var logins, refreshes int
	mux := http.NewServeMux()
	mux.HandleFunc("/api/user/login", func(w http.ResponseWriter, r *http.Request) {
		logins++
		loginOK(w, logins)
	})
	mux.HandleFunc("/api/user/auth/refresh", func(w http.ResponseWriter, r *http.Request) { refreshes++ })
	mux.HandleFunc("/api/channel/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"success": true, "data": map[string]any{}})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewLoginClient(srv.URL, "admin", "pass123")
	for i := 0; i < 3; i++ {
		if err := c.Ping(context.Background()); err != nil {
			t.Fatalf("ping %d: %v", i+1, err)
		}
	}
	if logins != 1 || refreshes != 0 {
		t.Fatalf("logins=%d refreshes=%d, want 1/0", logins, refreshes)
	}
}

// 登录模式：access 过期走刷新链（同一会话），不产生新登录；轮换后的新
// cookie 被捕获。
func TestLoginModeRefreshesWithinTheSameSession(t *testing.T) {
	var logins, refreshes int
	mux := http.NewServeMux()
	mux.HandleFunc("/api/user/login", func(w http.ResponseWriter, r *http.Request) { logins++ })
	mux.HandleFunc("/api/user/auth/refresh", func(w http.ResponseWriter, r *http.Request) {
		refreshes++
		if _, err := r.Cookie(refreshCookieName); err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"success": false, "message": "no cookie"})
			return
		}
		refreshOK(w)
	})
	mux.HandleFunc("/api/channel/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"success": true, "data": map[string]any{}})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewLoginClient(srv.URL, "admin", "pass123")
	expired := time.Now().Add(-time.Minute).Unix()
	c.jwt, c.jwtExpires = fakeJWT(expired), expired
	c.refreshCookie, c.sessionSID = "r0", "s0"
	if err := c.Ping(context.Background()); err != nil {
		t.Fatalf("ping: %v", err)
	}
	if logins != 0 || refreshes != 1 {
		t.Fatalf("logins=%d refreshes=%d, want 0/1", logins, refreshes)
	}
	if c.refreshCookie != "r-refreshed" {
		t.Fatalf("rotated cookie not captured: %q", c.refreshCookie)
	}
}

// 会话持久化：SetSessionStore 领养已存会话（刷新链在即可，access 过期无妨），
// 恢复走刷新而非完整登录。
func TestSessionStoreAdoptsThePersistedChain(t *testing.T) {
	var logins, refreshes int
	mux := http.NewServeMux()
	mux.HandleFunc("/api/user/login", func(w http.ResponseWriter, r *http.Request) { logins++ })
	mux.HandleFunc("/api/user/auth/refresh", func(w http.ResponseWriter, r *http.Request) {
		refreshes++
		refreshOK(w)
	})
	mux.HandleFunc("/api/channel/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"success": true, "data": map[string]any{}})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewLoginClient(srv.URL, "admin", "pass123")
	expired := time.Now().Add(-time.Minute).Unix()
	stored, _ := json.Marshal(map[string]any{"jwt": fakeJWT(expired), "expires": expired, "refresh": "r9", "sid": "s9"})
	c.SetSessionStore(SessionStore{
		Load: func() (string, bool) { return string(stored), true },
		Save: func(string) error { return nil },
	})
	if err := c.Ping(context.Background()); err != nil {
		t.Fatalf("ping: %v", err)
	}
	if logins != 0 || refreshes != 1 {
		t.Fatalf("logins=%d refreshes=%d, want 0/1", logins, refreshes)
	}
}

// 登录后的会话经 SessionStore 落盘（刷新链在：cookie + sid）。
func TestLoginPersistsTheSession(t *testing.T) {
	mux := http.NewServeMux()
	n := 0
	mux.HandleFunc("/api/user/login", func(w http.ResponseWriter, r *http.Request) {
		n++
		loginOK(w, n)
	})
	mux.HandleFunc("/api/channel/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"success": true, "data": map[string]any{}})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewLoginClient(srv.URL, "admin", "pass123")
	var saved string
	c.SetSessionStore(SessionStore{
		Load: func() (string, bool) { return "", false },
		Save: func(s string) error { saved = s; return nil },
	})
	if err := c.Ping(context.Background()); err != nil {
		t.Fatalf("ping: %v", err)
	}
	if saved == "" || !strings.Contains(saved, `"refresh":"r1"`) || !strings.Contains(saved, `"sid":"s1"`) {
		t.Fatalf("session not persisted: %q", saved)
	}
}

// 站点撞会话上限（409/AUTH_SESSION_LIMIT）：退避窗口内直接给 Backoff，
// 不再发起登录。
func TestSessionLimitBacksOff(t *testing.T) {
	var hits int
	mux := http.NewServeMux()
	mux.HandleFunc("/api/user/login", func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"success":false,"message":"AUTH_SESSION_LIMIT"}`))
	})
	mux.HandleFunc("/api/channel/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"success": false})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewLoginClient(srv.URL, "admin", "pass123")
	for i := 0; i < 2; i++ {
		var backoff *LoginBackoffError
		err := c.Ping(context.Background())
		if err == nil || !errors.As(err, &backoff) {
			t.Fatalf("ping %d err = %v, want LoginBackoffError", i+1, err)
		}
	}
	if hits != 1 {
		t.Fatalf("login hits = %d, want 1（退避窗口内不再登录）", hits)
	}
}

// 两步验证账号：登录答 success 但没有 access token（要交互式二次验证），
// 固定 ErrTwoFactor。
func TestTwoFactorLoginIsRefused(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/user/login", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"success": true,
			"data":    map[string]any{"require_verification": true, "access_token": ""},
		})
	})
	mux.HandleFunc("/api/channel/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"success": false})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewLoginClient(srv.URL, "admin", "pass123")
	err := c.Ping(context.Background())
	if err == nil || !errors.Is(err, ErrTwoFactor) {
		t.Fatalf("err = %v, want ErrTwoFactor", err)
	}
}

// 业务 401（JWT 被站点中途吊销）：清缓存强制重登，重试一次成功。
func TestUnauthorizedForcesOneRelogin(t *testing.T) {
	var logins, channelHits int
	mux := http.NewServeMux()
	mux.HandleFunc("/api/user/login", func(w http.ResponseWriter, r *http.Request) {
		logins++
		loginOK(w, logins)
	})
	mux.HandleFunc("/api/channel/", func(w http.ResponseWriter, r *http.Request) {
		channelHits++
		if channelHits == 1 {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"success": false, "message": "revoked"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"success": true, "data": map[string]any{}})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewLoginClient(srv.URL, "admin", "pass123")
	if err := c.Ping(context.Background()); err != nil {
		t.Fatalf("ping: %v", err)
	}
	if logins != 2 || channelHits != 2 {
		t.Fatalf("logins=%d channelHits=%d, want 2/2", logins, channelHits)
	}
}

// 登录被站点明确拒绝（密码错误）：LoginRejectedError。
func TestLoginRefusalIsTyped(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/user/login", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"success": false, "message": "wrong password"})
	})
	mux.HandleFunc("/api/channel/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"success": false})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewLoginClient(srv.URL, "admin", "pass123")
	err := c.Ping(context.Background())
	var rej *LoginRejectedError
	if err == nil || !errors.As(err, &rej) {
		t.Fatalf("err = %v, want LoginRejectedError", err)
	}
}

// SessionJSON：探测后无 store 也能把会话取走（Create 落库用）；token 模式恒无。
func TestSessionJSONRoundTrip(t *testing.T) {
	mux := http.NewServeMux()
	n := 0
	mux.HandleFunc("/api/user/login", func(w http.ResponseWriter, r *http.Request) {
		n++
		loginOK(w, n)
	})
	mux.HandleFunc("/api/channel/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"success": true, "data": map[string]any{}})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewLoginClient(srv.URL, "admin", "pass123")
	if _, ok := c.SessionJSON(); ok {
		t.Fatal("session before login, want none")
	}
	if err := c.Ping(context.Background()); err != nil {
		t.Fatalf("ping: %v", err)
	}
	s, ok := c.SessionJSON()
	if !ok || !strings.Contains(s, `"refresh":"r1"`) {
		t.Fatalf("session json = %q ok=%v", s, ok)
	}
	tok := NewTokenClient(srv.URL, "sk-x")
	if _, ok := tok.SessionJSON(); ok {
		t.Fatal("token mode session, want none")
	}
}

// pingN 留作后续用例的探测包装（带计数钩子位）。
var _ = pingN
