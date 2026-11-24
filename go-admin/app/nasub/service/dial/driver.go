package dial

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Rejected is the pool's explicit business refusal (its envelope said
// success=false, or a 4xx carried a message): the request was processed and
// refused, unlike transport errors.
type Rejected struct {
	Op      string
	Message string
	Status  int
}

func (e *Rejected) Error() string {
	return fmt.Sprintf("pool %s: %s", e.Op, e.Message)
}

// ErrRateLimited is the pool's HTTP 429: try again later.
var ErrRateLimited = errors.New("pool rate limited (HTTP 429)")

// ErrNoChannel is the pool's answer for a channel id it does not have.
var ErrNoChannel = errors.New("pool has no such channel")

// Options tunes a driver's HTTP behaviour. Mask, when set, runs over every
// error message and free-text payload the pool sends: keys must not leak.
type Options struct {
	Mask          func(string) string
	Timeout       time.Duration // per call; 30s when zero
	ExportTimeout time.Duration // log stream reads; 120s when zero
}

// Driver interprets a dialect descriptor over HTTP: the generic module
// implementations every descriptor-expressible dialect shares (design doc
// §7). It is stateless except for a login-flow session token — the rate
// limits live with the callers.
type Driver struct {
	desc   Descriptor
	base   string
	secret string
	maskFn func(string) string
	http   *http.Client
	xhttp  *http.Client // the export stream's own, longer timeout

	codecs map[string]Codec
	tpl    map[string]any // each create/update/setStatus body template, parsed

	// login-flow session (auth.kind=login): credentials parsed from the
	// secret JSON, the session token captured from the login exchange.
	user    string
	pass    string
	token   string
	// tokenExpires is the token's lifetime deadline (Unix seconds, 0 = no
	// expiry declared): ensureLogin re-logins proactively just before it.
	tokenExpires int64
	// refreshToken 是登录/刷新响应下发的刷新令牌(RefreshTokenPath 声明),
	// 同会话续期(RefreshPath)时用;未声明即整登录。
	refreshToken string
	loginMu      sync.Mutex
}

// NewDriver builds a driver for one pool: base URL, its secret and the
// parsed descriptor. Static dialects take the secret as it is; login-flow
// dialects take it as {"username":"…","password":"…"} JSON.
func NewDriver(baseURL, secret string, d Descriptor, opts Options) (*Driver, error) {
	if err := d.Validate(); err != nil {
		return nil, err
	}
	base := strings.TrimRight(baseURL, "/")
	drv := &Driver{
		desc:   d,
		base:   base,
		secret: secret,
		maskFn: opts.Mask,
		codecs: map[string]Codec{},
		tpl:    map[string]any{},
		http:   &http.Client{Timeout: orDefault(opts.Timeout, 30*time.Second)},
		xhttp:  &http.Client{Timeout: orDefault(opts.ExportTimeout, 120*time.Second)},
	}
	if d.Auth.Kind == AuthLogin {
		var cred struct {
			Username string `json:"username"`
			Password string `json:"password"`
		}
		if err := json.Unmarshal([]byte(secret), &cred); err != nil || cred.Username == "" {
			return nil, fmt.Errorf("dial: a login dialect's secret is {\"username\",\"password\"} json: %w", err)
		}
		drv.user, drv.pass = cred.Username, cred.Password
	}
	for name, spec := range d.Codecs {
		c, err := NewCodec(name, spec.Fields, spec.Keep)
		if err != nil {
			return nil, err
		}
		drv.codecs[name] = c
	}
	var bodyTemplates []struct {
		name string
		raw  json.RawMessage
	}
	if c := d.Modules.Channels; c != nil {
		bodyTemplates = append(bodyTemplates,
			struct {
				name string
				raw  json.RawMessage
			}{"create", c.Create.Body},
			struct {
				name string
				raw  json.RawMessage
			}{"update", c.Update.Body},
			struct {
				name string
				raw  json.RawMessage
			}{"setKey", c.SetKey.Body})
	}
	for _, t := range bodyTemplates {
		if len(t.raw) == 0 {
			continue
		}
		var tpl any
		if err := json.Unmarshal(t.raw, &tpl); err != nil {
			return nil, fmt.Errorf("driver: %s body template: %w", t.name, err)
		}
		drv.tpl[t.name] = tpl
	}
	return drv, nil
}


// Has reports whether the dialect declares a module.
func (d *Driver) Has(which string) bool {
	switch which {
	case "status":
		return d.desc.Modules.Status != nil
	case "groups":
		return d.desc.Modules.Groups != nil
	case "channels":
		return d.desc.Modules.Channels != nil
	case "test":
		return d.desc.Modules.Test != nil
	case "logs":
		return d.desc.Modules.Logs != nil
	case "multikey":
		return d.desc.Modules.MultiKey != nil
	}
	return false
}

// CheckSecret is the save-time secret check the descriptor declares (new-api
// wants nap_-prefixed PATs; another dialect wants anything else).
func (d *Driver) CheckSecret(secret string) error {
	prefix := d.desc.Auth.PatPrefix
	if prefix == "" {
		return nil
	}
	if !strings.HasPrefix(secret, prefix) {
		return fmt.Errorf("secret 须为 %s 前缀的令牌", prefix)
	}
	return nil
}

// ── envelope ────────────────────────────────────────────────────────────

type envelope struct {
	OK      bool
	Message string
	Data    json.RawMessage
	Time    float64
}

func (d *Driver) mask(s string) string {
	if d.maskFn == nil {
		return s
	}
	return d.maskFn(s)
}

// unwrap decodes a response body and reads the dialect's envelope out of it.
func (d *Driver) unwrap(op string, raw []byte, dataPath string) (envelope, error) {
	var root any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&root); err != nil {
		return envelope{}, fmt.Errorf("pool %s: invalid json response: %w", op, err)
	}
	if dataPath == "" {
		dataPath = d.desc.Envelope.Data
	}
	var env envelope
	switch {
	case d.desc.Envelope.OK != "":
		if v, ok := pathGet(root, d.desc.Envelope.OK); ok {
			env.OK = rowBool(v)
		} else {
			env.OK = true // a dialect without an ok field: HTTP said enough
		}
	case d.desc.Envelope.OKZero != "":
		if v, ok := pathGet(root, d.desc.Envelope.OKZero); ok {
			env.OK = rowInt64(v) == 0
		} else {
			env.OK = true
		}
	default:
		env.OK = true
	}
	if v, ok := pathGet(root, dataPath); ok {
		if b, err := json.Marshal(v); err == nil {
			env.Data = b
		}
	}
	if d.desc.Envelope.Message != "" {
		if v, ok := pathGet(root, d.desc.Envelope.Message); ok {
			env.Message = rowStr(v)
		}
	}
	if d.desc.Envelope.Time != "" {
		if v, ok := pathGet(root, d.desc.Envelope.Time); ok {
			if n, err := jsonNumber(v); err == nil {
				env.Time, _ = n.Float64()
			}
		}
	}
	env.Message = d.mask(env.Message)
	if !env.OK {
		return env, &Rejected{Op: op, Message: env.Message}
	}
	return env, nil
}

func rowStr(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case json.Number:
		return t.String()
	case nil:
		return ""
	default:
		b, _ := json.Marshal(t)
		return string(b)
	}
}

func rowBool(v any) bool {
	b, _ := v.(bool)
	return b
}

// call performs one non-streaming operation and unwraps its envelope. A
// login-flow dialect authenticates lazily and retries once on a 401.
func (d *Driver) call(ctx context.Context, op OpSpec, vars map[string]any, body json.RawMessage) (envelope, error) {
	name := op.Method + " " + op.Path
	url := d.renderPath(op.Path, vars)
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, op.Method, url, bytes.NewReader(body))
		if err != nil {
			return envelope{}, err
		}
		if err := d.setAuth(ctx, req); err != nil {
			return envelope{}, err
		}
		if len(body) > 0 {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := d.http.Do(req)
		if err != nil {
			return envelope{}, fmt.Errorf("pool %s: %w", name, err)
		}
		if resp.StatusCode == http.StatusUnauthorized && d.desc.Auth.Kind == AuthLogin && attempt == 0 {
			io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<20))
			resp.Body.Close()
			d.resetToken() // the session died; log in again and go once more
			if err := d.login(ctx); err != nil {
				return envelope{}, err
			}
			continue
		}
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if err != nil {
			return envelope{}, fmt.Errorf("pool %s: read body: %w", name, err)
		}
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			return envelope{}, d.statusErr(name, resp.StatusCode, raw)
		}
		return d.unwrap(name, raw, op.DataPath)
	}
}

// setAuth stamps the request with the dialect's credentials.
func (d *Driver) setAuth(ctx context.Context, req *http.Request) error {
	switch d.desc.Auth.Kind {
	case AuthStatic:
		req.Header.Set(d.desc.Auth.Header, d.desc.Auth.Prefix+d.secret)
	case AuthLogin:
		if err := d.ensureLogin(ctx); err != nil {
			return err
		}
		// token 在 loginMu 下写：读也必须持锁，否则并发 relogin 期间
		// 无锁读可能撕裂 string 头，发出一个损坏的 Authorization。
		token := d.sessionToken()
		if d.desc.Auth.Login.Cookie != "" {
			req.Header.Set("Cookie", d.desc.Auth.Login.Cookie+"="+token)
		} else {
			req.Header.Set(d.desc.Auth.Header, d.desc.Auth.Prefix+token)
		}
	}
	return nil
}

// sessionToken reads the cached session token under the login lock.
func (d *Driver) sessionToken() string {
	d.loginMu.Lock()
	defer d.loginMu.Unlock()
	return d.token
}

// resetToken clears the cached session token under the login lock (the
// 401-retry path, before a forced relogin).
func (d *Driver) resetToken() {
	d.loginMu.Lock()
	defer d.loginMu.Unlock()
	d.token = ""
}

// loginSkew is how long before the declared token expiry a proactive relogin
// happens (covers clock drift and the call in flight).
const loginSkew = 60 * time.Second

// ensureLogin holds the session token, exchanging credentials once. A token
// with a declared lifetime (ExpiresPath in the preset) is re-logined
// proactively just before expiry: sites that rate-limit re-issuance reject
// the 401-driven relogin, and the pool would stay offline until the window
// passes.
func (d *Driver) ensureLogin(ctx context.Context) error {
	d.loginMu.Lock()
	defer d.loginMu.Unlock()
	if d.token != "" {
		if d.tokenExpires == 0 || time.Now().Add(loginSkew).Unix() < d.tokenExpires {
			return nil
		}
		// 到期临近:优先走同会话刷新(RefreshPath 声明,不新建登录会话,
		// 不堆积站点侧会话数);刷新失败回落完整登录。
		if spec := d.desc.Auth.Login; spec != nil && spec.RefreshPath != "" && d.refreshToken != "" {
			if err := d.refreshVia(ctx, spec); err != nil && ctx.Err() == nil {
				log.Printf("dial: same-session refresh failed, falling back to login: %v", err)
			} else {
				return nil
			}
		}
		// 无刷新声明:完整登录(失败则保留旧 token,让它死在 401 重试上)
		if err := d.loginLocked(ctx); err != nil && ctx.Err() == nil {
			log.Printf("dial: proactive relogin before token expiry: %v", err)
		}
		return nil
	}
	return d.loginLocked(ctx)
}

// refreshVia renews the access token inside the same login session: POST the
// stored refresh token to spec.RefreshPath, then re-read the access token,
// its lifetime and the rotated refresh token from the response. It never
// creates a new login session.
func (d *Driver) refreshVia(ctx context.Context, spec *LoginSpec) error {
	body := map[string]any{}
	field := spec.RefreshTokenField
	if field == "" {
		field = "refresh_token"
	}
	body[field] = d.refreshToken
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.base+spec.RefreshPath, func() io.Reader {
		b, _ := json.Marshal(body)
		return bytes.NewReader(b)
	}())
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := d.http.Do(req)
	if err != nil {
		return fmt.Errorf("refresh: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return &Rejected{Op: "refresh", Message: d.mask(strings.TrimSpace(string(raw[:min(len(raw), 200)]))), Status: resp.StatusCode}
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("refresh: HTTP %d", resp.StatusCode)
	}
	var root any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&root); err != nil {
		return fmt.Errorf("refresh: %w", err)
	}
	if v, ok := pathGet(root, spec.TokenPath); !ok {
		return fmt.Errorf("refresh: response carried no token")
	} else if s, ok := v.(string); !ok || s == "" {
		return fmt.Errorf("refresh: response carried no token")
	} else {
		d.token = s
	}
	if spec.ExpiresPath != "" {
		if ev, ok := pathGet(root, spec.ExpiresPath); ok {
			if n, ok := ev.(json.Number); ok {
				if ttl, err := n.Int64(); err == nil && ttl > 0 {
					d.tokenExpires = time.Now().Unix() + ttl
				}
			}
		}
	}
	if spec.RefreshTokenPath != "" {
		if rv, ok := pathGet(root, spec.RefreshTokenPath); ok {
			if s, ok := rv.(string); ok && s != "" {
				d.refreshToken = s
			}
		}
	}
	return nil
}

func (d *Driver) login(ctx context.Context) error {
	d.loginMu.Lock()
	defer d.loginMu.Unlock()
	return d.loginLocked(ctx)
}

func (d *Driver) loginLocked(ctx context.Context) error {
	spec := d.desc.Auth.Login
	if spec == nil {
		return fmt.Errorf("dial: dialect %s declares no login flow", d.desc.Dialect)
	}
	body, err := json.Marshal(map[string]any{
		spec.UsernameField: d.user,
		spec.PasswordField: d.pass,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.base+spec.Path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := d.http.Do(req)
	if err != nil {
		return fmt.Errorf("pool login: %w", err)
	}
	defer resp.Body.Close()
	if spec.Cookie != "" {
		for _, ck := range resp.Cookies() {
			if ck.Name == spec.Cookie && ck.Value != "" {
				d.token = ck.Value
				return nil
			}
		}
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return &Rejected{Op: "login", Message: d.mask(strings.TrimSpace(string(raw[:min(len(raw), 200)]))), Status: resp.StatusCode}
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("pool login: HTTP %d", resp.StatusCode)
	}
	if spec.TokenPath != "" {
		var root any
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if err := dec.Decode(&root); err != nil {
			return fmt.Errorf("pool login: %w", err)
		}
		if v, ok := pathGet(root, spec.TokenPath); ok {
			if s, ok := v.(string); ok && s != "" {
				d.token = s
				// ExpiresPath(可选):记下令牌寿命,ensureLogin 据此在过期前
				// 主动续登,而不是等一次 401 —— 签发窗口限速的站点会把
				// 401 驱动的重登拒掉,池会停摆到窗口结束。
				if spec.ExpiresPath != "" {
					if ev, ok := pathGet(root, spec.ExpiresPath); ok {
						if n, ok := ev.(json.Number); ok {
							if ttl, err := n.Int64(); err == nil && ttl > 0 {
								d.tokenExpires = time.Now().Unix() + ttl
							}
						}
					}
				}
				// RefreshTokenPath(可选):同一会话续期所需的刷新令牌。
				if spec.RefreshTokenPath != "" {
					if rv, ok := pathGet(root, spec.RefreshTokenPath); ok {
						if s, ok := rv.(string); ok && s != "" {
							d.refreshToken = s
						}
					}
				}
				return nil
			}
		}
	}
	return fmt.Errorf("pool login: the response carried no session")
}

// statusErr classifies a non-2xx the way the whole module words upstream
// failures: a 4xx with a readable message is a Rejected, a 429 is the rate
// limit, everything else a transport-grade error.
func (d *Driver) statusErr(op string, code int, raw []byte) error {
	if code == http.StatusTooManyRequests {
		return ErrRateLimited
	}
	msg := ""
	var env envelope
	if err := d.unwrapQuiet(raw, &env); err == nil && env.Message != "" {
		msg = env.Message
	} else {
		msg = d.mask(strings.TrimSpace(string(raw[:min(len(raw), 200)])))
	}
	if code/100 == 4 {
		return &Rejected{Op: op, Message: msg, Status: code}
	}
	return fmt.Errorf("pool %s: HTTP %d: %s", op, code, msg)
}

// unwrapQuiet reads the envelope best-effort (status errors may not carry one).
func (d *Driver) unwrapQuiet(raw []byte, env *envelope) error {
	var root any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&root); err != nil {
		return err
	}
	if v, ok := pathGet(root, d.desc.Envelope.OK); ok {
		env.OK = rowBool(v)
	}
	if d.desc.Envelope.Message != "" {
		if v, ok := pathGet(root, d.desc.Envelope.Message); ok {
			env.Message = rowStr(v)
		}
	}
	return nil
}

// renderPath substitutes {{vars}} and :id in an operation path.
func (d *Driver) renderPath(path string, vars map[string]any) string {
	out := path
	for key, v := range vars {
		if v == nil {
			continue
		}
		out = strings.ReplaceAll(out, "{{"+key+"}}", varString(v))
	}
	if id, ok := vars["id"]; ok && id != nil {
		out = strings.ReplaceAll(out, ":id", varString(id))
	}
	return d.base + out
}

func varString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case bool:
		return strconv.FormatBool(t)
	case json.Number:
		return t.String()
	default:
		return fmt.Sprint(v)
	}
}

// renderBody walks a parsed body template: a leaf that is exactly
// "{{expr}}" becomes the var's typed value (nil drops the key), a leaf that
// merely contains "{{x}}" interpolates it as text.
func renderBody(tpl any, vars map[string]any) (any, error) {
	switch t := tpl.(type) {
	case map[string]any:
		out := map[string]any{}
		for key, leaf := range t {
			v, err := renderBody(leaf, vars)
			if err != nil {
				return nil, err
			}
			if v == nil {
				continue
			}
			out[key] = v
		}
		return out, nil
	case []any:
		out := make([]any, 0, len(t))
		for _, leaf := range t {
			v, err := renderBody(leaf, vars)
			if err != nil {
				return nil, err
			}
			if v == nil {
				continue
			}
			out = append(out, v)
		}
		return out, nil
	case string:
		if expr, ok := exactPlaceholder(t); ok {
			v, ok := lookupVar(vars, expr)
			if !ok || v == nil {
				return nil, nil
			}
			return v, nil
		}
		if strings.Contains(t, "{{") {
			out := t
			for key, v := range vars {
				out = strings.ReplaceAll(out, "{{"+key+"}}", varString(v))
			}
			return out, nil
		}
		return t, nil
	default:
		return t, nil
	}
}

func exactPlaceholder(s string) (string, bool) {
	if !strings.HasPrefix(s, "{{") || !strings.HasSuffix(s, "}}") {
		return "", false
	}
	inner := s[2 : len(s)-2]
	if strings.Contains(inner, "{{") || strings.Contains(inner, "}}") {
		return "", false
	}
	return inner, true
}

// lookupVar resolves dotted paths ("channel.name") against a tree of maps.
func lookupVar(vars map[string]any, expr string) (any, bool) {
	if v, ok := vars[expr]; ok {
		return v, true
	}
	parts := strings.Split(expr, ".")
	var cur any = vars
	for _, p := range parts {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		if cur, ok = m[p]; !ok {
			return nil, false
		}
	}
	return cur, true
}

func orDefault(v, def time.Duration) time.Duration {
	if v <= 0 {
		return def
	}
	return v
}

// ── StatusModule ────────────────────────────────────────────────────────

// Ping proves the pool answers its management API.
func (d *Driver) Ping(ctx context.Context) error {
	if !d.Has("status") {
		return fmt.Errorf("dial: dialect %s has no status module", d.desc.Dialect)
	}
	_, err := d.call(ctx, d.desc.Modules.Status.Ping, nil, nil)
	return err
}

// Unit reads the pool's quota-to-dollar rate: probed from the dialect's
// units endpoint, or the descriptor's static rate; ErrUnsupported when the
// dialect publishes none (Check skips its step, the dollar conversion falls
// back).
func (d *Driver) Unit(ctx context.Context) (Unit, error) {
	if d.desc.Units == nil {
		return Unit{}, ErrUnsupported
	}
	if d.desc.Units.Static > 0 {
		return Unit{QuotaPerUnit: d.desc.Units.Static}, nil
	}
	op := OpSpec{Method: http.MethodGet, Path: d.desc.Units.Path}
	env, err := d.call(ctx, op, nil, nil)
	if err != nil {
		return Unit{}, err
	}
	var root any
	dec := json.NewDecoder(bytes.NewReader(whole(env.Data)))
	dec.UseNumber()
	if err := dec.Decode(&root); err != nil {
		return Unit{}, fmt.Errorf("dial: units probe: %w", err)
	}
	full := map[string]any{"data": root}
	if len(env.Data) == 0 {
		full = map[string]any{}
	}
	v, ok := pathGet(full, d.desc.Units.Field)
	if !ok {
		return Unit{}, fmt.Errorf("dial: units probe: missing quota_per_unit")
	}
	n, err := jsonNumber(v)
	if err != nil {
		return Unit{}, fmt.Errorf("dial: units probe: %w", err)
	}
	qpu, err := n.Float64()
	if err != nil || qpu <= 0 {
		return Unit{}, fmt.Errorf("dial: units probe: missing quota_per_unit")
	}
	return Unit{QuotaPerUnit: qpu}, nil
}

// whole makes nil data readable by the path walker.
func whole(data json.RawMessage) json.RawMessage {
	if len(data) == 0 {
		return json.RawMessage("null")
	}
	return data
}

// ── GroupModule ─────────────────────────────────────────────────────────

// Groups lists the pool's routing groups, sorted.
func (d *Driver) Groups(ctx context.Context) ([]Group, error) {
	if !d.Has("groups") {
		return nil, fmt.Errorf("dial: dialect %s has no groups module", d.desc.Dialect)
	}
	op := d.desc.Modules.Groups.List
	env, err := d.call(ctx, op, nil, nil)
	if err != nil {
		return nil, err
	}
	var out []Group
	switch {
	case op.Row == "plainString" || op.Row == "":
		var names []string
		if err := json.Unmarshal(env.Data, &names); err != nil || names == nil {
			return nil, fmt.Errorf("pool groups: invalid data")
		}
		for _, n := range names {
			out = append(out, Group{Name: n})
		}
	default: // 对象行：codec 的 name 字段（或回退 $.name）
		var root any
		dec := json.NewDecoder(bytes.NewReader(env.Data))
		dec.UseNumber()
		if err := dec.Decode(&root); err != nil {
			return nil, fmt.Errorf("pool groups: invalid data: %w", err)
		}
		rowsPath := op.RowsPath
		if rowsPath == "" {
			rowsPath = "$"
		}
		rows, ok := pathGet(root, rowsPath)
		if !ok {
			return nil, fmt.Errorf("pool groups: rows not at %s", rowsPath)
		}
		arr, ok := rows.([]any)
		if !ok {
			return nil, fmt.Errorf("pool groups: rows at %s are not an array", rowsPath)
		}
		codec, hasCodec := d.codecs[op.Row]
		for _, r := range arr {
			name := ""
			var id int64
			if hasCodec {
				b, _ := json.Marshal(r)
				row, err := codec.Decode(b)
				if err != nil {
					return nil, fmt.Errorf("pool groups: row decode: %w", err)
				}
				name = row.Str("name")
				id = row.Int64("id")
			} else if m, ok := r.(map[string]any); ok {
				name = rowStr(m["name"])
			}
			out = append(out, Group{ID: id, Name: name})
		}
	}
	for i := 1; i < len(out); i++ { // insertion sort: these lists are small
		for j := i; j > 0 && out[j].Name < out[j-1].Name; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out, nil
}

// groupIDByName resolves a group's id by its name. A list that cannot be
// read comes back as the read error (an upstream flake the caller may retry);
// a name the list does not contain is (0, nil) — "no such group".
func (d *Driver) groupIDByName(ctx context.Context, name string) (int64, error) {
	groups, err := d.Groups(ctx)
	if err != nil {
		return 0, err
	}
	for _, g := range groups {
		if g.Name == name {
			return g.ID, nil
		}
	}
	return 0, nil
}

// tplNeedsGroupID reports whether a parsed body template binds
// channel.groupID (an exact-placeholder leaf, at any depth).
func tplNeedsGroupID(tpl any) bool {
	switch t := tpl.(type) {
	case map[string]any:
		for _, leaf := range t {
			if tplNeedsGroupID(leaf) {
				return true
			}
		}
	case []any:
		for _, leaf := range t {
			if tplNeedsGroupID(leaf) {
				return true
			}
		}
	case string:
		expr, ok := exactPlaceholder(t)
		return ok && expr == "channel.groupID"
	}
	return false
}

// ── ChannelModule ───────────────────────────────────────────────────────

// channelOp takes a channel operation's spec; a dialect that did not declare
// it answers ErrUnsupported (the capability-degradation rule, design doc §7).
func (d *Driver) channelOp(which string) (OpSpec, error) {
	c := d.desc.Modules.Channels
	if c == nil {
		return OpSpec{}, fmt.Errorf("dial: dialect %s has no channels module", d.desc.Dialect)
	}
	switch which {
	case "list":
		return c.List, nil
	case "get":
		if c.Get.Method == "" {
			return OpSpec{}, ErrUnsupported
		}
		return c.Get, nil
	case "create":
		if c.Create.Method == "" {
			return OpSpec{}, ErrUnsupported
		}
		return c.Create, nil
	case "update":
		if c.Update.Method == "" {
			return OpSpec{}, ErrUnsupported
		}
		return c.Update, nil
	case "setKey":
		if c.SetKey.Method == "" {
			return OpSpec{}, ErrUnsupported
		}
		return c.SetKey, nil
	case "delete":
		if c.Delete.Method == "" {
			return OpSpec{}, ErrUnsupported
		}
		return c.Delete, nil
	case "setStatus":
		if c.SetStatus.Method == "" {
			return OpSpec{}, ErrUnsupported
		}
		return c.SetStatus, nil
	}
	return OpSpec{}, fmt.Errorf("dial: unknown channel operation %q", which)
}

// ListChannels returns one page (from 1) of the pool's channels and how many
// there are in all. total is 0 when the dialect does not announce one (its
// list is a whole array).
func (d *Driver) ListChannels(ctx context.Context, page int) ([]Channel, int, error) {
	op, err := d.channelOp("list")
	if err != nil {
		return nil, 0, err
	}
	env, err := d.call(ctx, op, map[string]any{"page": page}, nil)
	if err != nil {
		return nil, 0, err
	}
	var data any
	dec := json.NewDecoder(bytes.NewReader(whole(env.Data)))
	dec.UseNumber()
	if err := dec.Decode(&data); err != nil {
		return nil, 0, fmt.Errorf("pool list channels: unexpected data: %w", err)
	}
	codec, ok := d.codecs[op.Row]
	if !ok {
		return nil, 0, fmt.Errorf("pool list channels: row codec %q is not defined", op.Row)
	}
	var total int
	if op.TotalPath != "" {
		if v, ok := pathGet(data, op.TotalPath); ok {
			total = int(rowInt64(v))
		}
	}
	var rows []any
	if op.RowsPath != "" {
		if v, ok := pathGet(data, op.RowsPath); ok {
			rows, _ = v.([]any)
		}
	}
	out := make([]Channel, 0, len(rows))
	for _, r := range rows {
		b, err := json.Marshal(r)
		if err != nil {
			return nil, 0, err
		}
		row, err := codec.Decode(b)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, channelOf(row))
	}
	return out, total, nil
}

// GetChannel reads one channel by id; ErrNoChannel when the pool does not
// have it.
func (d *Driver) GetChannel(ctx context.Context, id int) (Channel, error) {
	op, err := d.channelOp("get")
	if err != nil {
		return Channel{}, err
	}
	env, err := d.call(ctx, op, map[string]any{"id": id}, nil)
	if err != nil {
		var rej *Rejected
		if errors.As(err, &rej) && rej.Status == 0 && rej.Message == "record not found" {
			return Channel{}, ErrNoChannel
		}
		return Channel{}, err
	}
	codec, ok := d.codecs[op.Row]
	if !ok {
		return Channel{}, fmt.Errorf("pool get channel: row codec %q is not defined", op.Row)
	}
	row, err := codec.Decode(env.Data)
	if err != nil {
		return Channel{}, err
	}
	ch := channelOf(row)
	if ch.ID != id {
		return Channel{}, fmt.Errorf("pool get channel: unexpected data")
	}
	return ch, nil
}

// CreateInputOne shapes a Create call's channel: its keys ride in MultiKey.
type CreateInputOne = Channel

// Create pushes channels to the pool and returns their ids. Batch semantics
// (one body, one key per line, many ids back) are the driver's, as the
// design doc §5.2 rules: a mapping never splits keys.
func (d *Driver) Create(ctx context.Context, in CreateInput) ([]int, error) {
	op, err := d.channelOp("create")
	if err != nil {
		return nil, err
	}
	tpl, ok := d.tpl["create"]
	if !ok {
		return nil, fmt.Errorf("dial: dialect %s has no create body template", d.desc.Dialect)
	}
	codec, ok := d.codecs[channelCodecName(d.desc)]
	if !ok {
		return nil, fmt.Errorf("dial: channel codec is not defined")
	}
	ch := in.Channel
	row := channelRowOf(ch)
	statusCode, ok := codec.EnumUpstream("status", string(ch.Status))
	if !ok && ch.Status != "" {
		return nil, fmt.Errorf("dial: create: status %q is not in the codec's enum", ch.Status)
	}
	vars := map[string]any{
		"mode":             string(in.Mode),
		"multiKeyMode":     nilIfEmpty(in.MultiKeyMode),
		"keyMaterial":      map[string]any{"joined": ch.MultiKey.Joined(), "mode": string(in.Mode), "keyMode": nilIfEmpty(in.MultiKeyMode)},
		"channel":          row.valuesForTemplate(codec),
		"channelModels":    strings.Join(ch.Models, ","),
		"channelStatusCode": statusCode,
	}
	// 兼容模板两种引用风格：channel.modelsJoined / channel.statusCode
	vars["channel"].(map[string]any)["modelsJoined"] = strings.Join(ch.Models, ",")
	vars["channel"].(map[string]any)["statusCode"] = statusCode
	// 对象行分组的方言（如 sub2api 的 group_ids）需要组 id 而不是组名：
	// 模板绑定 channel.groupID 时按名解析一次。三种失败都拒绝创建——
	// 悄悄发一个没有分组的账号，上游永远路由不到它，等于无声地废掉
	// 这个渠道（fail fast）：模板没写组、组表读不到（上游抖动，可重试）、
	// 组名不在组表（模板配置错，需人工改）。
	if tplNeedsGroupID(tpl) {
		if ch.Group == "" {
			return nil, fmt.Errorf("dial: create: the template binds no group — this pool routes by group")
		}
		if !d.Has("groups") {
			return nil, fmt.Errorf("dial: create: dialect %s has no groups module to resolve group %q", d.desc.Dialect, ch.Group)
		}
		id, err := d.groupIDByName(ctx, ch.Group)
		if err != nil {
			return nil, fmt.Errorf("pool groups: %w", err)
		}
		if id == 0 {
			return nil, fmt.Errorf("dial: create: group %q is unknown to the pool — fix the template's group or the pool's group list first", ch.Group)
		}
		vars["channel"].(map[string]any)["groupID"] = id
	}
	body, err := renderBody(tpl, vars)
	if err != nil {
		return nil, fmt.Errorf("dial: create: render body: %w", err)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	env, err := d.call(ctx, op, nil, raw)
	if err != nil {
		return nil, err
	}
	var data struct {
		IDs []int `json:"ids"`
		ID  int   `json:"id"`
	}
	if json.Unmarshal(env.Data, &data) != nil {
		return nil, nil // accepted, but the pool did not say which ids it used
	}
	if len(data.IDs) == 0 && data.ID > 0 {
		return []int{data.ID}, nil
	}
	if len(data.IDs) == 0 && op.IDPath != "" {
		// sub2api 式：创建响应直接是新建对象本体，按声明路径取它的 id
		var root any
		dec := json.NewDecoder(bytes.NewReader(whole(env.Data)))
		dec.UseNumber()
		if err := dec.Decode(&root); err == nil {
			if v, ok := pathGet(root, op.IDPath); ok {
				if id := int(rowInt64(v)); id > 0 {
					return []int{id}, nil
				}
			}
		}
	}
	return data.IDs, nil
}

// Update changes a channel's name, models and (unless empty) test model —
// and nothing else: the pool's PUT writes every non-zero field it is sent,
// so the body stays deliberately small.
func (d *Driver) Update(ctx context.Context, id int, name string, models []string, testModel string) error {
	op, err := d.channelOp("update")
	if err != nil {
		return err
	}
	tpl, ok := d.tpl["update"]
	if !ok {
		return fmt.Errorf("dial: dialect %s has no update body template", d.desc.Dialect)
	}
	vars := map[string]any{
		"id":           id,
		"name":         name,
		"modelsJoined": strings.Join(models, ","),
		"models":       models,
		"testModel":    nilIfEmpty(testModel),
	}
	body, err := renderBody(tpl, vars)
	if err != nil {
		return fmt.Errorf("dial: update: render body: %w", err)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	_, err = d.call(ctx, op, map[string]any{"id": id}, raw)
	return err
}

// SetKey replaces the channel's key. It is its own operation (not folded into
// update) because credentials are a sensitive surface: new-api's PUT takes the
// key with the rest of the channel, sub-api's account PUT writes a credentials
// object — both dialects say so with a setKey op in their preset.
func (d *Driver) SetKey(ctx context.Context, id int, key, name string, models []string, testModel, baseURL string) error {
	op, err := d.channelOp("setKey")
	if err != nil {
		return err
	}
	tpl, ok := d.tpl["setKey"]
	if !ok {
		return fmt.Errorf("dial: dialect %s has no setKey body template", d.desc.Dialect)
	}
	vars := map[string]any{
		"id":           id,
		"key":          key,
		"name":         name,
		"modelsJoined": strings.Join(models, ","),
		"models":       models,
		"testModel":    nilIfEmpty(testModel),
		"baseURL":      nilIfEmpty(baseURL),
	}
	body, err := renderBody(tpl, vars)
	if err != nil {
		return fmt.Errorf("dial: setKey: render body: %w", err)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	_, err = d.call(ctx, op, map[string]any{"id": id}, raw)
	return err
}

// DeleteChannel is idempotent: pools do not fail on a missing id.
func (d *Driver) DeleteChannel(ctx context.Context, id int) error {
	op, err := d.channelOp("delete")
	if err != nil {
		return err
	}
	_, err = d.call(ctx, op, map[string]any{"id": id}, nil)
	return err
}

// SetStatus sets the canonical status (enabled/disabled) in the pool.
// changed is the pool's answer: false when the channel already had that
// status — or, with a fresh channel, when the pool's memory cache has not
// learned it yet and nothing happened.
func (d *Driver) SetStatus(ctx context.Context, id int, status Status) (bool, error) {
	op, err := d.channelOp("setStatus")
	if err != nil {
		return false, err
	}
	codec, ok := d.codecs[channelCodecName(d.desc)]
	if !ok {
		return false, fmt.Errorf("dial: channel codec is not defined")
	}
	code, ok := codec.EnumUpstream("status", string(status))
	if !ok {
		return false, fmt.Errorf("dial: status %q is not in the codec's enum", status)
	}
	body, err := json.Marshal(map[string]any{"status": code})
	if err != nil {
		return false, err
	}
	env, err := d.call(ctx, op, map[string]any{"id": id}, body)
	if err != nil {
		return false, err
	}
	// A dialect that answers a bool changed flag gets it; one that answers
	// anything else (an ok envelope, no data) is taken as changed — the call
	// itself succeeded.
	if len(env.Data) == 0 || string(env.Data) == "null" {
		return true, nil
	}
	var changed bool
	if err := json.Unmarshal(env.Data, &changed); err != nil {
		return true, nil
	}
	return changed, nil
}

// ── TestModule ──────────────────────────────────────────────────────────

// TestParams are a channel test's optional parameters; empty ones are not sent.
type TestParams struct {
	Model        string
	EndpointType string
	Stream       bool
}

// TestChannel runs the pool's channel test. A failed test (the envelope says
// not-ok) is a result, not an error.
func (d *Driver) TestChannel(ctx context.Context, id int, p TestParams) (TestResult, error) {
	if !d.Has("test") {
		// 能力降级规则（§7）：方言没声明 test 模块就回答不支持，让调用方
		// 给出"该方言无渠道测试"而不是被当成上游故障。
		return TestResult{}, ErrUnsupported
	}
	spec := d.desc.Modules.Test
	q := []string{}
	if spec.ModelParam != "" && p.Model != "" {
		q = append(q, spec.ModelParam+"="+p.Model)
	}
	if spec.EndpointTypeParam != "" && p.EndpointType != "" {
		q = append(q, spec.EndpointTypeParam+"="+p.EndpointType)
	}
	if spec.StreamParam != "" && p.Stream {
		q = append(q, spec.StreamParam+"=true")
	}
	op := spec.Run
	path := op.Path
	if len(q) > 0 {
		path += "?" + strings.Join(q, "&")
	}
	env, err := d.call(ctx, OpSpec{Method: op.Method, Path: path}, map[string]any{"id": id}, nil)
	if err != nil {
		var rej *Rejected
		if errors.As(err, &rej) && rej.Status == 0 && d.desc.Modules.Test.ResultOKPath == "" {
			// the envelope said not-ok: for a test that is the result
			return TestResult{OK: false, Message: rej.Message}, nil
		}
		return TestResult{}, err
	}
	if okPath := d.desc.Modules.Test.ResultOKPath; okPath != "" {
		// a no-envelope dialect carries the result fields in the body itself
		var root any
		dec := json.NewDecoder(bytes.NewReader(whole(env.Data)))
		dec.UseNumber()
		if err := dec.Decode(&root); err != nil {
			return TestResult{}, fmt.Errorf("pool test: %w", err)
		}
		res := TestResult{OK: true}
		if v, ok := pathGet(root, okPath); ok {
			res.OK = rowBool(v)
		}
		if mp := d.desc.Modules.Test.ResultMessagePath; mp != "" {
			if v, ok := pathGet(root, mp); ok {
				res.Message = rowStr(v)
			}
		}
		if tp := d.desc.Modules.Test.ResultTimePath; tp != "" {
			if v, ok := pathGet(root, tp); ok {
				res.Seconds = rowFloat(v)
			}
		}
		return res, nil
	}
	return TestResult{OK: env.OK, Message: env.Message, Seconds: env.Time}, nil
}

// ── LogModule ───────────────────────────────────────────────────────────

// ExportLogs streams every log with created_at in [start, end] to fn. count
// is how many logs the pool sent; served is the pool's own clock (its Date
// header), zero if it sent none. An error means the window was not read
// whole, though fn may have seen part of it.
func (d *Driver) ExportLogs(ctx context.Context, start, end int64, fn func(Log) error) (count int, served time.Time, err error) {
	if !d.Has("logs") {
		return 0, served, ErrUnsupported
	}
	if d.desc.Modules.Logs.Mode == "paged" {
		return d.exportLogsPaged(ctx, start, end, fn)
	}
	op := d.desc.Modules.Logs.Export
	codec, ok := d.codecs[op.Row]
	if !ok {
		return 0, served, fmt.Errorf("dial: log row codec %q is not defined", op.Row)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.renderPath(op.Path, map[string]any{"start": start, "end": end}), nil)
	if err != nil {
		return 0, served, err
	}
	if err := d.setAuth(ctx, req); err != nil {
		return 0, served, err
	}
	resp, err := d.xhttp.Do(req)
	if err != nil {
		return 0, served, fmt.Errorf("pool log export: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		return 0, served, d.statusErr(op.Path, resp.StatusCode, raw)
	}
	if t, err := http.ParseTime(resp.Header.Get("Date")); err == nil {
		served = t
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	done := false
	pathName := op.Path
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		if done {
			return count, served, fmt.Errorf("pool log export: a line after the trailer")
		}
		// the trailer announces itself with the envelope's ok field
		var lineObj map[string]any
		dec := json.NewDecoder(bytes.NewReader(line))
		dec.UseNumber()
		if json.Unmarshal(line, &lineObj) != nil || lineObj == nil {
			return count, served, fmt.Errorf("pool log export: line %d: bad json", count+1)
		}
		if rawOK, has := pathGet(lineObj, d.desc.Envelope.OK); has {
			ok := rowBool(rawOK)
			if !ok {
				msg := ""
				if d.desc.Envelope.Message != "" {
					if v, has := pathGet(lineObj, d.desc.Envelope.Message); has {
						msg = rowStr(v)
					}
				}
				return count, served, &Rejected{Op: pathName, Message: d.mask(msg)}
			}
			if d.desc.Modules.Logs.Export.TrailerCount != "" {
				var announced int
				if v, has := pathGet(lineObj, d.desc.Modules.Logs.Export.TrailerCount); has {
					announced = int(rowInt64(v))
				}
				if announced != count {
					return count, served, fmt.Errorf("pool log export: the trailer does not count the %d logs read", count)
				}
			}
			done = true
			continue
		}
		row, err := codec.Decode(line)
		if err != nil {
			return count, served, fmt.Errorf("pool log export: line %d: %w", count+1, err)
		}
		lg := logOf(row)
		lg.Content = d.mask(lg.Content)
		lg.Other = d.mask(lg.Other)
		if err := fn(lg); err != nil {
			return count, served, err
		}
		count++
	}
	if err := sc.Err(); err != nil {
		return count, served, fmt.Errorf("pool log export: %w", err)
	}
	if !done {
		return count, served, fmt.Errorf("pool log export: the stream ended without a trailer")
	}
	return count, served, nil
}

// ── row → model ─────────────────────────────────────────────────────────

func channelOf(row Row) Channel {
	ch := Channel{
		ID:           int(row.Int64("id")),
		Type:         int(row.Int64("type")),
		Name:         row.Str("name"),
		Status:       Status(row.Str("status")),
		Group:        row.Str("group"),
		Models:       row.Strs("models"),
		Priority:     row.Int64("priority"),
		Weight:       int(row.Int64("weight")),
		BaseURL:      row.OptStr("baseURL"),
		TestModel:    row.OptStr("testModel"),
		UsedQuota:    row.Int64("usedQuota"),
		Balance:      row.Float("balance"),
		CreatedAt:    row.Int64("createdAt"),
		TestTime:     row.Int64("testTime"),
		ResponseTime: row.Int64("responseTime"),
		AutoBan:      row.OptBool("autoBan"),
		Extra:        row.Extra,
	}
	if ch.Status == "" {
		ch.Status = StatusUnknown
	}
	if row.Bool("multiKey") {
		ch.MultiKey = KeyMaterial{Mode: ModeMulti}
	} else {
		ch.MultiKey = KeyMaterial{Mode: ModeSingle}
	}
	return ch
}

func logOf(row Row) Log {
	return Log{
		ID:                row.Int64("id"),
		CreatedAt:         row.Int64("createdAt"),
		Type:              int(row.Int64("type")),
		ChannelID:         int(row.Int64("channelID")),
		ChannelName:       row.Str("channelName"),
		ModelName:         row.Str("modelName"),
		Quota:             row.Int64("quota"),
		PromptTokens:      row.Int64("promptTokens"),
		CompletionTokens:  row.Int64("completionTokens"),
		UseTime:           row.Int64("useTime"),
		IsStream:          row.Bool("isStream"),
		Content:           row.Str("content"),
		Username:          row.Str("username"),
		TokenName:         row.Str("tokenName"),
		IP:                row.Str("ip"),
		Group:             row.Str("group"),
		RequestID:         row.Str("requestID"),
		UpstreamRequestID: row.Str("upstreamRequestID"),
		Other:             row.Str("other"),
	}
}

// channelRowOf is the write-side's view of a channel: the canonical fields a
// create body template references.
func channelRowOf(ch Channel) Row {
	values := map[string]any{
		"id":        ch.ID,
		"type":      ch.Type,
		"name":      ch.Name,
		"status":    string(ch.Status),
		"group":     ch.Group,
		"models":    ch.Models,
		"priority":  ch.Priority,
		"weight":    ch.Weight,
		"createdAt": ch.CreatedAt,
	}
	if ch.BaseURL != nil {
		values["baseURL"] = *ch.BaseURL
	}
	if ch.TestModel != nil {
		values["testModel"] = *ch.TestModel
	}
	if ch.AutoBan != nil {
		values["autoBan"] = *ch.AutoBan
	}
	return Row{Values: values}
}

// valuesForTemplate exposes the row to a body template as nested maps
// ("channel.name" style references).
func (r Row) valuesForTemplate(codec Codec) map[string]any {
	out := map[string]any{}
	for name := range r.Values {
		out[name] = r.Values[name]
	}
	_ = codec
	return out
}

func channelCodecName(d Descriptor) string {
	if d.Modules.Channels != nil {
		return d.Modules.Channels.List.Row
	}
	return ""
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func rowInt64(v any) int64 {
	switch t := v.(type) {
	case json.Number:
		n, _ := t.Int64()
		return n
	case int64:
		return t
	case float64:
		return int64(t)
	}
	return 0
}
