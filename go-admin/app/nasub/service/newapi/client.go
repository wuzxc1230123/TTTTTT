package newapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The management API client of a pool. Writes go through it under the PAT;
// with the direct database reads cut (design doc D6), it and the log export
// below are a pool's only channels to its new-api.
//
// Migrated unchanged from new-api-sub internal/newapi/client.go.

const (
	callTimeout   = 20 * time.Second
	createTimeout = 60 * time.Second // a batch inserts one channel per key with its abilities
	testTimeout   = 90 * time.Second
	dataTimeout   = 60 * time.Second // fetch_models waits for the upstream
	// clientTimeout is the per-client safety net above the largest per-call
	// timeout (export); every call still carries its own shorter ctx deadline.
	clientTimeout = 130 * time.Second

	// refreshCookieName 是该 new-api 分支的刷新令牌 cookie 名(登录/刷新
	// 响应都会 Set-Cookie,且每次刷新轮换新值)。
	refreshCookieName = "new_api_refresh"

	// sessionTimeout 是 login/refresh 自带的兜底 deadline。会话链在 loginMu
	// 锁内跑网络 IO，持锁最坏时长由此封顶；调用方一般已带更紧的分级
	// deadline（call/data 等），这里只兜未设的那一路。
	sessionTimeout = 20 * time.Second

	// sessionBodyLimit 是会话端点响应的读入上限（login/refresh 的信封很小）。
	sessionBodyLimit = 1 << 20
)

// proxyTransport is the one dialing rule every outbound client shares: the
// per-request proxy from the context (WithProxy) when a call carries one, the
// environment default otherwise — and idle pools sized for concurrent work
// (the transport's defaults, MaxIdleConnsPerHost 2, would tear down and
// re-handshake most connections the moment several calls of a pool run side
// by side).
func proxyTransport() *http.Transport {
	return &http.Transport{
		Proxy: func(req *http.Request) (*url.URL, error) {
			if p, ok := req.Context().Value(proxyCtxKey{}).(*url.URL); ok && p != nil {
				return p, nil
			}
			return http.ProxyFromEnvironment(req)
		},
		MaxIdleConns:          256,
		MaxIdleConnsPerHost:   64,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
		ForceAttemptHTTP2:     true,
	}
}

// parseRetryAfter reads the Retry-After header (whole seconds; 0 when absent
// or unparsable) — the one format the branch's rate-limit answers emit. Shared
// by the envelope path and the log-export stream so callers back off on the
// site's own word in both.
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

// sessionEnv is the login/refresh response envelope: the two ends of the
// access-token renewal chain share one shape.
type sessionEnv struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    struct {
		AccessToken string `json:"access_token"`
		// RequireVerification:登录被站点的两步验证拦下(站点要先过一次交互式
		// 二次验证才发 token),此时没有 access token。
		RequireVerification bool  `json:"require_verification"`
		AccessExpiresAt     int64 `json:"access_expires_at"`
		Session             struct {
			SID string `json:"sid"`
		} `json:"session"`
	} `json:"data"`
}

type Client struct {
	base       string
	pat        string
	loginMode  bool
	loginUser  string
	loginPass  string
	loginMu    sync.Mutex
	jwt        string
	jwtExpires int64
	// 刷新令牌与会话 id(定制分支):access JWT 15 分钟过期,凭
	// POST /api/user/auth/refresh(Cookie new_api_refresh + X-Auth-Session)
	// 在同一登录会话内换新 access —— 不再每 15 分钟产生一个新登录会话,
	// 不再累积撞上站点的 AUTH_SESSION_LIMIT。
	refreshCookie string
	sessionSID    string
	// loginBlockedUntil:完整登录撞上站点的会话数上限(AUTH_SESSION_LIMIT,
	// HTTP 409)后的退避 deadline —— 站点会话 30 天才过期,上限满了之后
	// 每分钟照旧重试只是空转,退避一分钟让恢复可感知。
	loginBlockedUntil int64
	// store:登录会话的外部持久化(连接层密封后存站点行,见
	// SessionStore)——进程重启/重建容器后同一会话经刷新链接续。
	store *SessionStore
	http  *http.Client
}

// splitCredential classifies the PAT field: "user:password" enables the
// dashboard-login credential mode (new-api 部署只授管理员账号时), anything
// else stays a PAT (nap_/sk-/legacy 串均不含冒号).
func splitCredential(pat string) (user, pass string, loginMode bool) {
	user, pass, found := strings.Cut(pat, ":")
	if !found || user == "" || pass == "" {
		return pat, "", false
	}
	return user, pass, true
}

// proxyCtxKey carries a per-call egress proxy inside a request context: the
// shared pool client's transport reads it and dials through that proxy
// instead of the environment default, so one pool's login session serves
// per-channel egress without a client per proxy.
type proxyCtxKey struct{}

// WithProxy attaches an egress proxy address to the context of one call (or
// a batch of them). Every scheme the transport dials natively is accepted —
// http/https (CONNECT) and socks5/socks5h (h = resolve DNS through the
// proxy), with or without credentials.
func WithProxy(ctx context.Context, raw string) (context.Context, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || !slices.Contains([]string{"http", "https", "socks5", "socks5h"}, u.Scheme) {
		return ctx, errors.New("代理地址须为 http(s):// 或 socks5(h)://host:port（可含账号密码）")
	}
	return context.WithValue(ctx, proxyCtxKey{}, u), nil
}

// NewClient keeps a connection pool sized for concurrent work against one
// new-api: the transport's defaults (MaxIdleConnsPerHost 2) would otherwise
// tear down and re-handshake most connections the moment several calls of a
// pool run side by side. The transport honors a per-request proxy from the
// context (WithProxy) — the environment default applies when a call carries
// none.
func NewClient(baseURL, pat string) *Client {
	user, pass, loginMode := splitCredential(pat)
	c := &Client{base: strings.TrimRight(baseURL, "/"), pat: pat,
		loginMode: loginMode, loginUser: user, loginPass: pass,
		http: &http.Client{
			Timeout:   clientTimeout,
			Transport: proxyTransport(),
		}}
	return c
}

// WhoAmI resolves the username our credential acts as on the site — the
// service identity the audit rows carry for our own pushes (失联归因的锚).
// Best-effort by contract: a site that refuses or answers oddly returns an
// error and the caller degrades to unknown attribution.
func (c *Client) WhoAmI(ctx context.Context) (string, error) {
	env, err := c.do(ctx, http.MethodGet, "/api/user/self", nil)
	if err != nil {
		return "", err
	}
	var u struct {
		Username string `json:"username"`
	}
	if err := json.Unmarshal(env.Data, &u); err != nil {
		return "", fmt.Errorf("new-api GET /api/user/self: unexpected data: %w", err)
	}
	return strings.TrimSpace(u.Username), nil
}

// IdentityHint answers the login-mode username without a round trip: the
// dashboard credential's user part is exactly who the site's audit rows name
// for our pushes. PAT mode answers "" — there the identity needs WhoAmI.
func (c *Client) IdentityHint() string {
	if c.loginMode {
		return c.loginUser
	}
	return ""
}

// ChannelInput is the channel object of POST /api/channel/.
type ChannelInput struct {
	Type     int    `json:"type"`
	Key      string `json:"key"`
	Name     string `json:"name"`
	BaseURL  string `json:"base_url"`
	Models   string `json:"models"`
	Group    string `json:"group"`
	Priority int64  `json:"priority"`
	Weight   int    `json:"weight"`
	Status   int    `json:"status"`
	Remark   string `json:"remark"`
	Extra
}

// CreateRequest is the body of POST /api/channel/ (AddChannelRequest in
// new-api). Mode is single, batch (one channel per key line) or
// multi_to_single (one channel holding all key lines, using MultiKeyMode).
type CreateRequest struct {
	Mode         string       `json:"mode"`
	MultiKeyMode string       `json:"multi_key_mode,omitempty"`
	Channel      ChannelInput `json:"channel"`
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

// authHeader answers the Authorization header value: the PAT as-is in PAT
// mode, or the cached dashboard JWT in login mode (logging in / refreshing
// when missing or near expiry).
func (c *Client) authHeader(ctx context.Context) (string, error) {
	if !c.loginMode {
		return "Bearer " + c.pat, nil
	}
	c.loginMu.Lock()
	defer c.loginMu.Unlock()
	const skew = 120 * time.Second
	if c.jwt != "" && time.Now().Add(skew).Unix() < c.jwtExpires {
		return "Bearer " + c.jwt, nil
	}
	// access 已过期:优先用刷新令牌在同一登录会话内换新 access(不新建
	// 登录会话,不累积撞站点的 AUTH_SESSION_LIMIT);刷新前先读一次持久化
	// 的会话,捡起其他副本刚轮换的最新 cookie(轮换链竞争的自愈);刷新失败
	// (会话被站点清理/轮换链断裂)才回落完整登录。
	if c.refreshCookie != "" {
		c.loadSessionLocked()
		if err := c.refreshSession(ctx); err == nil {
			return "Bearer " + c.jwt, nil
		}
		c.refreshCookie, c.sessionSID = "", ""
	}
	if time.Now().Unix() < c.loginBlockedUntil {
		return "", fmt.Errorf("new-api 登录会话数达站点上限，%d 秒后自动重试", c.loginBlockedUntil-time.Now().Unix())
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
	// 站点的并发会话数上限(AUTH_SESSION_LIMIT,HTTP 409):登录本身没有
	// 产生会话,退避一分钟再试——连接器每分钟一个节拍,不退避就是每分钟
	// 一次同样的撞墙,日志被刷满而站点侧毫无进展。
	if resp.StatusCode == http.StatusConflict || strings.Contains(env.Message, "AUTH_SESSION_LIMIT") {
		c.loginBlockedUntil = time.Now().Add(60 * time.Second).Unix()
		return "", fmt.Errorf("new-api 登录会话数达站点上限，60 秒后自动重试")
	}
	if !env.Success {
		return "", fmt.Errorf("new-api 登录被拒绝：%s", MaskKeys(env.Message))
	}
	if env.Data.AccessToken == "" {
		// 站点答了 success 却没发 access token：账号开了两步验证，站点要的是
		// 一次交互式的二次验证（验证码/Passkey），服务器间的账号密码登录给不出。
		if env.Data.RequireVerification {
			return "", errors.New("new-api 该账号开启了两步验证，账号密码无法完成登录，请改用系统访问令牌（PAT）")
		}
		return "", errors.New("new-api 登录被拒绝：站点未返回 access token")
	}
	c.jwt = env.Data.AccessToken
	c.jwtExpires = env.Data.AccessExpiresAt
	if c.jwtExpires == 0 { // 响应缺字段的分支兜底:JWT 自带 exp
		c.jwtExpires = jwtExpClaim(c.jwt)
	}
	if env.Data.Session.SID != "" {
		c.sessionSID = env.Data.Session.SID
	}
	c.saveSessionLocked()
	return "Bearer " + c.jwt, nil
}

// SessionStore persists the login session outside the process. JSON in, JSON
// out — the transport stays dumb; the caller seals at rest (the connection
// layer stores it under the pool's own subkey, same as its credentials).
// The site caps concurrent login sessions per user and only expires them
// after 30 days, so every full login is permanent for a month: a persistent
// session keeps process restarts — which used to orphan the in-memory cookie
// and force a fresh login per restart — on the same session via the refresh
// chain.
type SessionStore struct {
	Load func() (string, bool) // the stored session JSON; ok=false = none yet
	Save func(json string) error
}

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
	// 只要求刷新链在(RefreshCookie + SID):access 的 Expires 是 15 分钟的
	// 短 TTL,过期不代表会话过期——refresh 会换新 access。用它当恢复的
	// 门槛曾让每一次静默一夜的启动都丢链回落完整登录(会话 30 天不释放,
	// 累积撞上限)。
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
		log.Printf("newapi client: persist login session: %v", err)
	}
}

// RenewSession refreshes the login session before its access token lapses —
// the worker's session-renew pass calls it on its own rhythm, so the site
// sees the session alive even when no channel traffic flows (its sessions
// expire by age, and the refresh chain is what keeps the SAME session alive
// instead of minting a new one per expiration).
func (c *Client) RenewSession(ctx context.Context) error {
	if !c.loginMode {
		return nil
	}
	c.loginMu.Lock()
	defer c.loginMu.Unlock()
	const skew = 5 * time.Minute
	if c.refreshCookie == "" {
		return nil // never logged in: nothing to renew (first call logs in lazily)
	}
	if c.jwt != "" && time.Now().Add(skew).Unix() < c.jwtExpires {
		return nil // access still fresh; the lazy path renews on demand
	}
	c.loadSessionLocked() // pick up a sibling replica's rotated cookie first
	if err := c.refreshSession(ctx); err != nil {
		return err
	}
	c.saveSessionLocked()
	return nil
}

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
		// HTTPS 部署的站点对 cookie 类端点(refresh/logout)开启来源校验
		// (SessionCookieOriginGuard):请求必须携带与站点一致的 Origin。这里
		// 的调用是代表站点前端的连接器发起的服务器间请求,自述来源为站点自身
		// 地址——与浏览器同源请求等价;不带则整条登录会话链在 15 分钟后断掉
		// (真机 18.139 部署即此形)。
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
	c.saveSessionLocked()        // 轮换后的新 cookie 落库:重启/其他副本接续同一会话
	return nil
}

// postSession sends one request of the login/refresh chain and decodes its
// envelope — the one place the two ends share: the session timeout (which
// also caps how long authHeader holds loginMu), the bounded read, the decode.
// what names the call in errors ("login" / "refresh"); prepare sets the
// call's own headers. The response comes back for what only the caller can
// do with it (the rotated cookie, the session-limit 409). The session chain
// does not enter the breaker (it never did): a site whose business calls
// tripped it must still be asked to renew an expired credential.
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

// call performs a request and decodes the envelope. Request bodies (which
// may contain channel keys) are never included in errors. In login mode the
// dashboard JWT is attached, and a 401 forces one re-login + retry (the JWT
// is short-lived and may have been revoked mid-flight).
//
// The whole call runs under the pool's circuit breaker: a site failing
// systematically (down, sustained 429s, timeouts) opens the breaker and calls
// stop leaving the process until a half-open probe proves recovery.
func (c *Client) call(ctx context.Context, timeout time.Duration, method, path string, body any) (envelope, error) {
	entry, blkErr := c.breakerEnter()
	if blkErr != nil {
		return envelope{}, blkErr
	}
	env, err := c.callInner(ctx, timeout, method, path, body)
	if entry != nil {
		breakerTrace(entry, err)
		entry.Exit()
	}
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
		// A 4xx in new-api's own words is a refusal like success=false, a PAT without the scope for one.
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
// (a transport failure, the breaker, a decoded business refusal). It reads
// through wrapping, so a caller that only has a joined or annotated error
// still sees the status — the typed form of the text matching that used to
// be repeated at every call site ("HTTP 401", "HTTP 429").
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

// Status returns quota_per_unit from the public /api/status.
func (c *Client) Status(ctx context.Context) (float64, error) {
	env, err := c.do(ctx, http.MethodGet, "/api/status", nil)
	if err != nil {
		return 0, err
	}
	var data struct {
		QuotaPerUnit float64 `json:"quota_per_unit"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil || data.QuotaPerUnit <= 0 {
		return 0, fmt.Errorf("new-api /api/status: missing quota_per_unit")
	}
	return data.QuotaPerUnit, nil
}

// Ping verifies the PAT can read channels.
func (c *Client) Ping(ctx context.Context) error {
	_, err := c.do(ctx, http.MethodGet, "/api/channel/?p=1&page_size=1", nil)
	return err
}

// Groups lists the group names the remote new-api knows — the keys of its
// group ratio table, the admin route its own channel form's group picker
// reads. A channel's group only routes when it is one of these.
func (c *Client) Groups(ctx context.Context) ([]string, error) {
	env, err := c.do(ctx, http.MethodGet, "/api/group/", nil)
	if err != nil {
		return nil, err
	}
	var groups []string
	if err := json.Unmarshal(env.Data, &groups); err != nil || groups == nil {
		return nil, fmt.Errorf("new-api /api/group/: invalid data")
	}
	slices.Sort(groups)
	return groups, nil
}

// CreateChannel adds channels and returns their new-api ids. No ids with a
// nil error means new-api accepted the request but did not say which ids it
// used (released versions up to at least v1.0.0-rc.47 do not); the caller
// must look them up. A *Rejected error means nothing was created; any other
// error leaves the outcome unknown.

// sameHost reports whether raw points at the pool's own address (scheme
// ignored, trailing slash trimmed, case-insensitive) — a channel whose
// base_url is the pool itself must be pushed with an empty base_url, which
// new-api reads as "this machine".
func (c *Client) sameHost(raw string) bool {
	trim := func(s string) string {
		s = strings.TrimSpace(strings.TrimRight(strings.TrimSpace(s), "/"))
		return strings.ToLower(strings.TrimPrefix(strings.TrimPrefix(s, "https://"), "http://"))
	}
	return trim(raw) == trim(c.base)
}

func (c *Client) CreateChannel(ctx context.Context, req CreateRequest) ([]int, error) {
	// 渠道 base_url 指向站点自身（同主机）时置空：远端 new-api 对自指地址
	// 的防环校验会拒绝（渠道配置不受接收平台支持），而 base_url 留空正是
	// new-api "使用本机" 的标准语义——站点渠道本就回指站点自身。
	if ch := req.Channel; ch.BaseURL != "" && c.sameHost(ch.BaseURL) {
		req.Channel.BaseURL = ""
	}
	env, err := c.doWithin(ctx, createTimeout, http.MethodPost, "/api/channel/", req)
	if err != nil {
		return nil, err
	}
	var data struct {
		IDs []int `json:"ids"`
		ID  int   `json:"id"`
	}
	// 老版本部署的创建响应 data 字段缺失(空字节):Unmarshal 会报错,但
	// 渠道可能已建成功——不能在此提前放弃,交给下面的按名找回兜底。
	_ = json.Unmarshal(env.Data, &data)
	if len(data.IDs) == 0 && data.ID > 0 {
		return []int{data.ID}, nil
	}
	if len(data.IDs) == 0 && req.Channel.Name != "" {
		// 老版本 new-api 的创建响应不回包渠道 id（真机：18.139 部署的版本
		// 响应 data 为空），但渠道本身已建成功——不找回就同步报错，重试还
		// 会重复建。推送名（标识-日期-时间-随机码）含时间戳与随机数，全局
		// 唯一；站点的渠道搜索接口按 name 精确命中（LIKE %name%，唯一名即
		// 唯一行），一次点查完成找回，与翻页和站点渠道总量无关。仍找不到 =
		// 渠道真没建成，返回空交由调用方报错。
		rows, serr := c.searchChannelsByKeyword(ctx, req.Channel.Name)
		if serr != nil {
			log.Printf("nasub create: id-less response, search by name %q failed: %v", req.Channel.Name, serr)
		} else {
			// 站点可能给渠道名加自己的前缀(真机 18.139: xiaoqi-16-),包含匹配——
			// pushName 的时间戳+随机数段仍保证唯一性。
			found := namedAs(rows, req.Channel.Name)
			log.Printf("nasub create: id-less response, search by name %q: %d rows, matched %v", req.Channel.Name, len(rows), found)
			if len(found) > 0 {
				return found, nil
			}
		}
	}
	return data.IDs, nil
}

// FindChannelByName finds a channel by its (unique) push name — the read-back
// that turns an ambiguous push (timeout / 5xx / dropped connection) into
// either a success or a confirmed failure. Sites may prefix channel names
// with their own tag（真机 18.139: "xiaoqi-16-"）, so the match is containment
// on the unique timestamp+random segment, same as CreateChannel's id-less
// recovery.
func (c *Client) FindChannelByName(ctx context.Context, name string) (int, bool, error) {
	rows, err := c.searchChannelsByKeyword(ctx, name)
	if err != nil {
		return 0, false, err
	}
	if found := namedAs(rows, name); len(found) > 0 {
		return found[0], true, nil
	}
	return 0, false, nil
}

// NameLookupAPI is answered by pool clients that can point-lookup a channel
// by its push name — the optional capability create's read-back path uses.
type NameLookupAPI interface {
	FindChannelByName(ctx context.Context, name string) (id int, found bool, err error)
}

// IsConfirmedRejection reports whether err is the site refusing the request
// outright (HTTP 4xx): whatever it was for cannot have taken effect, so no
// read-back is needed. A timeout, a 5xx or a dropped connection is an UNKNOWN
// outcome — the work may have been done.
func IsConfirmedRejection(err error) bool {
	var rej *Rejected
	if errors.As(err, &rej) && rej.Status >= 400 && rej.Status < 500 {
		return true
	}
	return false
}

// searchChannelsByKeyword asks the pool's channel search endpoint for every
// channel matching keyword (id, name, key or base_url LIKE). It is the
// back-compat path of CreateChannel: old deployments answer a create with no
// id, and the unique push name turns this endpoint into a point lookup.
func (c *Client) searchChannelsByKeyword(ctx context.Context, keyword string) ([]ListedChannel, error) {
	path := "/api/channel/search?keyword=" + url.QueryEscape(keyword) + "&id_sort=true"
	env, err := c.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	// 两种版本形状由 decodeSearch 判形读取（对象 {items,total} 或裸数组）。
	rows, _, err := decodeSearch(env.Data)
	return rows, err
}

// namedAs picks the rows whose name carries the unique push name. Sites may
// prefix channel names with their own tag（真机 18.139: "xiaoqi-16-"）, so the
// match is containment on the unique timestamp+random segment.
func namedAs(rows []ListedChannel, name string) []int {
	var found []int
	for i := range rows {
		if strings.Contains(rows[i].Name, name) {
			found = append(found, rows[i].ID)
		}
	}
	return found
}

// Data returns the data of a new-api response as it came. A response without
// any is an error: the caller would pass on an empty answer as if it were one.
func (c *Client) Data(ctx context.Context, method, path string, body any) (json.RawMessage, error) {
	env, err := c.doWithin(ctx, dataTimeout, method, path, body)
	if err != nil {
		return nil, err
	}
	if len(env.Data) == 0 {
		return nil, fmt.Errorf("new-api %s %s: response has no data", method, path)
	}
	return env.Data, nil
}

// UpdateChannel changes a channel's name and models; nothing else. new-api's
// PUT writes every non-zero field it is sent, the key and base URL too, and
// the PAT's scope does not limit that: this fixed body does.
func (c *Client) UpdateChannel(ctx context.Context, id int, name, models string) error {
	_, err := c.do(ctx, http.MethodPut, "/api/channel/", struct {
		ID     int    `json:"id"`
		Name   string `json:"name"`
		Models string `json:"models"`
	}{id, name, models})
	return err
}

// SetKey patches a channel: the key only when non-empty, the extra fields
// (other/settings/openai_organization/base_url) only when their strings are
// non-empty — new-api's update is a patch (absent fields keep their values),
// so a key-only edit cannot wipe the type config and vice versa. The current
// name/models ride along as before. `setting` is the one exception: it is
// always carried, empty included — a cleared egress proxy must reach the
// site as an explicit "", because an omitted setting keeps the remote's
// (stale proxy included).
func (c *Client) SetKey(ctx context.Context, id int, key, name, models string, extra Extra) error {
	setting := extra.Setting // shadowed below: rendered from the outer field
	_, err := c.do(ctx, http.MethodPut, "/api/channel/", struct {
		ID      int     `json:"id"`
		Name    string  `json:"name"`
		Models  string  `json:"models"`
		Key     string  `json:"key,omitempty"`
		Setting *string `json:"setting"`
		Extra
	}{id, name, models, key, &setting, extra})
	return err
}

// DeleteChannel is idempotent: new-api does not fail on a missing id.
func (c *Client) DeleteChannel(ctx context.Context, id int) error {
	_, err := c.do(ctx, http.MethodDelete, fmt.Sprintf("/api/channel/%d", id), nil)
	return err
}

// SetStatus sets 1 (enabled) or 2 (manually disabled). changed is new-api's
// answer, false when the channel already had that status but also, with
// success=true, when its memory cache has not learned a new channel yet and
// nothing happened.
func (c *Client) SetStatus(ctx context.Context, id, status int) (changed bool, err error) {
	path := fmt.Sprintf("/api/channel/%d/status", id)
	env, err := c.do(ctx, http.MethodPost, path, map[string]int{"status": status})
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal(env.Data, &changed); err != nil {
		return false, fmt.Errorf("new-api POST %s: unexpected data: %w", path, err)
	}
	return changed, nil
}

// BatchSetStatus updates up to ~100 channels' status in one upstream call via
// POST /api/channel/status/batch, triggering only a single InitChannelCache()
// on new-api instead of one per channel.
//
// The site applies the batch id by id and answers only how many it changed —
// an id it did nothing for (a channel its memory cache has not learned yet
// answers success and stays as it was) is not an error. The answer is that
// count, or -1 when the site's build does not say: the caller tells a fully
// applied batch from one that may have skipped ids (drainStatusBatch).
func (c *Client) BatchSetStatus(ctx context.Context, ids []int, status int) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	env, err := c.do(ctx, http.MethodPost, "/api/channel/status/batch", struct {
		IDs    []int `json:"ids"`
		Status int   `json:"status"`
	}{IDs: ids, Status: status})
	if err != nil {
		return 0, err
	}
	changed, err := batchChanged(env.Data)
	if err != nil {
		return 0, fmt.Errorf("new-api POST /api/channel/status/batch: unexpected data: %w", err)
	}
	return changed, nil
}

// batchChanged reads the status batch's answer: how many channels the site
// changed. new-api answers a bare number; a build that wraps it in an object
// answers {changed} — or {count} when it only counts what it touched; a build
// that says nothing answers -1.
func batchChanged(raw json.RawMessage) (int, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return -1, nil
	}
	if raw[0] == '{' {
		var data struct {
			Changed *int `json:"changed"`
			Count   *int `json:"count"`
		}
		if err := json.Unmarshal(raw, &data); err != nil {
			return 0, err
		}
		switch {
		case data.Changed != nil:
			return *data.Changed, nil
		case data.Count != nil:
			return *data.Count, nil
		}
		return -1, nil
	}
	var n int
	if err := json.Unmarshal(raw, &n); err != nil {
		return 0, err
	}
	return n, nil
}

// TestOptions are the optional parameters of a channel test.
type TestOptions struct {
	Model        string `json:"model"`
	EndpointType string `json:"endpoint_type"`
	Stream       bool   `json:"stream"`
}

// TestChannel runs new-api's channel test. A failed test (success=false)
// is a result, not an error.
func (c *Client) TestChannel(ctx context.Context, id int, opts TestOptions) (ok bool, msg string, secs float64, err error) {
	q := url.Values{}
	if opts.Model != "" {
		q.Set("model", opts.Model)
	}
	if opts.EndpointType != "" {
		q.Set("endpoint_type", opts.EndpointType)
	}
	if opts.Stream {
		q.Set("stream", "true")
	}
	path := fmt.Sprintf("/api/channel/test/%d", id)
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	env, err := c.call(ctx, testTimeout, http.MethodGet, path, nil)
	if err != nil {
		return false, "", 0, err
	}
	return env.Success, env.Message, env.Time, nil
}

// KeyStatus is one key of a multi-key channel as new-api reports it. new-api
// also sends the first characters of the key (key_preview); there is no field
// for them, so they are dropped while decoding.
type KeyStatus struct {
	Index        int    `json:"index"`
	Status       int    `json:"status"` // 1 enabled, 2 manually disabled, 3 automatically disabled
	DisabledTime int64  `json:"disabled_time"`
	Reason       string `json:"reason"`
}

// keyActions are the multi-key actions this system may send. new-api's others
// delete keys or switch all of them at once.
var keyActions = []string{"get_key_status", "enable_key", "disable_key"}

type keyRequest struct {
	ChannelID int    `json:"channel_id"`
	Action    string `json:"action"`
	KeyIndex  *int   `json:"key_index,omitempty"`
	Page      int    `json:"page,omitempty"`
	PageSize  int    `json:"page_size,omitempty"`
}

const keyPageSize = 500

func (c *Client) manageKeys(ctx context.Context, req keyRequest) (envelope, error) {
	if !slices.Contains(keyActions, req.Action) {
		return envelope{}, fmt.Errorf("multi-key action %q is not allowed", req.Action)
	}
	return c.do(ctx, http.MethodPost, "/api/channel/multi_key/manage", req)
}

// KeyStatuses returns every key of a multi-key channel in index order.
func (c *Client) KeyStatuses(ctx context.Context, channelID int) ([]KeyStatus, error) {
	var out []KeyStatus
	for page := 1; ; page++ {
		env, err := c.manageKeys(ctx, keyRequest{ChannelID: channelID, Action: "get_key_status", Page: page, PageSize: keyPageSize})
		if err != nil {
			return nil, err
		}
		var data struct {
			Keys       []KeyStatus `json:"keys"`
			TotalPages int         `json:"total_pages"`
		}
		if err := json.Unmarshal(env.Data, &data); err != nil {
			return nil, fmt.Errorf("new-api multi-key status of channel %d: %w", channelID, err)
		}
		for _, k := range data.Keys {
			// new-api clamps a page past the end to the last one; the keys may also change between pages.
			if k.Index != len(out) {
				return nil, fmt.Errorf("new-api multi-key status of channel %d: key %d out of order, the key list changed while reading", channelID, k.Index)
			}
			k.Reason = MaskKeys(k.Reason) // why new-api disabled it can quote the upstream
			out = append(out, k)
		}
		if page >= data.TotalPages || len(data.Keys) == 0 {
			return out, nil
		}
	}
}

// SetKeyEnabled enables or manually disables one key of a multi-key channel.
func (c *Client) SetKeyEnabled(ctx context.Context, channelID, index int, enabled bool) error {
	action := "disable_key"
	if enabled {
		action = "enable_key"
	}
	_, err := c.manageKeys(ctx, keyRequest{ChannelID: channelID, Action: action, KeyIndex: &index})
	return err
}

// ListedChannel is a channel of new-api's channel list, with its remark.
type ListedChannel struct {
	Channel
	Remark string `json:"remark"`
}

// ChannelPageSize is how many channels a page of RecentChannels holds.
const ChannelPageSize = 100

// RecentChannels returns page (from 1) of new-api's channels, newest id first,
// and how many there are in all.
func (c *Client) RecentChannels(ctx context.Context, page int) ([]ListedChannel, int, error) {
	return c.listChannels(ctx, fmt.Sprintf("/api/channel/?p=%d&page_size=%d&id_sort=true", page, ChannelPageSize))
}

// RecentEnabled pages page (from 1) of the pool's ENABLED channels, newest
// id first, and how many there are. It is RecentChannels with the list
// endpoint's own status filter — a parameter new-api has always taken — and
// it is what the refresh loop rotates: the rotation set is the enabled
// collection, so channels disabled in earlier rounds (whose bills are
// watched separately) and channels other people add do not dilute the five
// minute budget.
func (c *Client) RecentEnabled(ctx context.Context, page int) ([]ListedChannel, int, error) {
	return c.recentByStatus(ctx, page, 1)
}

// RecentDisabled pages page (from 1) of the pool's DISABLED channels (status=0:
// manual + auto disabled together), newest id first. Used by the adaptive
// absence detector when a mass disable occurs — reading 100 disabled channels
// per call beats 100 individual by-id point reads by two orders of magnitude.
func (c *Client) RecentDisabled(ctx context.Context, page int) ([]ListedChannel, int, error) {
	return c.recentByStatus(ctx, page, 0)
}

func (c *Client) recentByStatus(ctx context.Context, page, status int) ([]ListedChannel, int, error) {
	return c.listChannels(ctx, fmt.Sprintf("/api/channel/?p=%d&page_size=%d&id_sort=true&status=%d", page, ChannelPageSize, status))
}

// listChannels reads one page of the channel list: the strict {items,total}
// shape the endpoint answers, its rows normalized (see listed).
func (c *Client) listChannels(ctx context.Context, path string) ([]ListedChannel, int, error) {
	env, err := c.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, 0, err
	}
	var data struct {
		Items []ListedChannel `json:"items"`
		Total int             `json:"total"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		return nil, 0, fmt.Errorf("new-api GET /api/channel/: unexpected data: %w", err)
	}
	return listed(data.Items), data.Total, nil
}

// listed normalizes the rows of a channel listing as every read takes them
// (see normalize).
func listed(items []ListedChannel) []ListedChannel {
	for i := range items {
		normalize(&items[i].Channel)
	}
	return items
}

// normalize readies one channel row for this system's reads: channel_info in
// the list's shape (the per-key reasons kept and clipped), other_info with
// any quoted key hidden.
func normalize(ch *Channel) {
	ch.ChannelInfo = listChannelInfo(string(ch.ChannelInfo))
	ch.OtherInfo = maskJSON(ch.OtherInfo, MaskKeys)
}

// decodeSearch reads /api/channel/search's answer. Two versions' shapes:
// the current data is {items:[...], total, ...} (the 18.139 deployment
// answers this), the older data is a bare array whose length is its total.
// The object form is judged by its first non-space byte: an empty result
// {"items":[],"total":0} is a valid zero-hit and must not fall into the
// array decode as a JSON error.
func decodeSearch(raw json.RawMessage) ([]ListedChannel, int, error) {
	trimmed := bytes.TrimSpace(raw)
	if bytes.HasPrefix(trimmed, []byte("{")) {
		var paged struct {
			Items []ListedChannel `json:"items"`
			Total int             `json:"total"`
		}
		if err := json.Unmarshal(trimmed, &paged); err != nil {
			return nil, 0, fmt.Errorf("new-api GET /api/channel/search: unexpected data: %w", err)
		}
		return listed(paged.Items), paged.Total, nil
	}
	var rows []ListedChannel
	if err := json.Unmarshal(trimmed, &rows); err != nil {
		return nil, 0, fmt.Errorf("new-api GET /api/channel/search: unexpected data: %w", err)
	}
	return listed(rows), len(rows), nil
}

// BulkChannelsByStatus queries GET /api/channel/search with a large page_size
// (upstream SearchChannels does not cap page_size at 100 like GetAllChannels
// does). Filtering by typeFilter (>=0) keeps each response bounded and fast;
// callers should detect if a forked deployment caps len(items) <= 100 and fall
// back to RecentEnabled automatically.
func (c *Client) BulkChannelsByStatus(ctx context.Context, status, typeFilter, page, pageSize int) ([]ListedChannel, int, error) {
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 2000
	}
	path := fmt.Sprintf("/api/channel/search?status=%d&p=%d&page_size=%d&id_sort=true", status, page, pageSize)
	if typeFilter >= 0 {
		path += fmt.Sprintf("&type=%d", typeFilter)
	}
	env, err := c.doWithin(ctx, dataTimeout, http.MethodGet, path, nil)
	if err != nil {
		return nil, 0, err
	}
	return decodeSearch(env.Data)
}

// ChannelProbe reads a pool's channel-table fingerprint for one status class
// with the cheapest call the list endpoint answers: page_size=1 still returns
// the counts every list call carries — the total under the status filter and
// the per-type split of the same set — and those move whenever a channel is
// created, deleted, enabled, disabled or auto-disabled on the pool. status: 1
// the enabled, 0 the disabled (manual and auto together), anything else all.
func (c *Client) ChannelProbe(ctx context.Context, status int) (total int, typeCounts map[string]int, err error) {
	path := fmt.Sprintf("/api/channel/?p=1&page_size=1&status=%d", status)
	env, err := c.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return 0, nil, err
	}
	var data struct {
		Total      int            `json:"total"`
		TypeCounts map[string]int `json:"type_counts"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		return 0, nil, fmt.Errorf("new-api GET /api/channel/: unexpected data: %w", err)
	}
	return data.Total, data.TypeCounts, nil
}

// ErrNoChannel is new-api's answer for a channel id it does not have.
var ErrNoChannel = errors.New("new-api has no such channel")

// Channel reads one channel by id, as RecentChannels lists it, with the same
// scope (channel read). ErrNoChannel when new-api has no channel of that id.
func (c *Client) Channel(ctx context.Context, id int) (Channel, error) {
	var ch Channel
	if err := c.readChannel(ctx, id, &ch); err != nil {
		return Channel{}, err
	}
	if ch.ID != id {
		return Channel{}, fmt.Errorf("new-api GET /api/channel/%d: unexpected data", id)
	}
	normalize(&ch)
	return ch, nil
}

// readChannel reads one channel by id into out — the GET, the not-found
// mapping and the body check the by-id reads share. ErrNoChannel when new-api
// has no channel of that id.
func (c *Client) readChannel(ctx context.Context, id int, out any) error {
	path := fmt.Sprintf("/api/channel/%d", id)
	env, err := c.do(ctx, http.MethodGet, path, nil)
	var rej *Rejected
	if errors.As(err, &rej) && rej.Status == 0 && rej.Message == "record not found" { // GetChannel passes gorm's ErrRecordNotFound on as it is
		return ErrNoChannel
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(env.Data, out); err != nil {
		return fmt.Errorf("new-api GET %s: unexpected data", path)
	}
	return nil
}

// ChannelKey implements ChannelKeyAPI: the key column of one channel, read
// fresh off the pool's management API at call time (现读现用——this system
// never stores keys, 方案 B). A multi-key channel's key field is its keys
// newline-joined; the direct-official test splits it back into keys.
//
// Current builds withhold the key from the channel row and serve it on their
// own key route instead (keyRoute), so a row that came without one is asked
// there: ErrKeyGuarded where the site guards that route behind a step-up
// verification, ErrNoKeyRoute where no route this system can read has it.
func (c *Client) ChannelKey(ctx context.Context, id int) (string, error) {
	var ch struct {
		Key string `json:"key"`
	}
	if err := c.readChannel(ctx, id, &ch); err != nil {
		return "", err
	}
	if strings.TrimSpace(ch.Key) == "" {
		return c.keyRoute(ctx, id)
	}
	return ch.Key, nil
}

// DirectClient answers an http.Client for direct-to-official calls whose
// egress follows WithProxy contexts — the same dialing rule the pool client's
// transport uses. Idle pools are sized for the proxy heartbeat's concurrency
// (one in-flight call per probed proxy; the default MaxIdleConnsPerHost 2
// would tear down and re-handshake most connections the moment a round peaks).
// The direct-official channel test builds one per call.
func DirectClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:   timeout,
		Transport: proxyTransport(),
	}
}
