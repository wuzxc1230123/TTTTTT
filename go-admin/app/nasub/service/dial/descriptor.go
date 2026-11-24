package dial

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// AuthKind enumerates how a driver authenticates to a pool.
const (
	AuthStatic = "static" // one header with a fixed prefix and the pool's secret
	AuthLogin  = "login"  // a login flow (session); needs a dedicated driver
)

// Descriptor is a dialect's full declaration: how to authenticate, where the
// envelope keeps its fields, which modules the dialect has, how each
// operation is called, and how every payload's fields map to the canonical
// models (the codecs). Parsing is strict — unknown keys are errors — and
// Validate enforces the structural rules, so a saved pool's descriptor is
// always executable (fail fast, design doc §12).
type Descriptor struct {
	Version  int                  `json:"version"`
	Dialect  string               `json:"dialect"`
	Auth     AuthSpec             `json:"auth"`
	Envelope EnvelopeSpec         `json:"envelope"`
	Units    *UnitsSpec           `json:"units,omitempty"`
	Modules  ModulesSpec          `json:"modules"`
	Codecs   map[string]CodecSpec `json:"codecs"`
}

// AuthSpec is the authentication half. Kind static is fully declarative;
// kind login is the cookie/token capture flow the generic driver runs
// itself; anything else (passkeys, MFA flows) needs a dedicated driver.
type AuthSpec struct {
	Kind      string     `json:"kind"` // static | login
	Header    string     `json:"header,omitempty"`
	Prefix    string     `json:"prefix,omitempty"`
	PatPrefix string     `json:"patPrefix,omitempty"` // the secret's own prefix, for save-time checks
	Login     *LoginSpec `json:"login,omitempty"`
}

// LoginSpec declares the login-flow dialect's credential exchange: post the
// credentials to Path, then carry the token (read from TokenPath in the
// response body) or the named cookie on every later call. ExpiresPath, when
// declared, reads the token's lifetime in seconds from the same response: the
// driver re-logins proactively just before expiry instead of discovering it
// via a failed call — sites that rate-limit re-issuance reject the 401-driven
// relogin and the pool would stay offline until the window passes.
//
// RefreshPath/RefreshTokenPath/RefreshTokenField declare the branch's
// token-refresh flow (same session renewal): when present, an expiring token
// is refreshed via POST RefreshPath with body {refreshTokenField:
// <refreshToken>}, the new token/expiry read from TokenPath/ExpiresPath and
// the next refresh token from RefreshTokenPath — no new login session is
// created, so per-account session caps are never hit.
type LoginSpec struct {
	Path              string `json:"path"`
	UsernameField     string `json:"usernameField"`
	PasswordField     string `json:"passwordField"`
	TokenPath         string `json:"tokenPath,omitempty"`         // response-body path of the token
	ExpiresPath       string `json:"expiresPath,omitempty"`       // response-body path of the token lifetime (seconds)
	Cookie            string `json:"cookie,omitempty"`            // Set-Cookie name to capture
	RefreshPath       string `json:"refreshPath,omitempty"`       // token-refresh endpoint (POST)
	RefreshTokenPath  string `json:"refreshTokenPath,omitempty"`  // response-body path of the next refresh token
	RefreshTokenField string `json:"refreshTokenField,omitempty"` // request-body field carrying the refresh token
}

// EnvelopeSpec locates the response envelope's fields inside every payload.
// OK is a boolean path (new-api's success); OKZero is the code==0 style some
// dialects use — set one, not both.
type EnvelopeSpec struct {
	OK      string `json:"ok,omitempty"`
	OKZero  string `json:"okZero,omitempty"`
	Message string `json:"message,omitempty"`
	Data    string `json:"data"`
	Time    string `json:"time,omitempty"`
}

// UnitsSpec is where the pool publishes its quota-to-dollar rate: either
// probed from a path (new-api's /api/status) or a static rate for dialects
// with a fixed internal unit (sub2api meters dollars natively, so its rate
// is just a scale: 1 dollar = Static quota).
type UnitsSpec struct {
	Path   string  `json:"path,omitempty"`
	Field  string  `json:"field,omitempty"`
	Static float64 `json:"static,omitempty"`
}

// ModulesSpec is the dialect's module inventory; an absent module is a
// capability the pool does not have (Check reports it, the business degrades).
type ModulesSpec struct {
	Status   *StatusSpec   `json:"status,omitempty"`
	Groups   *GroupsSpec   `json:"groups,omitempty"`
	Channels *ChannelsSpec `json:"channels,omitempty"`
	Test     *TestSpec     `json:"test,omitempty"`
	Logs     *LogsSpec     `json:"logs,omitempty"`
	MultiKey *MultiKeySpec `json:"multikey,omitempty"`
}

type StatusSpec struct {
	Ping OpSpec `json:"ping"`
}

type GroupsSpec struct {
	List OpSpec `json:"list"`
}

type ChannelsSpec struct {
	List      OpSpec `json:"list"`                // 必需：方言声明渠道模块就必须能列出
	Get       OpSpec `json:"get,omitempty"`       // 可选：缺失时 GetChannel 回 ErrUnsupported
	Create    OpSpec `json:"create,omitempty"`    // 可选
	Update    OpSpec `json:"update,omitempty"`    // 可选
	Delete    OpSpec `json:"delete,omitempty"`    // 可选
	SetStatus OpSpec `json:"setStatus,omitempty"` // 可选
	SetKey    OpSpec `json:"setKey,omitempty"`    // 可选：改 Key（credentials 敏感字段，独立于 update）
}

type TestSpec struct {
	Run               OpSpec `json:"run"`
	ModelParam        string `json:"modelParam,omitempty"`
	EndpointTypeParam string `json:"endpointTypeParam,omitempty"`
	StreamParam       string `json:"streamParam,omitempty"`
	// 结果字段（相对响应根）。缺省时用包络的 ok/message/time；无包络方言
	// （失败也是 2xx 结果）在这里声明自己的结果字段。
	ResultOKPath      string `json:"resultOkPath,omitempty"`
	ResultMessagePath string `json:"resultMessagePath,omitempty"`
	ResultTimePath    string `json:"resultTimePath,omitempty"`
}

type LogsSpec struct {
	Export OpSpec `json:"export"`
	// Mode ndjson（new-api 式流）或 paged（分页 JSON 列表）。
	Mode string `json:"mode"`
	// paged 模式专用：数据在 dataPath 内的位置、总数与分页参数名，
	// 以及行内时间字段（RFC3339 或 unix 秒；行按其倒序假设）。
	RowsPath       string `json:"rowsPath,omitempty"`
	TotalPath      string `json:"totalPath,omitempty"`
	PageParam      string `json:"pageParam,omitempty"`      // 默认 page
	PageSizeParam  string `json:"pageSizeParam,omitempty"`  // 默认 page_size
	PageSize       int    `json:"pageSize,omitempty"`       // 默认 50
	CreatedAtField string `json:"createdAtField,omitempty"` // 默认 createdAt
}

type MultiKeySpec struct {
	Manage OpSpec `json:"manage"`
}

// OpSpec is one operation binding: how to call it and how to read it.
// Method and Path follow net/http's mux conventions ("GET /api/channel/:id");
// {{placeholders}} in the path are the call's variables (page/start/end/…).
type OpSpec struct {
	Method       string          `json:"method"`
	Path         string          `json:"path"`
	DataPath     string          `json:"dataPath,omitempty"` // 该操作的数据位置覆盖；"$" = 整个响应体
	Paging       string          `json:"paging,omitempty"`   // page | single (list operations)
	Row          string          `json:"row,omitempty"`      // codec name, or plainString
	RowsPath     string          `json:"rowsPath,omitempty"`
	TotalPath    string          `json:"totalPath,omitempty"`
	Body         json.RawMessage `json:"body,omitempty"`   // request body template (design doc §5.2)
	IDPath       string          `json:"idPath,omitempty"` // create 响应里新 id 的位置（$.data.id）；缺省找 $.ids/$.id
	Stream       string          `json:"stream,omitempty"` // ndjson
	TrailerOK    string          `json:"trailerOk,omitempty"`
	TrailerCount string          `json:"trailerCount,omitempty"`
}

// CodecSpec is the declared form of one codec: canonical field name → spec,
// plus the upstream paths kept verbatim.
type CodecSpec struct {
	Fields map[string]FieldSpec `json:"fields"`
	Keep   []string             `json:"keep,omitempty"`
}

// Parse reads a descriptor strictly (unknown keys are errors) and validates it.
func ParseDescriptor(data []byte) (Descriptor, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	dec.UseNumber() // consts and defaults keep json.Number: coerce wants it, float64 fails
	var d Descriptor
	if err := dec.Decode(&d); err != nil {
		return Descriptor{}, fmt.Errorf("descriptor: %w", err)
	}
	if err := d.Validate(); err != nil {
		return Descriptor{}, fmt.Errorf("descriptor %s: %w", d.Dialect, err)
	}
	return d, nil
}

// Validate enforces the structural rules a descriptor must keep for the
// generic driver to run it.
func (d *Descriptor) Validate() error {
	if d.Version < 1 {
		return fmt.Errorf("version must be >= 1")
	}
	if !dialectName(d.Dialect) {
		return fmt.Errorf("dialect %q is not a lower-case name", d.Dialect)
	}
	switch d.Auth.Kind {
	case AuthStatic:
		if d.Auth.Header == "" || d.Auth.Prefix == "" {
			return fmt.Errorf("auth static needs header and prefix")
		}
	case AuthLogin:
		if d.Auth.Login == nil || d.Auth.Login.Path == "" {
			return fmt.Errorf("auth login needs a login path")
		}
		if (d.Auth.Login.Cookie == "") == (d.Auth.Login.TokenPath == "") {
			return fmt.Errorf("auth login needs exactly one of cookie or tokenPath")
		}
		if d.Auth.Header == "" {
			d.Auth.Header = "Authorization"
		}
		if d.Auth.Login.Cookie == "" && d.Auth.Prefix == "" {
			d.Auth.Prefix = "Bearer "
		}
	default:
		return fmt.Errorf("auth kind %q is not one of static|login", d.Auth.Kind)
	}
	// ok 与 okZero 都为空 = 该方言没有成功信封（纯 JSON + HTTP 状态码表达
	// 成败，如 sub-api）；此时任何 2xx 都视为成功，失败靠 4xx/5xx。
	if d.Envelope.Data == "" {
		return fmt.Errorf("envelope needs a data path")
	}
	for name, spec := range d.Codecs {
		if _, err := NewCodec(name, spec.Fields, spec.Keep); err != nil {
			return err
		}
	}
	if d.Modules.Status != nil {
		if err := d.Modules.Status.Ping.base(); err != nil {
			return fmt.Errorf("status.ping: %w", err)
		}
	}
	if d.Modules.Groups != nil {
		if err := d.Modules.Groups.List.base(); err != nil {
			return fmt.Errorf("groups.list: %w", err)
		}
	}
	if d.Modules.Channels != nil {
		c := *d.Modules.Channels
		if err := c.List.base(); err != nil {
			return fmt.Errorf("channels.list: %w", err)
		}
		if c.List.Paging != "page" && c.List.Paging != "single" {
			return fmt.Errorf("channels.list: paging %q is not page|single", c.List.Paging)
		}
		if c.List.Paging == "page" && !strings.Contains(c.List.Path, "{{page}}") {
			return fmt.Errorf("channels.list: page paging needs {{page}} in the path")
		}
		if c.List.RowsPath == "" {
			return fmt.Errorf("channels.list: rowsPath is required")
		}
		if err := d.codecRef("channels.list", c.List.Row); err != nil {
			return err
		}
		optional := []struct {
			name string
			op   OpSpec
		}{{"get", c.Get}, {"create", c.Create}, {"update", c.Update}, {"delete", c.Delete}, {"setStatus", c.SetStatus}, {"setKey", c.SetKey}}
		for _, op := range optional {
			if op.op.Method == "" {
				continue // 未声明 = 该方言没有此操作，驱动回 ErrUnsupported
			}
			if err := op.op.base(); err != nil {
				return fmt.Errorf("channels.%s: %w", op.name, err)
			}
			switch op.name {
			case "get", "delete", "setStatus":
				if !strings.Contains(op.op.Path, ":id") {
					return fmt.Errorf("channels.%s path must carry :id", op.name)
				}
			}
			// setKey 不校验 path 形态：new-api 走 PUT /api/channel/（id 在
			// body），sub-api 走 PUT accounts/:id，两种都合法。
		}
		if c.Get.Method != "" {
			if err := d.codecRef("channels.get", c.Get.Row); err != nil {
				return err
			}
		}
	}
	if d.Modules.Test != nil {
		if err := d.Modules.Test.Run.base(); err != nil {
			return fmt.Errorf("test.run: %w", err)
		}
		if !strings.Contains(d.Modules.Test.Run.Path, ":id") {
			return fmt.Errorf("test.run path must carry :id")
		}
	}
	if d.Modules.Logs != nil {
		if err := d.Modules.Logs.Export.base(); err != nil {
			return fmt.Errorf("logs.export: %w", err)
		}
		e := d.Modules.Logs.Export
		if err := d.codecRef("logs.export", e.Row); err != nil {
			return err
		}
		switch d.Modules.Logs.Mode {
		case "ndjson":
			if e.Stream != "ndjson" {
				return fmt.Errorf("logs.export: ndjson mode needs stream=ndjson")
			}
			if !strings.Contains(e.Path, "{{start}}") || !strings.Contains(e.Path, "{{end}}") {
				return fmt.Errorf("logs.export: path must carry {{start}} and {{end}}")
			}
		case "paged":
			if e.Stream != "" {
				return fmt.Errorf("logs.export: paged mode must not declare a stream")
			}
			if e.RowsPath == "" {
				return fmt.Errorf("logs.export: paged mode needs rowsPath")
			}
			if !strings.Contains(e.Path, "{{page}}") || !strings.Contains(e.Path, "{{pageSize}}") {
				return fmt.Errorf("logs.export: paged mode path must carry {{page}} and {{pageSize}}")
			}
		default:
			return fmt.Errorf("logs.export: mode %q is not ndjson|paged", d.Modules.Logs.Mode)
		}
	}
	if d.Modules.MultiKey != nil {
		if err := d.Modules.MultiKey.Manage.base(); err != nil {
			return fmt.Errorf("multikey.manage: %w", err)
		}
	}
	return nil
}

func (d *Descriptor) codecRef(where, name string) error {
	if name == "" {
		return fmt.Errorf("%s: row codec is required", where)
	}
	if name == "plainString" {
		return nil
	}
	if _, ok := d.Codecs[name]; !ok {
		return fmt.Errorf("%s: row codec %q is not defined", where, name)
	}
	return nil
}

// opBase is an operation's shared structural rules.
func opBase(method, path string) error {
	switch method {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete:
	default:
		return fmt.Errorf("method %q is not one of GET|POST|PUT|DELETE", method)
	}
	if !strings.HasPrefix(path, "/") {
		return fmt.Errorf("path %q must start with /", path)
	}
	return nil
}

func (o OpSpec) base() error { return opBase(o.Method, o.Path) }

func dialectName(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_':
		default:
			return false
		}
	}
	return true
}

// HasModules reports whether the descriptor declares any module at all.
func (d *Descriptor) HasModules() bool {
	m := d.Modules
	return m.Status != nil || m.Groups != nil || m.Channels != nil ||
		m.Test != nil || m.Logs != nil || m.MultiKey != nil
}
