// Package newapi is the management-API client of one New API site. 认证链与
// 连通性探测之外，本包还带着渠道推送面（client_channel.go，自 git 历史回
// 植）：上传密钥的推送 worker 用它在站点上建渠道。
//
// Token 复用是本包存在的理由：站点的 access JWT 只有 15 分钟，登录/刷新
// 接口限流 20 次/20 分钟、登录会话数有上限——逐次登录会把账号锁死。认证
// 链因此是三级：复用进程内缓存 JWT → 刷新令牌在同一登录会话内换新
// access（轮换 cookie 每次捕获回存）→ 都断才完整登录一次。
package newapi

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	log "github.com/go-admin-team/go-admin-core/v2/logger"
)

const (
	callTimeout = 20 * time.Second
	// clientTimeout is the per-client safety net above the largest per-call
	// timeout; every call still carries its own shorter ctx deadline.
	clientTimeout = 130 * time.Second

	// refreshCookieName 是该 new-api 分支的刷新令牌 cookie 名（登录/刷新
	// 响应都会 Set-Cookie，且每次刷新轮换新值）。
	refreshCookieName = "new_api_refresh"

	// sessionTimeout 是 login/refresh 自带的兜底 deadline。会话链在 loginMu
	// 锁内跑网络 IO，持锁最坏时长由此封顶。
	sessionTimeout = 20 * time.Second

	// sessionBodyLimit 是会话端点响应的读入上限（login/refresh 的信封很小）。
	sessionBodyLimit = 1 << 20
)

// sessionEnv is the login/refresh response envelope: the two ends of the
// access-token renewal chain share one shape.
type sessionEnv struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    struct {
		AccessToken string `json:"access_token"`
		// RequireVerification：登录被站点的两步验证拦下（站点要先过一次
		// 交互式二次验证才发 token），此时没有 access token。
		RequireVerification bool  `json:"require_verification"`
		AccessExpiresAt     int64 `json:"access_expires_at"`
		Session             struct {
			SID string `json:"sid"`
		} `json:"session"`
	} `json:"data"`
}

// Client is one site's client. token 站点只带静态令牌；login 站点带账号
// 密码，认证链在 loginMu 锁内维护会话三件套（jwt / 刷新 cookie / 会话 id）。
type Client struct {
	base      string
	token     string // newapi_token：静态令牌，原样作 Bearer
	loginMode bool
	loginUser string
	loginPass string

	loginMu sync.Mutex
	jwt     string
	// 刷新令牌与会话 id：access JWT 15 分钟过期，凭
	// POST /api/user/auth/refresh（Cookie new_api_refresh + X-Auth-Session）
	// 在同一登录会话内换新 access——不再每 15 分钟产生一个新登录会话，
	// 不再累积撞上站点的 AUTH_SESSION_LIMIT。
	jwtExpires    int64
	refreshCookie string
	sessionSID    string
	// loginBlockedUntil：完整登录撞上站点的会话数上限（AUTH_SESSION_LIMIT，
	// HTTP 409）后的退避 deadline——站点会话 30 天才过期，上限满了之后
	// 每分钟照旧重试只是空转，退避一分钟让恢复可感知。
	loginBlockedUntil int64
	// store：登录会话的外部持久化（站点行密封列，见 SessionStore）——
	// 进程重启/重建容器后同一会话经刷新链接续。
	store *SessionStore
	http  *http.Client
}

// NewTokenClient builds a client for a newapi_token site：凭据是站点侧生成
// 的访问令牌，静态、原样作 Bearer 用。
func NewTokenClient(baseURL, token string) *Client {
	return &Client{base: strings.TrimRight(baseURL, "/"), token: strings.TrimSpace(token),
		http: &http.Client{Timeout: clientTimeout}}
}

// NewLoginClient builds a client for a newapi_login site：凭据是管理员账号
// 密码，登录换 dashboard JWT，认证链自动续期。
func NewLoginClient(baseURL, username, password string) *Client {
	return &Client{base: strings.TrimRight(baseURL, "/"), loginMode: true,
		loginUser: username, loginPass: password,
		http: &http.Client{Timeout: clientTimeout}}
}

// SessionStore 的类型定义已迁入 service/platform（见 aliases.go 的别名）。

// SetSessionStore wires persistence and immediately adopts whatever session
// the store already holds.
func (c *Client) SetSessionStore(s SessionStore) {
	c.loginMu.Lock()
	c.store = &s
	c.loadSessionLocked()
	c.loginMu.Unlock()
}

func (c *Client) loadSessionLocked() {
	if c.store == nil || c.store.Load == nil {
		return
	}
	raw, ok := c.store.Load()
	if !ok {
		return
	}
	var s struct {
		JWT           string `json:"jwt"`
		Expires       int64  `json:"expires"`
		RefreshCookie string `json:"refresh"`
		SID           string `json:"sid"`
	}
	if json.Unmarshal([]byte(raw), &s) != nil {
		return
	}
	// 只要求刷新链在（RefreshCookie + SID）：access 的 Expires 是 15 分钟的
	// 短 TTL，过期不代表会话过期——refresh 会换新 access。用它当恢复的
	// 门槛曾让每一次静默一夜的启动都丢链回落完整登录（会话 30 天不释放，
	// 累积撞上限）。
	if s.RefreshCookie == "" || s.SID == "" {
		return
	}
	c.jwt, c.jwtExpires, c.refreshCookie, c.sessionSID = s.JWT, s.Expires, s.RefreshCookie, s.SID
}

func (c *Client) saveSessionLocked() {
	if c.store == nil || c.store.Save == nil {
		return
	}
	s := struct {
		JWT           string `json:"jwt"`
		Expires       int64  `json:"expires"`
		RefreshCookie string `json:"refresh"`
		SID           string `json:"sid"`
	}{c.jwt, c.jwtExpires, c.refreshCookie, c.sessionSID}
	raw, err := json.Marshal(s)
	if err != nil {
		return
	}
	if err := c.store.Save(string(raw)); err != nil {
		log.Warnf("newapi client: persist login session: %v", err)
	}
}

// SessionJSON answers the session chain (refresh cookie + sid) as the same
// persistence JSON the SessionStore saves, ok=false when no chain exists yet
// （token 模式恒 false）——调用方在无 store 的探测后把会话密封入库。
func (c *Client) SessionJSON() (string, bool) {
	if !c.loginMode {
		return "", false
	}
	c.loginMu.Lock()
	defer c.loginMu.Unlock()
	if c.refreshCookie == "" || c.sessionSID == "" {
		return "", false
	}
	s := struct {
		JWT           string `json:"jwt"`
		Expires       int64  `json:"expires"`
		RefreshCookie string `json:"refresh"`
		SID           string `json:"sid"`
	}{c.jwt, c.jwtExpires, c.refreshCookie, c.sessionSID}
	raw, err := json.Marshal(s)
	if err != nil {
		return "", false
	}
	return string(raw), true
}

// authHeader answers the Authorization header value: the token as-is in token
// mode, or the cached dashboard JWT in login mode（missing/near expiry 时先
// 刷新、后登录）。
func (c *Client) authHeader(ctx context.Context) (string, error) {
	if !c.loginMode {
		return "Bearer " + c.token, nil
	}
	c.loginMu.Lock()
	defer c.loginMu.Unlock()
	const skew = 120 * time.Second
	if c.jwt != "" && time.Now().Add(skew).Unix() < c.jwtExpires {
		return "Bearer " + c.jwt, nil
	}
	// access 已过期：优先用刷新令牌在同一登录会话内换新 access（不新建
	// 登录会话，不累积撞站点的 AUTH_SESSION_LIMIT）；刷新前先读一次持久化
	// 的会话，捡起其他副本刚轮换的最新 cookie（轮换链竞争的自愈）；刷新失败
	// （会话被站点清理/轮换链断裂）才回落完整登录。
	if c.refreshCookie != "" {
		c.loadSessionLocked()
		if err := c.refreshSession(ctx); err == nil {
			return "Bearer " + c.jwt, nil
		}
		c.refreshCookie, c.sessionSID = "", ""
	}
	if time.Now().Unix() < c.loginBlockedUntil {
		return "", &LoginBackoffError{RetryIn: time.Duration(c.loginBlockedUntil-time.Now().Unix()) * time.Second}
	}
	body, err := json.Marshal(c.loginFields(ctx))
	if err != nil {
		return "", err
	}
	env, resp, err := c.postSession(ctx, "/api/user/login", "login", bytes.NewReader(body), func(req *http.Request) {
		req.Header.Set("Content-Type", "application/json")
	})
	if err != nil {
		return "", err
	}
	c.captureRefreshCookie(resp)
	// 站点的并发会话数上限（AUTH_SESSION_LIMIT，HTTP 409）：登录本身没有
	// 产生会话，退避一分钟再试——不退避就是每个请求一次同样的撞墙，日志
	// 被刷满而站点侧毫无进展。
	if resp.StatusCode == http.StatusConflict || strings.Contains(env.Message, "AUTH_SESSION_LIMIT") {
		c.loginBlockedUntil = time.Now().Add(60 * time.Second).Unix()
		return "", &LoginBackoffError{RetryIn: 60 * time.Second}
	}
	if !env.Success {
		return "", &LoginRejectedError{Detail: MaskKeys(env.Message)}
	}
	if env.Data.AccessToken == "" {
		// 站点答了 success 却没发 access token：账号开了两步验证，站点要的是
		// 一次交互式的二次验证（验证码/Passkey），服务器间的账号密码登录给不出。
		if env.Data.RequireVerification {
			return "", ErrTwoFactor
		}
		return "", &LoginRejectedError{Detail: "站点未返回 access token"}
	}
	c.jwt = env.Data.AccessToken
	c.jwtExpires = env.Data.AccessExpiresAt
	if c.jwtExpires == 0 { // 响应缺字段的分支兜底：JWT 自带 exp
		c.jwtExpires = jwtExpClaim(c.jwt)
	}
	if env.Data.Session.SID != "" {
		c.sessionSID = env.Data.Session.SID
	}
	c.saveSessionLocked()
	return "Bearer " + c.jwt, nil
}

// LoginRejectedError is a full login the site explicitly refused（账号密码
// 错误、账号被禁、权限不足——detail 只进日志，页面拿固定文案）。
type LoginRejectedError struct{ Detail string }

func (e *LoginRejectedError) Error() string { return "new-api 登录被拒绝：" + e.Detail }

// LoginBackoffError is the post-409 backoff window: the site's session cap
// is full; retrying inside the window only hits the wall again.
type LoginBackoffError struct{ RetryIn time.Duration }

func (e *LoginBackoffError) Error() string {
	return fmt.Sprintf("new-api 登录会话数达站点上限，%d 秒后自动重试", int(e.RetryIn.Seconds()))
}

// ErrTwoFactor means the account's two-step verification blocks server-side
// password login；只有交互式二次验证能过，账号密码模式到此为止。
var ErrTwoFactor = errors.New("new-api 该账号开启了两步验证，账号密码无法完成登录，请改用系统访问令牌（PAT）")

// jwtExpClaim parses the exp claim of an access JWT — the fallback when the
// login response omits access_expires_at. Unreadable → 0 (no caching).
func jwtExpClaim(token string) int64 {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return 0
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return 0
	}
	var claim struct {
		Exp int64 `json:"exp"`
	}
	if json.Unmarshal(raw, &claim) != nil {
		return 0
	}
	return claim.Exp
}

// captureRefreshCookie grabs the rotated refresh cookie the login/refresh
// responses hand out (the branch rotates it on every refresh).
func (c *Client) captureRefreshCookie(resp *http.Response) {
	for _, ck := range resp.Cookies() {
		if ck.Name == refreshCookieName && ck.Value != "" {
			c.refreshCookie = ck.Value
		}
	}
}

// refreshSession exchanges the cached refresh cookie for a fresh access token
// within the same login session. The branch rotates the refresh cookie on
// every refresh — the new one is captured back.
func (c *Client) refreshSession(ctx context.Context) error {
	env, resp, err := c.postSession(ctx, "/api/user/auth/refresh", "refresh", nil, func(req *http.Request) {
		req.Header.Set("Cookie", refreshCookieName+"="+c.refreshCookie)
		if c.sessionSID != "" {
			req.Header.Set("X-Auth-Session", c.sessionSID)
		}
		// HTTPS 部署的站点对 cookie 类端点（refresh/logout）开启来源校验
		// （SessionCookieOriginGuard）：请求必须携带与站点一致的 Origin。这里的
		// 调用是代表站点前端的连接器发起的服务器间请求，自述来源为站点自身
		// 地址——与浏览器同源请求等价；不带则整条登录会话链在 15 分钟后断掉。
		req.Header.Set("Origin", strings.TrimRight(c.base, "/"))
	})
	if err != nil {
		return err
	}
	if !env.Success || env.Data.AccessToken == "" {
		return fmt.Errorf("new-api 刷新被拒绝：%s", MaskKeys(env.Message))
	}
	c.jwt = env.Data.AccessToken
	c.jwtExpires = env.Data.AccessExpiresAt
	c.captureRefreshCookie(resp) // 轮换链：每次刷新都换出新 cookie
	c.saveSessionLocked()        // 轮换后的新 cookie 落库：重启/其他副本接续同一会话
	return nil
}

// postSession sends one request of the login/refresh chain and decodes its
// envelope — the one place the two ends share: the session timeout (which
// also caps how long authHeader holds loginMu), the bounded read, the decode.
// what names the call in errors ("login" / "refresh"); prepare sets the
// call's own headers. The response comes back for what only the caller can
// do with it (the rotated cookie, the session-limit 409).
func (c *Client) postSession(ctx context.Context, path, what string, body io.Reader, prepare func(*http.Request)) (sessionEnv, *http.Response, error) {
	sctx, cancel := context.WithTimeout(ctx, sessionTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(sctx, http.MethodPost, c.base+path, body)
	if err != nil {
		return sessionEnv{}, nil, err
	}
	prepare(req)
	resp, err := c.http.Do(req)
	if err != nil {
		return sessionEnv{}, nil, fmt.Errorf("new-api %s: %w", what, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, sessionBodyLimit))
	if err != nil {
		return sessionEnv{}, nil, fmt.Errorf("new-api %s: decode: %w", what, err)
	}
	var env sessionEnv
	if err := json.Unmarshal(raw, &env); err != nil {
		return sessionEnv{}, nil, fmt.Errorf("new-api %s: decode: %w", what, err)
	}
	return env, resp, nil
}

// loginFields is the body of POST /api/user/login: the password in plain text,
// or — on a build that encrypts login passwords — sealed with the key the site
// publishes for it. Sealing is best effort: a site whose key cannot be read is
// asked with the plain password, exactly as before this read existed.
func (c *Client) loginFields(ctx context.Context) map[string]string {
	plain := map[string]string{"username": c.loginUser, "password": c.loginPass}
	key, err := c.loginEncryptionKey(ctx)
	if err != nil || key == nil {
		return plain
	}
	sealed, err := key.seal(c.loginPass)
	if err != nil {
		return plain
	}
	return map[string]string{"username": c.loginUser, "password_encrypted": sealed, "encryption_key_id": key.kid}
}

// loginKey is the public half of a site's login-password encryption key.
type loginKey struct {
	kid string
	pub *rsa.PublicKey
}

// passwordAAD is the label of the key wrap and the prefix of the AES-GCM
// associated data in new-api's v2 login envelope (common.DecryptPassword).
const passwordAAD = "password-v2"

// loginEncryptionKey reads the key a site seals login passwords with (GET
// /api/user/login/encryption-key); nil when the site takes them in plain text,
// which is also what a build without the route answers.
func (c *Client) loginEncryptionKey(ctx context.Context) (*loginKey, error) {
	sctx, cancel := context.WithTimeout(ctx, sessionTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(sctx, http.MethodGet, c.base+"/api/user/login/encryption-key", nil)
	if err != nil {
		return nil, err
	}
	// A deployment that serves its console elsewhere answers unknown routes
	// with a redirect to it: that is "no such route" too, not something to follow.
	client := *c.http
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("new-api encryption key: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode/100 == 3 {
		return nil, nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, sessionBodyLimit))
	if err != nil {
		return nil, fmt.Errorf("new-api encryption key: read body: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("new-api encryption key: HTTP %d", resp.StatusCode)
	}
	var env struct {
		Success bool `json:"success"`
		Data    struct {
			Enabled   bool   `json:"enabled"`
			Kid       string `json:"kid"`
			PublicKey string `json:"public_key"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil || !env.Success {
		return nil, errors.New("new-api encryption key: unexpected answer")
	}
	if !env.Data.Enabled {
		return nil, nil
	}
	block, _ := pem.Decode([]byte(env.Data.PublicKey))
	if block == nil || env.Data.Kid == "" {
		return nil, errors.New("new-api encryption key: the site's public key is unreadable")
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("new-api encryption key: %w", err)
	}
	pub, ok := parsed.(*rsa.PublicKey)
	if !ok {
		return nil, errors.New("new-api encryption key: the site's key is not RSA")
	}
	return &loginKey{kid: env.Data.Kid, pub: pub}, nil
}

// seal encrypts a login password the way new-api's DecryptPassword reads a v2
// envelope: a fresh AES-256 key wrapped with RSA-OAEP/SHA-256, the password
// sealed with AES-GCM under that key, "password-v2:<kid>" as associated data.
func (k loginKey) seal(password string) (string, error) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return "", err
	}
	wrapped, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, k.pub, key, []byte(passwordAAD))
	if err != nil {
		return "", fmt.Errorf("new-api login key: wrap: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nil, nonce, []byte(password), []byte(passwordAAD+":"+k.kid))
	b64 := base64.StdEncoding.EncodeToString
	return "v2." + b64(wrapped) + "." + b64(nonce) + "." + b64(sealed), nil
}

// envelope is new-api's response shape; business errors are usually
// HTTP 200 with success=false.
type envelope struct {
	Success bool            `json:"success"`
	Message string          `json:"message"`
	Code    string          `json:"code"` // the machine-readable reason of a refusal on builds that send one
	Data    json.RawMessage `json:"data"`
	Time    float64         `json:"time"`
}

// call performs a request and decodes the envelope. Request bodies are never
// included in errors. In login mode the dashboard JWT is attached, and a 401
// forces one re-login + retry (the JWT is short-lived and may have been
// revoked mid-flight).
func (c *Client) call(ctx context.Context, timeout time.Duration, method, path string, body any) (envelope, error) {
	env, err := c.callInner(ctx, timeout, method, path, body)
	return env, err
}

func (c *Client) callInner(ctx context.Context, timeout time.Duration, method, path string, body any) (envelope, error) {
	env, err := c.callOnce(ctx, timeout, method, path, body)
	if err != nil && c.loginMode && IsStatus(err, http.StatusUnauthorized) {
		c.loginMu.Lock()
		c.jwt = "" // 强制重登
		c.loginMu.Unlock()
		env, err = c.callOnce(ctx, timeout, method, path, body)
	}
	return env, err
}

func (c *Client) callOnce(ctx context.Context, timeout time.Duration, method, path string, body any) (envelope, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return envelope{}, err
		}
		rd = bytes.NewReader(b)
	}
	auth, err := c.authHeader(ctx)
	if err != nil {
		return envelope{}, err
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return envelope{}, err
	}
	req.Header.Set("Authorization", auth)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return envelope{}, fmt.Errorf("new-api %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return envelope{}, fmt.Errorf("new-api %s %s: read body: %w", method, path, err)
	}
	var env envelope
	jsonErr := json.Unmarshal(raw, &env)
	// What new-api says can quote an upstream, and it goes on to callers and the audit log.
	env.Message = MaskKeys(env.Message)
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		// What the site said, for an answer that carries no message: its
		// first bytes, keys hidden.
		msg := env.Message
		if jsonErr != nil || msg == "" {
			msg = MaskKeys(strings.TrimSpace(string(raw[:min(len(raw), 200)])))
		}
		if resp.StatusCode == http.StatusTooManyRequests {
			return envelope{}, &RateLimitedError{Method: method, Path: path, Msg: msg, RetryAfter: parseRetryAfter(resp)}
		}
		// A 4xx in new-api's own words is a refusal like success=false, a token without the scope for one.
		if resp.StatusCode/100 == 4 && jsonErr == nil && env.Message != "" {
			return envelope{}, &Rejected{Method: method, Path: path, Message: env.Message, Status: resp.StatusCode, Code: env.Code}
		}
		return envelope{}, &StatusError{Method: method, Path: path, Status: resp.StatusCode, Msg: msg}
	}
	if jsonErr != nil {
		return envelope{}, fmt.Errorf("new-api %s %s: invalid JSON response: %w", method, path, jsonErr)
	}
	return env, nil
}

// parseRetryAfter reads the Retry-After header (whole seconds; 0 when absent
// or unparsable) — the one format the branch's rate-limit answers emit.
func parseRetryAfter(resp *http.Response) time.Duration {
	ra := strings.TrimSpace(resp.Header.Get("Retry-After"))
	if ra == "" {
		return 0
	}
	if secs, err := strconv.Atoi(ra); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	return 0
}

// StatusError is any other non-2xx answer: not a rate limit, not new-api's
// own refusal with a message (a 5xx, a 401 whose body did not decode, a
// redirect the client did not follow). The status is typed so callers sort
// by it rather than by matching the text.
type StatusError struct {
	Method, Path string
	Status       int
	Msg          string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("new-api %s %s: HTTP %d: %s", e.Method, e.Path, e.Status, e.Msg)
}

// StatusOf answers the HTTP status an error carries, 0 when it carries none
// (a transport failure, a decoded business refusal). It reads through
// wrapping, so a caller that only has a joined or annotated error still sees
// the status.
func StatusOf(err error) int {
	var se *StatusError
	if errors.As(err, &se) {
		return se.Status
	}
	var rl *RateLimitedError
	if errors.As(err, &rl) {
		return http.StatusTooManyRequests
	}
	var rej *Rejected
	if errors.As(err, &rej) {
		return rej.Status
	}
	return 0
}

// IsStatus reports whether err carries that HTTP status (see StatusOf).
func IsStatus(err error, status int) bool { return StatusOf(err) == status }

// RateLimitedError carries upstream new-api's HTTP 429 along with its exact
// Retry-After header duration (when present) so callers back off precisely
// instead of guessing a fixed sleep.
type RateLimitedError struct {
	Method, Path, Msg string
	RetryAfter        time.Duration
}

func (e *RateLimitedError) Error() string {
	return fmt.Sprintf("new-api %s %s: HTTP 429: %s", e.Method, e.Path, e.Msg)
}

// Rejected is new-api's explicit business failure (success=false or a 4xx with
// its message, then in Status): the request was processed and refused, unlike
// transport errors or timeouts.
type Rejected struct {
	Method, Path, Message string
	Status                int
	// Code is the machine-readable reason on builds that send one
	// (AUTH_INSUFFICIENT_PRIVILEGE, SECURITY_PROOF_REQUIRED…); "" otherwise.
	Code string
}

func (e *Rejected) Error() string {
	if e.Status != 0 {
		return fmt.Sprintf("new-api %s %s: HTTP %d: %s", e.Method, e.Path, e.Status, e.Message)
	}
	return fmt.Sprintf("new-api %s %s: %s", e.Method, e.Path, e.Message)
}

// do is call plus treating success=false as a *Rejected error.
func (c *Client) do(ctx context.Context, method, path string, body any) (envelope, error) {
	return c.doWithin(ctx, callTimeout, method, path, body)
}

// doWithin is do with its own per-call timeout (the data reads outlast the
// call timeout: a 29-day usage aggregate can take the site a while).
func (c *Client) doWithin(ctx context.Context, timeout time.Duration, method, path string, body any) (envelope, error) {
	env, err := c.call(ctx, timeout, method, path, body)
	if err != nil {
		return env, err
	}
	if !env.Success {
		return env, &Rejected{Method: method, Path: path, Message: env.Message, Code: env.Code}
	}
	return env, nil
}

// Ping verifies the credential can read channels——两种平台类型通用的探测：
// 推送渠道是站点凭据的最终用途，读渠道都不行就谈不上对接。
func (c *Client) Ping(ctx context.Context) error {
	_, err := c.do(ctx, http.MethodGet, "/api/channel/?p=1&page_size=1", nil)
	return err
}

// PingAuth verifies the credential authenticates via the lightest authed
// read（GET /api/user/self，登录账号自身资料，不沾任何可选模块的语义）：
// 站点未勾「渠道读取」模块时的保存探测——读渠道不在启用范围，凭据验证
// 收敛到认证本身。
func (c *Client) PingAuth(ctx context.Context) error {
	_, err := c.do(ctx, http.MethodGet, "/api/user/self", nil)
	return err
}

// Groups lists the group names the account can attach channels to——推送规
// 则的上游分组选项来源：**只要「该账号可用的分组」**（2026-12-11 用户口径
// 统一：不取站点全量）。GET /api/user/self/groups（profile:read scope，
// 几乎必有；返回「可以访问此渠道的用户组」map 组名 → {ratio,desc}，取键
// 名）。渠道的 group 只有命中其中之一才会被路由——账号可路由的组正是推
// 送语义的准确边界。
func (c *Client) Groups(ctx context.Context) ([]string, error) {
	return c.groupsUsable(ctx)
}

// groupsUsable 是账号可用分组：GET /api/user/self/groups（profile:read
// scope）。
func (c *Client) groupsUsable(ctx context.Context) ([]string, error) {
	env, err := c.do(ctx, http.MethodGet, "/api/user/self/groups", nil)
	if err != nil {
		return nil, err
	}
	var usable map[string]json.RawMessage
	if err := json.Unmarshal(env.Data, &usable); err != nil || usable == nil {
		return nil, fmt.Errorf("new-api /api/user/self/groups: invalid data")
	}
	groups := make([]string, 0, len(usable))
	for name := range usable {
		groups = append(groups, name)
	}
	slices.Sort(groups)
	return groups, nil
}

// UserModels 列出站点登录账号可用的模型名（new-api /api/user/models，
// 按账号可用分组的启用模型聚合）——推送规则「模型明细」与折扣的取数来源，
// 实时反映站点侧的模型面。
func (c *Client) UserModels(ctx context.Context) ([]string, error) {
	env, err := c.do(ctx, http.MethodGet, "/api/user/models", nil)
	if err != nil {
		return nil, err
	}
	var models []string
	if err := json.Unmarshal(env.Data, &models); err != nil || models == nil {
		return nil, fmt.Errorf("new-api /api/user/models: invalid data")
	}
	slices.Sort(models)
	return models, nil
}

const (
	hidden = "••••" // the page's own stand-in for hidden values
	// keyChar is what a key is made of: printable ASCII without quotes or
	// backslashes, so quoted JSON around a key and text in another script end it.
	keyChar = `[^\x00-\x20\x7f-\x{10FFFF}"'\\]`
)

// quotedKey matches what upstream errors quote of an API key, masked or not.
var quotedKey = regexp.MustCompile(
	`(?:\b|\\[bfnrt]|\\u[0-9a-fA-F]{4})(?:` +
		`(?:sk[-_]|rk[-_]|gsk_|nap_|ptl_)[-*.\w]{5,}[-*\w]` +
		`|(?:xai-|pplx-|hf_|r8_|fw_|jina_)[A-Za-z0-9]{20}[-\w]*` +
		`|AIza[-\w]{10,}` +
		`|eyJ[-\w]+(?:\.[-\w]+)+` +
		`|(?i:bearer\s+)` + keyChar + `*(?:[-0-9#$%&*+/=@^_|~]|[.,:;!?)\]}>][A-Za-z0-9])` + keyChar + `*` +
		`)` +
		`|((?i:(?:api|access|secret)[-_]?key|(?:access|refresh|auth)[-_]?token|(?:api|app|client)[-_]?secret|api key provided|[?&](?:key|token))` +
		`[\\"']*\s*[:=]\s*[\\"']*)[^\x00-\x20\x7f-\x{10FFFF}"'\\,;&<>(){}\[\]]+`)

// MaskKeys hides the API keys that text from new-api or an upstream quotes,
// so site answers can sit in logs and audit rows without leaking secrets.
func MaskKeys(s string) string {
	return quotedKey.ReplaceAllString(s, "${1}"+hidden)
}
