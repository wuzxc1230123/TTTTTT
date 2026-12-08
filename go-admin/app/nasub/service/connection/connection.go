// Package connection opens the new-api pools stored in the database. Nothing
// it returns or logs comes from an underlying error: those quote URLs and
// new-api's answers, so errors are sorted into fixed texts.
//
// Sync-only, cut down from new-api-sub internal/connection (design doc D6/D9):
// a pool has no database connection — the management API client is all there
// is, and a saved pool takes effect by
// Reload swapping the set in place, not by restarting the process.
package connection

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/secret"
)

const (
	// openTimeout leaves the caller's startup context some time for what follows.
	openTimeout  = 20 * time.Second
	checkTimeout = 30 * time.Second
)

// The sealed columns of a pool. Each ciphertext is bound to pool:<id>:<column>,
// so that it cannot stand in for another column or another pool's.
const (
	colPAT = "pat"
)

func field(id int64, column string) string {
	return "pool:" + strconv.FormatInt(id, 10) + ":" + column
}

// Error is a failure fit for the client; anything else is the database or the
// transport, answered with a fixed text.
type Error struct {
	Status int
	Msg    string
}

func (e *Error) Error() string { return e.Msg }

func errf(status int, format string, args ...any) error {
	return &Error{Status: status, Msg: fmt.Sprintf(format, args...)}
}

// ErrUnavailable means no pool is stored; its text is safe to show.
var ErrUnavailable = errors.New("new-api 连接不可用")

func unavailable(reason string) error { return fmt.Errorf("%w：%s", ErrUnavailable, reason) }

// reasonDecrypt is the fixed text of a pool that cannot be used for what is stored.
const reasonDecrypt = "配置无法解密，主密钥可能已更换，请重新填写全部连接信息"

// ConnConfig is what a pool connects with: the management API's address and
// secret, and the dialect it speaks (always its built-in preset). For new-api
// pools the secret is a PAT; a login-flow dialect stores {"username","password"}
// JSON there, sealed the same way.
type ConnConfig struct {
	BaseURL string
	PAT     string
	Dialect string
	// LoginMode marks the PAT field as 登录凭据（用户名:密码）而非 nap_ PAT：
	// 该站点的渠道受远端平台管控（禁用/删除需联系平台）。
	LoginMode bool
}

// NormalizeBaseURL is the form addresses are stored and compared in.
func NormalizeBaseURL(s string) string { return strings.TrimRight(strings.TrimSpace(s), "/") }

// Validate never quotes a value: its messages reach the settings page and the log.
// 它只校验地址；凭据形态由 validateSecret 在"本次确实提交了新凭据"时校验——
// 存量凭据（如历史遗留的 nap_ PAT 直连站点）的形态问题不该锁死改名等其它编辑。
func (c ConnConfig) Validate() error {
	var errs []error
	u, err := url.Parse(c.BaseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		errs = append(errs, errors.New("地址须为 http(s) 完整地址，且不含用户信息"))
	}
	return errors.Join(errs...)
}

// validateSecret checks the secret's shape: new-api wants login credentials
// user:password (login swaps for a dashboard JWT, auto-renewed). The connect
// probe that runs at save time refuses a wrong one. Only the newly submitted
// value passes through here.
func validateSecret(pat string) error {
	// newapi 站点凭据 = 登录用户名:密码（登录换 dashboard JWT，自动
	// 续期）。nap_ PAT 已随远端 scope 令牌模型退役，不再受理。
	user, pass, ok := strings.Cut(pat, ":")
	if !ok || strings.TrimSpace(user) == "" || strings.TrimSpace(pass) == "" || strings.Contains(pass, ":") {
		return errors.New("凭据须为 登录用户名:密码（new-api 管理员账号）")
	}
	return nil
}

// DialectName is the pool's dialect: the stored one, or new-api when empty
// (every pool saved before dialects existed speaks new-api).
func (c ConnConfig) DialectName() string {
	d := strings.ToLower(strings.TrimSpace(c.Dialect))
	if d == "" {
		return "newapi"
	}
	return d
}

// Pool is one pool as the process uses it. Reason is a fixed text saying
// why it cannot be used, and then only the fields up to QuotaPerUnit (as last
// stored, 0 if never read) are set.
type Pool struct {
	ID              int64
	Name            string
	AcceptNew       bool
	QuotaPerUnit    float64
	ServiceIdentity string // 本系统在该站点的服务身份（用户名）：审计归因「我方 vs 带外」的锚
	Reason          string
	API             newapi.PoolAPI
}

// slot holds a pool as it is now: Retry replaces an unavailable one in place.
type slot struct {
	id, version int64 // of the row Load read
	p           atomic.Pointer[Pool]
}

// Pools is every stored pool, by id. Take List once per request: a pool can
// come back between two calls.
type Pools struct {
	slots []*slot
}

// Fixed answers a Pools of exactly the given pools, in order, the first the
// home. Load builds its set from the stored rows; this one builds it from a
// list the caller already has (the worker's tests around a fake API; any
// future embedding use).
func Fixed(ps ...*Pool) *Pools {
	out := &Pools{slots: make([]*slot, len(ps))}
	for i, p := range ps {
		s := &slot{id: p.ID}
		s.p.Store(p)
		out.slots[i] = s
	}
	return out
}

// The readers below answer for a set that was never loaded too: the runtime
// holds no pool set until Reload first succeeds (a failed startup read leaves
// it nil until the retry pass). A request that reached a nil set here used to
// die on a nil dereference — a template saved for a pool that is not live is
// the service's UpstreamError, not a panic in the handler.

// List is every pool, in id order, the first the home.
func (p *Pools) List() []*Pool {
	if p == nil {
		return nil
	}
	out := make([]*Pool, len(p.slots))
	for i, s := range p.slots {
		out[i] = s.p.Load()
	}
	return out
}

// Get is nil for an id that is not a pool.
func (p *Pools) Get(id int64) *Pool {
	if p == nil {
		return nil
	}
	for _, s := range p.slots {
		if s.id == id {
			return s.p.Load()
		}
	}
	return nil
}

// Home is the pool with the smallest id, whose quota unit the pages show.
func (p *Pools) Home() *Pool {
	if p == nil || len(p.slots) == 0 {
		return nil
	}
	return p.slots[0].p.Load()
}

// RefreshQuotaPerUnit swaps in a copy of pool id carrying qpu: the site pass
// has read a new unit off a healthy site, and the settlement pages price with
// the in-memory unit — waiting for the next reload would keep billing through
// the stale one. Nothing happens when the pool is missing or already at qpu.
func (p *Pools) RefreshQuotaPerUnit(id int64, qpu float64) {
	if p == nil {
		return
	}
	for _, s := range p.slots {
		if s.id != id {
			continue
		}
		cur := s.p.Load()
		if cur == nil || cur.QuotaPerUnit == qpu {
			return
		}
		next := *cur
		next.QuotaPerUnit = qpu
		s.p.Store(&next)
		return
	}
}

// openPool opens row; how new-api's side fails is the pool's Reason. What it
// writes back to the app database (the quota unit, the service identity) is
// a cache for the pages and the next open: a failed write is logged and the
// pool opens all the same — the unit in memory is the one the site just
// answered. Failing the open on it used to cost the whole set (Load) for one
// unwritable row, and nothing reopened a set that never came up.
func openPool(ctx context.Context, orm *gorm.DB, box *secret.Box, row models.Pool) *Pool {
	p := &Pool{ID: int64(row.Id), Name: row.Name, AcceptNew: row.AcceptNew, QuotaPerUnit: row.QuotaPerUnit,
		ServiceIdentity: row.ServiceIdentity}
	c, err := Decrypt(box, row)
	if err != nil {
		p.Reason = reasonDecrypt
		return p
	}
	ctx, cancel := context.WithTimeout(ctx, openTimeout)
	defer cancel()
	api, err := buildPoolAPI(c.BaseURL, c.PAT, c)
	if err != nil {
		p.Reason = reason(err)
		return p
	}
	// 登录模式的站点:连接器的登录会话持久化到站点行(login_session 列,
	// 与凭据同一把 NewAPI 子密钥密封)——进程重启/重建容器后经刷新链接续
	// 同一会话,不再每个重启都产生一个永久登录会话(站点并发会话数有上限,
	// 会话 30 天才过期,累积即锁死)。
	if client, ok := api.(*newapi.Client); ok && c.LoginMode {
		client.SetSessionStore(poolSessionStore(orm, box, int64(row.Id), int(row.Version)))
	}
	if err := api.Ping(ctx); err != nil {
		p.Reason = reason(err)
		return p
	}
	qpu, err := api.Status(ctx)
	if err != nil {
		p.Reason = reason(err)
		return p
	}
	p.QuotaPerUnit = qpu
	p.API = api
	// 只在变化时落库：任意副本（含非写者）启动/重载都会开池，盲写让每个副
	// 本每次都碰这一列。写换算系数的正规围栏路径在 worker/site.go；这里降到
	// 「真实变化事件才写」，行值不变时等价 no-op，交叉副本写churn就此消失。
	if qpu != row.QuotaPerUnit {
		if werr := orm.Model(&models.Pool{}).Where("id = ?", row.Id).Update("quota_per_unit", qpu).Error; werr != nil {
			log.Printf("new-api pool %d: the site's quota unit could not be stored", row.Id)
		}
	}
	// 服务身份锚（失联归因）：站点审计行的操作者与它相等 = 我方推送的回声，
	// 不等 = 站点带外改动。登录模式自带登录名；PAT 模式经 /api/user/self
	// 现读一次并回写站点行，之后的开池不再请求。发现失败不挡开池——归因
	// 降级为「来源不明」。换登录账号/换地址时 Save 把这一列连同登录会话
	// 清掉（Merged.Reconnect），这里按新身份重新发现。
	if client, ok := api.(*newapi.Client); ok {
		identity := p.ServiceIdentity
		if identity == "" {
			identity = client.IdentityHint()
		}
		if identity == "" {
			wctx, wcancel := context.WithTimeout(context.Background(), openTimeout)
			who, werr := client.WhoAmI(wctx)
			wcancel()
			if werr == nil && who != "" {
				identity = who
			}
		}
		p.ServiceIdentity = identity
		if identity != "" && identity != row.ServiceIdentity {
			_ = orm.Model(&models.Pool{}).Where("id = ?", row.Id).
				Update("service_identity", identity).Error
		}
	}
	return p
}

// poolSessionStore is the site row's login-session persistence: the blob is
// the client's session JSON (access token + rotating refresh cookie), sealed
// at rest under "pool:<id>:login_session". Contexts are detached — the
// session outlives whichever open/reload call created it. Writes are fenced
// by the row's version: a save under the pool (Save bumps the version —
// another account, another address) clears the column, and a client still
// open on the earlier row must not write its session back over it.
func poolSessionStore(orm *gorm.DB, box *secret.Box, id int64, version int) newapi.SessionStore {
	field := fmt.Sprintf("pool:%d:login_session", id)
	return newapi.SessionStore{
		Load: func() (string, bool) {
			// 单列取值必须落到结构体上（gorm 对裸 []byte 的 Scan 静默返回
			// 空——这里曾因此每次启动都读不到会话，回落完整登录）。
			var row struct{ LoginSession []byte }
			if err := orm.WithContext(context.Background()).Model(&models.Pool{}).
				Where("id = ?", id).Take(&row).Error; err != nil || len(row.LoginSession) == 0 {
				return "", false
			}
			plain, err := box.NewAPI.Open(field, row.LoginSession)
			if err != nil {
				return "", false
			}
			return string(plain), true
		},
		Save: func(s string) error {
			sealed := box.NewAPI.Seal(field, []byte(s))
			db := orm.WithContext(context.Background()).Model(&models.Pool{}).
				Where("id = ? AND version = ?", id, version).Update("login_session", sealed)
			if db.Error != nil {
				return db.Error
			}
			if db.RowsAffected == 0 {
				return fmt.Errorf("pool %d was re-saved under this session (row version %d)", id, version)
			}
			return nil
		},
	}
}

// Load opens every stored pool at once: one that fails only has its Reason.
// Without pools it is ErrUnavailable; any other error is the app database
// (the stored rows could not be read — nothing is there to open). The set it
// returns is what Reload swaps out, whole.
func Load(ctx context.Context, orm *gorm.DB, box *secret.Box) (*Pools, error) {
	if orm == nil {
		// GetDbByTenant hands back nil until the database is wired — an
		// ordering a router-mounted module cannot refuse. Degrade to the
		// empty set the same way a failed open does, instead of panicking
		// on the first chain call below.
		return nil, errors.New("app database not configured")
	}
	var rows []models.Pool
	if err := orm.Order("id").Find(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, unavailable("尚未配置")
	}
	pools := &Pools{slots: make([]*slot, len(rows))}
	var wg sync.WaitGroup
	for i, row := range rows {
		s := &slot{id: int64(row.Id), version: int64(row.Version)}
		pools.slots[i] = s
		wg.Go(func() {
			s.p.Store(openPool(ctx, orm, box, row))
		})
	}
	wg.Wait()
	return pools, nil
}

// Decrypt opens a stored row.
func Decrypt(box *secret.Box, row models.Pool) (ConnConfig, error) {
	c := ConnConfig{BaseURL: row.BaseUrl, Dialect: row.Dialect}
	for _, f := range []struct {
		column string
		sealed []byte
		dst    *string
	}{{colPAT, row.Pat, &c.PAT}} {
		if len(f.sealed) == 0 {
			continue
		}
		plain, err := box.NewAPI.Open(field(int64(row.Id), f.column), f.sealed)
		if err != nil {
			return ConnConfig{}, err
		}
		*f.dst = string(plain)
	}
	// 凭据形态识别："user:password" = 登录模式（远端平台管控渠道下线）
	_, _, c.LoginMode = strings.Cut(c.PAT, ":")
	return c, nil
}

// seal is the sealed column of c for pool id; the other columns are the caller's.
func seal(box *secret.Box, id int, c ConnConfig) (pat []byte) {
	if c.PAT != "" {
		pat = box.NewAPI.Seal(field(int64(id), colPAT), []byte(c.PAT))
	}
	return pat
}

// Input is what the pool form sends. An empty value keeps the stored one, and
// so does a nil AcceptNew. Dialect empty keeps the stored dialect (new pools
// without one speak new-api).
type Input struct {
	Name                 string `json:"name"`
	AcceptNew            *bool  `json:"accept_new"`
	BaseURL              string `json:"base_url"`
	PAT                  string `json:"pat"` // 登录凭据：用户名:密码（登录换 dashboard JWT，自动续期）
	Dialect              string `json:"dialect"`
	ConfirmAddressChange bool   `json:"confirm_address_change"`
}

// Merged is an Input applied to a stored pool, or to none for a new one.
type Merged struct {
	ID        int64 // 0 for a new pool
	Name      string
	AcceptNew bool
	Config    ConnConfig
	Version   int      // of the row it was merged onto
	Fields    []string // names of what changes
	// Reconnect says the pool now reaches the site as someone or something
	// else — another address, another dialect, or a credential that logs in
	// as another user. What the row remembers of the old sessions goes with
	// it: Save clears the stored login session and the service identity.
	Reconnect bool
}

// Merge applies in to pool id, or to a new pool for id 0. Moving the address
// needs the PAT again and an explicit confirmation: the stored PAT must never go
// to a new address, and channel ids mean nothing on another new-api. A row that
// cannot be decrypted has nothing to keep, so everything it held must be sent
// again. Two pools on one new-api would count its logs twice. Every error is
// fit for the client.
func Merge(orm *gorm.DB, box *secret.Box, id int64, in Input) (Merged, error) {
	in.Name = strings.TrimSpace(in.Name)
	in.PAT = strings.TrimSpace(in.PAT)
	var rows []models.Pool
	if err := orm.Order("id").Find(&rows).Error; err != nil {
		return Merged{}, err
	}
	row := models.Pool{AcceptNew: true}
	exists := id != 0
	if exists {
		i := slices.IndexFunc(rows, func(r models.Pool) bool { return int64(r.Id) == id })
		if i < 0 {
			return Merged{}, errf(http.StatusNotFound, "站点不存在")
		}
		row = rows[i]
	}
	old, err := Decrypt(box, row)
	if exists && err != nil {
		old = ConnConfig{BaseURL: row.BaseUrl}
		if in.PAT == "" {
			return Merged{}, errf(http.StatusBadRequest, "已保存的配置无法解密，请重新填写全部连接信息")
		}
	}
	next := old
	if v := NormalizeBaseURL(in.BaseURL); v != "" {
		next.BaseURL = v
	}
	if exists && next.BaseURL != old.BaseURL {
		if in.PAT == "" {
			return Merged{}, errf(http.StatusBadRequest, "修改地址时必须同时填写新的 PAT")
		}
		if !in.ConfirmAddressChange {
			return Merged{}, errf(http.StatusBadRequest, "修改地址须确认：换到另一个 new-api 后已有渠道会对不上")
		}
	}
	// the dialect: empty keeps the stored one (new pools speak new-api);
	// 先应用方言，凭据形态按（可能是新提交的）方言校验
	if in.Dialect != "" {
		next.Dialect = strings.ToLower(strings.TrimSpace(in.Dialect))
	}
	if in.PAT != "" {
		// 新凭据才做形态校验：存量凭据（历史遗留的 nap_ PAT 直连站点）不锁死
		// 改名等其它编辑——它当前直连工作正常，只在本站点下次换凭据时才强制迁移
		if err := validateSecret(in.PAT); err != nil {
			return Merged{}, errf(http.StatusBadRequest, "%s", err.Error())
		}
		next.PAT = in.PAT
	} else if !exists {
		// 新站点必须带凭据；留空 = 保持现有凭据只对已保存的站点成立
		return Merged{}, errf(http.StatusBadRequest, "凭据不能为空（新建站点必须填写登录凭据）")
	}
	m := Merged{ID: id, Version: row.Version, Config: next}
	if in.Name != "" {
		m.Name = in.Name
	} else {
		m.Name = row.Name
	}
	m.AcceptNew = row.AcceptNew
	if err := next.Validate(); err != nil {
		return Merged{}, errf(http.StatusBadRequest, "%s", strings.ReplaceAll(err.Error(), "\n", "；"))
	}
	// the dialect must be known: a pool saved with a broken dialect would
	// fail forever after (fail fast, §12)
	if !KnownDialect(next.DialectName()) {
		return Merged{}, errf(http.StatusBadRequest, "未知站点类型 %q（支持：NewAPI）", next.DialectName())
	}
	if in.AcceptNew != nil {
		m.AcceptNew = *in.AcceptNew
	}
	if n := utf8.RuneCountInString(m.Name); n < 1 || n > 40 || strings.ContainsFunc(m.Name, unicode.IsControl) {
		return Merged{}, errf(http.StatusBadRequest, "站点名称须为 1–40 个字符且不含控制字符")
	}
	for _, r := range rows {
		switch {
		case int64(r.Id) == id:
		case r.Name == m.Name:
			return Merged{}, errf(http.StatusBadRequest, "站点名称已被使用")
		case strings.EqualFold(r.BaseUrl, next.BaseURL):
			return Merged{}, errf(http.StatusBadRequest, "该 new-api 已配置为站点「%s」，同一个 new-api 不能配置两次", r.Name)
		}
	}
	for _, f := range []struct {
		name     string
		was, now string
	}{{"name", row.Name, m.Name}, {"accept_new", strconv.FormatBool(row.AcceptNew), strconv.FormatBool(m.AcceptNew)},
		{"base_url", old.BaseURL, next.BaseURL}, {"pat", old.PAT, next.PAT},
		{"dialect", old.DialectName(), next.DialectName()}} {
		if f.was != f.now {
			m.Fields = append(m.Fields, f.name)
		}
	}
	// 换登录身份/地址/方言：站点行里持久化的登录会话与服务身份是旧身份留
	// 下的，留着就是下一次开池时拿旧账号的会话继续用、拿旧用户名做「我方」
	// 归因。同一账号只改密码不算换：会话仍属于这个用户，而重新登录会在站
	// 点上多占一个并发会话名额（见 openPool）。
	m.Reconnect = next.BaseURL != old.BaseURL || next.DialectName() != old.DialectName() ||
		next.PAT != old.PAT && !sameLogin(old.PAT, next.PAT)
	return m, nil
}

// sameLogin reports whether two credentials log in as the same user: only two
// login credentials (user:password) naming a non-empty user can — a retired
// nap_ PAT says nothing about who it is, so a change to or from one is never
// the same login.
func sameLogin(a, b string) bool {
	who := loginName(b)
	return who != "" && who == loginName(a)
}

// loginName is the user a login credential names ("" for anything else).
func loginName(pat string) string {
	user, _, ok := strings.Cut(pat, ":")
	if !ok {
		return ""
	}
	return strings.TrimSpace(user)
}

// ErrConflict: the pool changed meanwhile, or another took its name or
// address.
var ErrConflict = errors.New("保存冲突，站点已被他人修改，请刷新后重试")

// Save stores m, a new pool for ID 0, and returns its id. The caller Reloads.
// A new row is created before its secrets are sealed: the ciphertext is bound
// to pool:<id>:<column>, and the id only exists once the row does.
func Save(ctx context.Context, orm *gorm.DB, box *secret.Box, m Merged, by int) (int64, error) {
	var id int64
	err := orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if m.ID == 0 {
			row := models.Pool{Name: m.Name, BaseUrl: m.Config.BaseURL, AcceptNew: m.AcceptNew, UpdatedBy: by,
				Dialect: m.Config.DialectName()}
			if err := tx.Create(&row).Error; err != nil {
				return err
			}
			pat := seal(box, row.Id, m.Config)
			id = int64(row.Id)
			return tx.Model(&models.Pool{}).Where("id = ?", row.Id).
				Updates(map[string]any{"pat": pat}).Error
		}
		pat := seal(box, int(m.ID), m.Config)
		upd := map[string]any{"name": m.Name, "base_url": m.Config.BaseURL, "pat": pat,
			"accept_new": m.AcceptNew, "version": m.Version + 1, "updated_by": by,
			"dialect": m.Config.DialectName()}
		if m.Reconnect {
			// 旧身份的登录会话与服务身份随旧身份作废：下一次开池按新凭据重
			// 新登录、重新确认身份（openPool）。
			upd["login_session"], upd["service_identity"] = nil, ""
		}
		db := tx.Model(&models.Pool{}).Where("id = ? AND version = ?", m.ID, m.Version).Updates(upd)
		if db.Error != nil {
			return db.Error
		}
		if db.RowsAffected == 0 {
			return ErrConflict
		}
		id = m.ID
		return nil
	})
	if err != nil {
		return 0, err
	}
	return id, nil
}

// Step is one stage of Check. Message is a fixed text.
type Step struct {
	Name    string `json:"name"`
	OK      bool   `json:"ok"`
	Message string `json:"message,omitempty"`
}

// Check tries m stage by stage and stops at the first failure: the dialect,
// the management API, the status API, and the duplicate check — the same
// site configured as another pool. That last one used to compare log
// request ids; with the log sync gone it compares the management address
// itself (normalized), which catches the mistake it existed for.
func Check(ctx context.Context, orm *gorm.DB, box *secret.Box, m Merged) (steps []Step, ok bool) {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	step := func(name string, err error) bool {
		s := Step{Name: name, OK: err == nil}
		if err != nil {
			s.Message = reason(err)
		}
		steps = append(steps, s)
		return s.OK
	}
	c := m.Config
	api, err := buildPoolAPI(c.BaseURL, c.PAT, c)
	if err != nil {
		steps = append(steps, Step{Name: "站点类型", OK: false, Message: reason(err)})
		return steps, false
	}
	if !step("管理接口", api.Ping(ctx)) {
		return steps, false
	}
	qpu, statusErr := api.Status(ctx)
	if !step("状态接口", statusErr) {
		return steps, false
	}
	// 额度单位一致性：结算定价统一用 home 池（最小 id）的单位；快照管线按
	// factor() 把各池消耗折算到主站口径，所以单位不一致只提示、不拦截——这
	// 一步是告诉运营方换算关系（见 unitConsistencyStep）。库不可用或候选没
	// 读出单位则跳过。
	if qpu > 0 && orm != nil {
		steps = append(steps, unitConsistencyStep(orm, m.ID, qpu))
		if !steps[len(steps)-1].OK {
			return steps, false
		}
	}
	// TODO(P2 keyprobe): the key DSN's connectivity and its column grants are
	// checked here once keyprobe is migrated (design doc D15).
	s := duplicateStep(orm, box, m.ID, c.BaseURL)
	return append(steps, s), s.OK
}

// unitConsistencyStep compares the candidate site's quota unit with the home
// pool's (the smallest id among the other stored pools that has published one).
// A mismatch is NOT a failure: the snapshot pipeline scales every pool's usage
// into the home unit via factor() (home_qpu/pool_qpu), so异单位站点接入后其
// 渠道的消耗与结算金额仍然正确 —— the step exists to TELL the operator the
// conversion relationship, not to gate it. The candidate that IS the
// smallest-id pool (the home itself, the pricing base) skips the comparison:
// its unit defines the base.
func unitConsistencyStep(orm *gorm.DB, id int64, qpu float64) Step {
	var smallest models.Pool
	err := orm.WithContext(context.Background()).
		Where("quota_per_unit > 0").Order("id").First(&smallest).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Step{Name: "额度单位", OK: true, Message: fmt.Sprintf("首个站点，其额度单位 %g 即结算换算基准", qpu)}
	}
	if err != nil {
		return Step{Name: "额度单位", OK: true, Message: "应用库暂不可读，未能比对"}
	}
	if id == int64(smallest.Id) {
		return Step{Name: "额度单位", OK: true, Message: fmt.Sprintf("候选即结算基准站点「%s」（%g）", smallest.Name, qpu)}
	}
	if smallest.QuotaPerUnit == qpu {
		return Step{Name: "额度单位", OK: true, Message: fmt.Sprintf("与站点「%s」一致（%g）", smallest.Name, qpu)}
	}
	ratio := smallest.QuotaPerUnit / qpu
	return Step{Name: "额度单位", OK: true, Message: fmt.Sprintf(
		"与主站点「%s」单位不一致（该站 %g : 主站 %g）：消耗将按换算系数 %g 自动折算为主站点口径，结算金额正确，无需调整",
		smallest.Name, qpu, smallest.QuotaPerUnit, ratio)}
}

// normalizeBaseURL answers the comparable form of a management address:
// scheme-insensitive (http/https of the same host is the same site behind
// TLS termination), default ports dropped, trailing slash dropped, host
// lowercased. Unparsable addresses compare as their trimmed raw text.
func normalizeBaseURL(raw string) string {
	s := strings.TrimSpace(raw)
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return strings.ToLower(s)
	}
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if port == "80" || port == "443" {
		port = ""
	}
	if port != "" {
		host += ":" + port
	}
	path := strings.TrimRight(u.Path, "/")
	return host + path
}

// duplicateStep fails when another stored pool already answers at the same
// normalized address: the same new-api configured twice would double-count
// its channels. A nil orm (tests without a database) skips the check rather
// than fail it.
func duplicateStep(orm *gorm.DB, box *secret.Box, id int64, baseURL string) Step {
	s := Step{Name: "重复检测", OK: true}
	if orm == nil {
		s.Message = "未连接应用库，未能比对"
		return s
	}
	want := normalizeBaseURL(baseURL)
	var rows []models.Pool
	if err := orm.WithContext(context.Background()).Find(&rows).Error; err != nil {
		log.Printf("duplicate check against the stored pools: %v", err)
		s.Message = "应用库暂时无法比对"
		return s
	}
	for _, r := range rows {
		if int64(r.Id) == id {
			continue
		}
		// 未解密的存量地址无法归一化比较：跳过而不是误报。
		plain, derr := Decrypt(box, r)
		if derr != nil {
			continue
		}
		if normalizeBaseURL(plain.BaseURL) == want {
			s.OK = false
			s.Message = fmt.Sprintf("该地址与站点「%s」(#%d) 相同：同一个站点不能配置两次", r.Name, r.Id)
			return s
		}
	}
	return s
}

// reason turns an error of the connection into a fixed text. It must not grow a
// %v or a %w: see the package comment.
func reason(err error) string {
	var rejected *newapi.Rejected
	var op *net.OpError
	switch {
	case errors.As(err, &rejected):
		if rejected.Status == http.StatusUnauthorized || rejected.Status == http.StatusForbidden {
			return "new-api 拒绝了 PAT，请检查令牌和权限"
		}
		return "new-api 拒绝了请求"
	case errors.Is(err, context.DeadlineExceeded):
		return "连接超时"
	case errors.As(err, &op):
		if op.Timeout() {
			return "连接超时"
		}
		return "无法连接到服务器"
	}
	return "连接失败"
}

// RetryOnce opens again each pool that is unavailable, and puts it in place
// once it opens. Only the row Load read: a changed one belongs to the next
// Reload. A pool still down takes the reason of this attempt — the pages
// show why it cannot be used now, not why it could not an hour ago. The
// worker owns this schedule.
func (p *Pools) RetryOnce(ctx context.Context, orm *gorm.DB, box *secret.Box) {
	for _, s := range p.slots {
		if s.p.Load().Reason == "" {
			continue
		}
		var row models.Pool
		if err := orm.WithContext(ctx).First(&row, "id = ?", s.id).Error; err != nil || int64(row.Version) != s.version {
			continue
		}
		if ctx.Err() != nil {
			return // stopping: a cancelled probe says nothing about the site
		}
		next := openPool(ctx, orm, box, row)
		if next.Reason == "" {
			log.Printf("new-api pool %d is back", s.id)
		}
		s.p.Store(next)
	}
}

// LoginModePoolIDs answers which newapi pools use 登录凭据（用户名:密码）
// rather than a nap_ PAT — the channels service marks such pools' channels
// as platform-managed (禁用/删除需联系远端平台).
func LoginModePoolIDs(ctx context.Context, orm *gorm.DB, box *secret.Box) map[int64]bool {
	if box == nil {
		return map[int64]bool{}
	}
	var rows []models.Pool
	if err := orm.WithContext(ctx).Where("dialect = '' OR dialect = 'newapi'").Find(&rows).Error; err != nil {
		return map[int64]bool{}
	}
	out := map[int64]bool{}
	for _, r := range rows {
		plain, err := box.NewAPI.Open(field(int64(r.Id), colPAT), r.Pat)
		if err != nil || len(plain) == 0 {
			continue
		}
		if _, pass, ok := strings.Cut(string(plain), ":"); ok && pass != "" {
			out[int64(r.Id)] = true
		}
	}
	return out
}
