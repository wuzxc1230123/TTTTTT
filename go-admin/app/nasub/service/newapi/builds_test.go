package newapi

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// 站点因版本而异的几处读法（builds.go）：登录口令要不要加密、渠道密钥
// 从哪条路由读。桩站点按参考版 new-api 的应答形状逐条回话。

const (
	okJSON = `{"success":true,"message":"","data":`
	// loginOK 是登录成功的应答。
	loginOK = `{"success":true,"message":"","data":{"access_token":"jwt-access","access_expires_at":9999999999,"session":{"sid":"s1"}}}`
	// notFound 是参考版 NoRoute 对 /api 前缀的应答。
	notFound = `{"success":false,"message":"404 Not found"}`
)

// loginSite 收登录的站点，回话里记下登录体。keyAnswer 是加密密钥路由的
// 应答，空串 = 站点没有这条路由。
func loginSite(t *testing.T, keyAnswer string) (*httptest.Server, *string) {
	t.Helper()
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/user/login/encryption-key":
			if keyAnswer == "" {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write([]byte(keyAnswer))
		case "/api/user/login":
			raw, _ := io.ReadAll(r.Body)
			got = string(raw)
			_, _ = w.Write([]byte(loginOK))
		case "/api/channel/":
			_, _ = w.Write([]byte(okJSON + `{"items":[],"total":0}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &got
}

// siteKey 是站点一侧的登录密钥对：私钥留给站点解密，公钥的 PEM 与 kid
// （SPKI DER 的 SHA-256 前 16 字节，参考版 common/password_crypto.go）下发。
func siteKey(t *testing.T) (*rsa.PrivateKey, string, string) {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("生成站点密钥: %v", err)
	}
	der, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatalf("导出站点公钥: %v", err)
	}
	sum := sha256.Sum256(der)
	return priv, string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})), hex.EncodeToString(sum[:16])
}

// referenceDecrypt 是参考版 common.DecryptPassword 的 v2 分支，照它的读法
// 写在站点一侧：这里解得开，信封就与站点同形。
func referenceDecrypt(priv *rsa.PrivateKey, sealed, kid string) (string, error) {
	bad := errors.New("password encryption payload is invalid")
	parts := strings.Split(sealed, ".")
	if len(parts) != 4 {
		return "", bad
	}
	wrappedKey, err := base64.StdEncoding.Strict().DecodeString(parts[1])
	if err != nil || len(wrappedKey) != priv.Size() {
		return "", bad
	}
	nonce, err := base64.StdEncoding.Strict().DecodeString(parts[2])
	if err != nil || len(nonce) != 12 {
		return "", bad
	}
	ciphertext, err := base64.StdEncoding.Strict().DecodeString(parts[3])
	if err != nil || len(ciphertext) <= 16 {
		return "", bad
	}
	key, err := rsa.DecryptOAEP(sha256.New(), rand.Reader, priv, wrappedKey, []byte(passwordAAD))
	if err != nil || len(key) != 32 {
		return "", bad
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", bad
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", bad
	}
	plaintext, err := gcm.Open(nil, nonce, ciphertext, []byte(passwordAAD+":"+kid))
	if err != nil {
		return "", bad
	}
	return string(plaintext), nil
}

// 未开启口令加密的站点（没有密钥路由，或自己说 enabled:false）：登录体仍
// 是明文 password，不多带加密字段。
func TestLoginStaysPlainWhereTheSiteTakesPlainPasswords(t *testing.T) {
	for name, keyAnswer := range map[string]string{
		"没有密钥路由的版本": "",
		"未开启加密":     `{"success":true,"data":{"enabled":false}}`,
	} {
		srv, got := loginSite(t, keyAnswer)
		if err := NewClient(srv.URL, "admin:secret-pass").Ping(context.Background()); err != nil {
			t.Fatalf("%s: ping: %v", name, err)
		}
		if !strings.Contains(*got, `"password":"secret-pass"`) || strings.Contains(*got, "password_encrypted") {
			t.Errorf("%s: 登录体应为明文口令，实际 %s", name, *got)
		}
	}
}

// 开启了口令加密的站点：明文登录会被拒（Invalid parameters），这里必须带
// 加密信封，且信封要能被站点按它自己的解法解开——长口令与中文都要过得去。
func TestLoginSealsThePasswordWhereTheSiteEncryptsIt(t *testing.T) {
	priv, pubPEM, kid := siteKey(t)
	answer, _ := json.Marshal(map[string]any{"success": true, "data": map[string]any{
		"enabled": true, "kid": kid, "public_key": pubPEM}})
	for _, password := range []string{"p@ss密码", strings.Repeat("很长的口令-", 60)} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/user/login/encryption-key":
				_, _ = w.Write(answer)
			case "/api/user/login":
				var req struct {
					Password          string `json:"password"`
					PasswordEncrypted string `json:"password_encrypted"`
					EncryptionKeyID   string `json:"encryption_key_id"`
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Errorf("登录体不是 JSON: %v", err)
				}
				// 参考版 controller.Login：开了加密只认信封
				if req.PasswordEncrypted == "" || req.EncryptionKeyID == "" {
					_, _ = w.Write([]byte(`{"success":false,"message":"Invalid parameters"}`))
					return
				}
				plain, derr := referenceDecrypt(priv, req.PasswordEncrypted, req.EncryptionKeyID)
				if derr != nil {
					t.Errorf("站点解不开信封: %v", derr)
				} else if plain != password {
					t.Errorf("站点解开的是 %q，应为 %q", plain, password)
				}
				_, _ = w.Write([]byte(loginOK))
			case "/api/channel/":
				_, _ = w.Write([]byte(okJSON + `{"items":[],"total":0}}`))
			default:
				http.NotFound(w, r)
			}
		}))
		err := NewClient(srv.URL, "admin:"+password).Ping(context.Background())
		srv.Close()
		if err != nil {
			t.Errorf("ping（站点加密口令）: %v", err)
		}
	}
}

// 加密是尽力而为：站点说开了加密、密钥却读不出（PEM 残缺、缺 kid、应答
// 不成形），或把未知路由重定向到别处的前端（参考版配了 FRONTEND_BASE_URL
// 时如此），都退回明文去问——不跟着重定向走，也不把登录整条堵死。
func TestLoginFallsBackToPlainWhenTheSiteKeyIsUnreadable(t *testing.T) {
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("不应跟着重定向走到别处的前端: %s", r.URL.Path)
	}))
	defer elsewhere.Close()

	cases := []struct {
		name   string
		answer func(w http.ResponseWriter, r *http.Request)
	}{
		{"公钥残缺", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"success":true,"data":{"enabled":true,"kid":"k1","public_key":"not a pem"}}`))
		}},
		{"缺 kid", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"success":true,"data":{"enabled":true,"public_key":"-----BEGIN PUBLIC KEY-----\nAA\n-----END PUBLIC KEY-----"}}`))
		}},
		{"应答不成形", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`<html>console</html>`))
		}},
		{"重定向到前端", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, elsewhere.URL, http.StatusMovedPermanently)
		}},
	}
	for _, c := range cases {
		var got string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/user/login/encryption-key":
				c.answer(w, r)
			case "/api/user/login":
				raw, _ := io.ReadAll(r.Body)
				got = string(raw)
				_, _ = w.Write([]byte(loginOK))
			case "/api/channel/":
				_, _ = w.Write([]byte(okJSON + `{"items":[],"total":0}}`))
			default:
				http.NotFound(w, r)
			}
		}))
		err := NewClient(srv.URL, "admin:secret-pass").Ping(context.Background())
		srv.Close()
		if err != nil {
			t.Errorf("%s: ping: %v", c.name, err)
		}
		if !strings.Contains(got, `"password":"secret-pass"`) {
			t.Errorf("%s: 应退回明文口令，登录体实际 %s", c.name, got)
		}
	}
}

// 账号开了两步验证：站点答 success 却不发 access token（要的是一次交互式
// 二次验证）。报错要点名两步验证，而不是一句没有原因的「登录被拒绝」。
func TestLoginNamesTheSecondFactorWhenTheSiteAsksForOne(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":true,"message":"","data":{"require_verification":true,"flow_token":"f1","methods":[{"method":"2fa","available":true}]}}`))
	}))
	defer srv.Close()
	err := NewClient(srv.URL, "admin:secret-pass").Ping(context.Background())
	if err == nil || !strings.Contains(err.Error(), "两步验证") {
		t.Fatalf("want an error naming 两步验证, got %v", err)
	}
}

// routeAnswer 是桩站点的一条路由：方法、路径、应答体（状态码 200）。
type routeAnswer struct {
	method, path, body string
}

// routeSite 起一个按路由表回话的站点；表里没有的路由一律 404。
func routeSite(answers ...routeAnswer) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, a := range answers {
			if a.method == r.Method && a.path == r.URL.Path {
				_, _ = w.Write([]byte(a.body))
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(notFound))
	}))
}

// 行里带着密钥的站点：直接用行里的，不去问密钥路由。
func TestChannelKeyReadsTheRowWhereItCarriesTheKey(t *testing.T) {
	srv := routeSite(
		routeAnswer{http.MethodGet, "/api/channel/7", okJSON + `{"id":7,"key":"sk-row"}}`},
		routeAnswer{http.MethodPost, "/api/channel/7/key", `{"success":false,"message":"must not be asked"}`},
	)
	defer srv.Close()
	key, err := NewClient(srv.URL, "pat").ChannelKey(context.Background(), 7)
	if err != nil || key != "sk-row" {
		t.Fatalf("key=%q err=%v, want sk-row off the row", key, err)
	}
}

// 行里没有密钥、密钥路由直接给：读到即返回（多密钥渠道的密钥以换行相接）。
func TestChannelKeyReadsTheKeyRouteWhereTheRowWithholdsIt(t *testing.T) {
	srv := routeSite(
		routeAnswer{http.MethodGet, "/api/channel/7", okJSON + `{"id":7,"key":""}}`},
		routeAnswer{http.MethodPost, "/api/channel/7/key", okJSON + `{"key":"sk-a\nsk-b"}}`},
	)
	defer srv.Close()
	key, err := NewClient(srv.URL, "pat").ChannelKey(context.Background(), 7)
	if err != nil || key != "sk-a\nsk-b" {
		t.Fatalf("key=%q err=%v, want the key route's answer", key, err)
	}
}

// 站点没有密钥路由：ErrNoKeyRoute——这声 404 是「没有这条路」，不算站点
// 故障（callReading 不记进熔断统计）。
func TestChannelKeyNamesTheRouteTheBuildLacks(t *testing.T) {
	srv := routeSite(routeAnswer{http.MethodGet, "/api/channel/7", okJSON + `{"id":7,"key":""}}`})
	defer srv.Close()
	if _, err := NewClient(srv.URL, "pat").ChannelKey(context.Background(), 7); !errors.Is(err, ErrNoKeyRoute) {
		t.Fatalf("want ErrNoKeyRoute, got %v", err)
	}
}

// 站点把密钥路由挡在二次验证后面（POST /:id/key → 403），或账号不是 root
// （AUTH_INSUFFICIENT_PRIVILEGE）：都是 ErrKeyGuarded，服务层据此指路「经
// New API 测试」。
func TestChannelKeyNamesTheGuardWhenTheSiteDemandsAProof(t *testing.T) {
	refusals := []struct {
		name string
		body string
	}{
		{"要二次验证", `{"success":false,"code":"SECURITY_PROOF_REQUIRED","message":"Additional verification required"}`},
		{"账号非 root", `{"success":false,"code":"AUTH_INSUFFICIENT_PRIVILEGE","message":"Unauthorized, insufficient privileges"}`},
	}
	for _, refusal := range refusals {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost && r.URL.Path == "/api/channel/7/key" {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(refusal.body))
				return
			}
			_, _ = w.Write([]byte(okJSON + `{"id":7,"key":""}}`))
		}))
		_, err := NewClient(srv.URL, "pat").ChannelKey(context.Background(), 7)
		srv.Close()
		if !errors.Is(err, ErrKeyGuarded) {
			t.Errorf("%s: want ErrKeyGuarded, got %v", refusal.name, err)
		}
	}
}
