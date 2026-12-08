package channels

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	jwtsdk "github.com/go-admin-team/go-admin-core/v2/sdk"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
)

// 一次匹配上号的端到端基座（提交幂等 / 供应商治理口径 / 扇出并发的测试
// 共用）：两个站点替身（可再加）、一个渠道分组、调用方给定的模板；平台管理
// 员 7 与供应商 8（档案 level 1，create_by 7）。sdk.Runtime 的 "*" 租户槽指到
// 测试库——Service 层读 runtime.Orm()。

var submissionDBRun atomic.Int64

// pushGate 量出同时在途的建渠道请求数：在途凑够 quorum 才放行（并行度才测
// 得出来）；被并发上限挡住、等到超时也放行，此后不再等。
type pushGate struct {
	inFlight atomic.Int32
	peak     atomic.Int32
	quorum   int32
	open     atomic.Bool
}

func (g *pushGate) enter() {
	n := g.inFlight.Add(1)
	for p := g.peak.Load(); n > p && !g.peak.CompareAndSwap(p, n); p = g.peak.Load() {
	}
	deadline := time.Now().Add(1500 * time.Millisecond)
	for g.inFlight.Load() < g.quorum && !g.open.Load() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	g.open.Store(true)
}

func (g *pushGate) leave() { g.inFlight.Add(-1) }

// submissionAPI 是一个站点的替身：记下建渠道/改密钥/删除的请求，按次序发
// 远端 id；读回（回填缓存用）给出它建出的行。推送是并行的，访问都上锁。
// 开关：failKey 改密钥一律失败；failCreate 建渠道一律失败；hideList 列表
// 读不到它建出的行（站点列表缓存的空窗），回填只能按 id 点读；failRead 连
// 点读也失败；gate 非 nil 时量在途峰值。
type submissionAPI struct {
	newapi.PoolAPI
	mu         sync.Mutex
	pushed     []newapi.CreateRequest
	setKeys    []string
	deleted    []int
	rows       []newapi.ListedChannel
	next       int
	failKey    bool
	failCreate bool
	// panicCreate 建渠道直接 panic（适配器/响应解码炸了）：只烧掉这一条命中；
	// panicAsks 数它被问了几次。
	panicCreate bool
	panicAsks   atomic.Int32
	hideList    bool
	failRead    bool
	pointReads  int
	gate        *pushGate
}

func (f *submissionAPI) CreateChannel(_ context.Context, req newapi.CreateRequest) ([]int, error) {
	if f.panicCreate {
		f.panicAsks.Add(1)
		panic("a site adapter that blew up") // 锁外 panic：只烧掉这一条命中
	}
	if f.gate != nil {
		f.gate.enter()
		defer f.gate.leave()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pushed = append(f.pushed, req)
	if f.failCreate {
		return nil, errors.New("upstream 502")
	}
	f.next++
	f.rows = append(f.rows, newapi.ListedChannel{Channel: newapi.Channel{ID: f.next, Type: req.Channel.Type,
		Name: req.Channel.Name, Status: 1, Models: req.Channel.Models, Group: req.Channel.Group}})
	return []int{f.next}, nil
}

func (f *submissionAPI) RecentChannels(context.Context, int) ([]newapi.ListedChannel, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.hideList {
		return nil, 0, nil
	}
	return slices.Clone(f.rows), len(f.rows), nil
}

func (f *submissionAPI) Channel(_ context.Context, id int) (newapi.Channel, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pointReads++
	if f.failRead {
		return newapi.Channel{}, errors.New("upstream 502")
	}
	for i := range f.rows {
		if f.rows[i].ID == id {
			return f.rows[i].Channel, nil
		}
	}
	return newapi.Channel{}, newapi.ErrNoChannel
}

func (f *submissionAPI) DeleteChannel(_ context.Context, id int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleted = append(f.deleted, id)
	for i := range f.rows {
		if f.rows[i].ID == id {
			f.rows = append(f.rows[:i], f.rows[i+1:]...)
			break
		}
	}
	return nil
}

func (f *submissionAPI) SetKey(_ context.Context, id int, key, name, models string, extra newapi.Extra) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.setKeys = append(f.setKeys, fmt.Sprintf("id=%d key=%q proxy=%q base=%q other=%q models=%q",
		id, key, extra.Setting, extra.BaseURL, extra.Other, models))
	if f.failKey {
		return errors.New("upstream 502")
	}
	return nil
}

type submissionEnv struct {
	db        *gorm.DB
	home, far *submissionAPI
	group     models.ChannelGroup
	// poolProxySecret 是池代理的口令（withPoolProxy 时播种）。
	poolProxySecret string
	// sites 是 runtime 里的全部站点（addSite 追加后重新挂载）。
	sites []*connection.Pool
}

// seedSubmission 播种基座。tpls 的分组/站点/远端分组缺省由这里补齐；
// withPoolProxy 另入池一台带账号密码的可用代理（提交留空代理时由它分配）。
func seedSubmission(t *testing.T, withPoolProxy bool, tpls ...models.Template) *submissionEnv {
	t.Helper()
	home, far := &submissionAPI{next: 1000}, &submissionAPI{next: 2000}
	sites := []*connection.Pool{
		{ID: 901, Name: "home", QuotaPerUnit: 500000, AcceptNew: true, API: home},
		{ID: 902, Name: "far", QuotaPerUnit: 500000, AcceptNew: true, API: far},
	}
	previous := runtime.SwapPools(connection.Fixed(sites...))
	t.Cleanup(func() { runtime.SwapPools(previous) })

	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), submissionDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	// 停用模型名单读不到就不提交（fail-closed）、已结现算读账单表：基座带上
	// 这两张表。
	for _, m := range []any{&models.Supply{}, &models.Channel{}, &models.ChannelPlacement{}, &models.Template{},
		&models.ChannelGroup{}, &models.Pool{}, &models.ProxyPoolItem{}, &models.PortalProfile{},
		&models.RateApply{}, &models.TypeRate{}, &models.TypeModels{}, &models.SettleBill{}, &models.AuditLog{}} {
		if err := db.AutoMigrate(m); err != nil {
			t.Fatalf("migrate %T: %v", m, err)
		}
	}
	if err := db.Exec(`CREATE TABLE sys_user (user_id INTEGER PRIMARY KEY, username TEXT, nick_name TEXT, create_by BIGINT, status TEXT)`).Error; err != nil {
		t.Fatalf("create sys_user: %v", err)
	}
	for _, u := range []string{
		"(7, 'admin', '平台管理员', 0, '2')",
		"(8, 'gys', '供应商甲', 7, '2')",
	} {
		if err := db.Exec(`INSERT INTO sys_user (user_id, username, nick_name, create_by, status) VALUES ` + u).Error; err != nil {
			t.Fatalf("seed user: %v", err)
		}
	}
	prevDB := jwtsdk.Runtime.GetDbByTenant("*")
	jwtsdk.Runtime.SetDbByTenant("*", db)
	t.Cleanup(func() { jwtsdk.Runtime.SetDbByTenant("*", prevDB) })
	for _, p := range []models.Pool{
		{Id: 901, Name: "home", BaseUrl: "https://home.example"},
		{Id: 902, Name: "far", BaseUrl: "https://far.example"},
	} {
		p.AcceptNew = true
		if err := db.Create(&p).Error; err != nil {
			t.Fatalf("seed pool %d: %v", p.Id, err)
		}
	}
	group := models.ChannelGroup{Name: "g-submission", ChannelType: 1, SettleRate: 1, Enabled: true}
	if err := db.Create(&group).Error; err != nil {
		t.Fatalf("seed the group: %v", err)
	}
	env := &submissionEnv{db: db, home: home, far: far, group: group, sites: sites}
	if withPoolProxy {
		const secret = "S3cret-Pool-Password"
		env.poolProxySecret = secret
		if err := db.Create(&models.ProxyPoolItem{Scheme: "http", Host: "proxy.example:8080",
			Username: "pooluser", Password: secret, Status: 1}).Error; err != nil {
			t.Fatalf("seed the pool proxy: %v", err)
		}
	}
	for i := range tpls {
		tpls[i].GroupIds = fmt.Sprint(group.Id)
		if tpls[i].PoolId == 0 {
			tpls[i].PoolId = 901
		}
		if tpls[i].GroupName == "" {
			tpls[i].GroupName = "default"
		}
		tpls[i].Enabled = true
		if err := db.Create(&tpls[i]).Error; err != nil {
			t.Fatalf("seed template %s: %v", tpls[i].Name, err)
		}
	}
	return env
}

// addSite 再挂一个接收新渠道的站点（多站点扇出的测试用）：返回它的替身，
// 模板的 PoolId 填 id。
func (e *submissionEnv) addSite(t *testing.T, id int) *submissionAPI {
	t.Helper()
	api := &submissionAPI{next: id * 1000}
	name := fmt.Sprintf("site-%d", id)
	if err := e.db.Create(&models.Pool{Id: id, Name: name, BaseUrl: fmt.Sprintf("https://site%d.example", id),
		AcceptNew: true}).Error; err != nil {
		t.Fatalf("seed pool %d: %v", id, err)
	}
	e.sites = append(e.sites, &connection.Pool{ID: int64(id), Name: name, QuotaPerUnit: 500000, AcceptNew: true, API: api})
	runtime.SwapPools(connection.Fixed(e.sites...))
	return api
}

// makeSupplier 给用户 8 落供应商档案（默认普通供应商）。
func (e *submissionEnv) makeSupplier(t *testing.T, level int) {
	t.Helper()
	if err := e.db.Create(&models.PortalProfile{UserId: 8, Level: level}).Error; err != nil {
		t.Fatalf("profile: %v", err)
	}
}

func (e *submissionEnv) pushes() int {
	e.home.mu.Lock()
	defer e.home.mu.Unlock()
	e.far.mu.Lock()
	defer e.far.mu.Unlock()
	return len(e.home.pushed) + len(e.far.pushed)
}

func (e *submissionEnv) channelCount(t *testing.T) int64 {
	t.Helper()
	var n int64
	if err := e.db.Model(&models.Channel{}).Count(&n).Error; err != nil {
		t.Fatalf("count channels: %v", err)
	}
	return n
}

// 提交幂等键只对「原提交自己的重试」生效：
//   - 同一次提交的重试（内容一致）→ 返回原批次并带 Replayed，站点不再收推送；
//   - 表单不重置连贴下一批（前端每次成功后换键）→ 新键新建，不被吞；
//   - 同键却改了内容（标识/分组…）→ 409：这不是重试，是键被复用；
//   - 键落在别人的批次上 → 404，不确认存在性；全数据的管理员不受此限。
func TestCreateReplayIsOnlyTheSameSubmission(t *testing.T) {
	env := seedSubmission(t, false, models.Template{Name: "A", ChannelType: 1, BaseUrl: "https://a.example", Models: "a,b"})
	ctx := context.Background()
	form := CreateRequest{Label: "batch", Type: 1, GroupID: env.group.Id, Models: "b,a", Mode: "single"}
	first := form
	first.Key, first.RequestId = "sk-FIRST", "req-1"
	res, err := Create(ctx, env.db, 7, false, first)
	if err != nil || len(res.Channels) != 1 || res.Replayed {
		t.Fatalf("first create = %+v, %v; want one fresh channel", res, err)
	}

	// 网络重试：同一个请求体再发一遍
	retry := first
	again, err := Create(ctx, env.db, 7, false, retry)
	if err != nil || !again.Replayed || len(again.Channels) != 1 || again.Channels[0].ID != res.Channels[0].ID {
		t.Fatalf("replay = %+v, %v; want the original batch flagged Replayed", again, err)
	}
	if got := env.pushes(); got != 1 {
		t.Fatalf("the replay pushed %d channels in all, want the single original push", got)
	}

	// 表单不重置连贴下一批：换了密钥、前端换了键 → 第二批照常建出
	next := form
	next.Key, next.RequestId = "sk-SECOND", "req-2"
	second, err := Create(ctx, env.db, 7, false, next)
	if err != nil || len(second.Channels) != 1 || second.Replayed {
		t.Fatalf("second batch = %+v, %v; want a fresh channel", second, err)
	}
	if got := env.pushes(); got != 2 || env.channelCount(t) != 2 {
		t.Fatalf("pushes = %d, channels = %d; want 2 and 2", got, env.channelCount(t))
	}

	// 同键却改了内容：不是重试
	edited := next
	edited.Label = "another-batch"
	if _, err := Create(ctx, env.db, 7, false, edited); !isStatus(err, 409) {
		t.Fatalf("a reused request_id with other content = %v; want 409", err)
	}

	// 别人的批次：键落在用户 7 的批次上，用户 8（非全数据）拿不到
	if _, err := Create(ctx, env.db, 8, false, next); !isStatus(err, 404) {
		t.Fatalf("another user's batch = %v; want 404", err)
	}
	// 全数据的管理员重放别人的批次：放行（链上可见）
	if got, err := Create(ctx, env.db, 9, true, next); err != nil || !got.Replayed {
		t.Fatalf("all-data replay = %+v, %v; want the batch flagged Replayed", got, err)
	}
}

// 内容比对按 createMatched 落库的口径读：模式缺省成 single、模型按清单
// 归一（去重、保序）、代理取首行前的整行去空白、附加配置按解析后的值——
// 同一次提交的这些等价写法都算「同一次」。
func TestSameSubmissionReadsTheRowAsCreateMatchedWroteIt(t *testing.T) {
	// 模型按请求顺序去重归一后落库（want = ModelList(req.Models)），不重排
	batch := models.Supply{Label: "batch-20260101-000000-abcd", Type: 1, GroupID: 3, Models: "b,a", Mode: "single",
		Proxy: "http://h:1", RpmLimit: 30, KeyCount: 1,
		Extra: []byte(`{"base_url":"https://docs-x.openai.azure.com","auto_ban":1}`)}
	base := CreateRequest{Label: " batch ", Type: 1, GroupID: 3, Models: "b, a,a,", Key: "sk-x",
		Proxy: " http://h:1 ", RpmLimit: 30, Extra: []byte(`{"auto_ban":1,"base_url":"docs-x.openai.azure.com"}`)}
	if !sameSubmission(&batch, base) {
		t.Fatalf("equivalent spellings of one submission read as different")
	}
	for name, mutate := range map[string]func(*CreateRequest){
		"type":     func(r *CreateRequest) { r.Type = 2 },
		"group":    func(r *CreateRequest) { r.GroupID = 4 },
		"models":   func(r *CreateRequest) { r.Models = "a,c" },
		"mode":     func(r *CreateRequest) { r.Mode = "multi_to_single" },
		"proxy":    func(r *CreateRequest) { r.Proxy = "http://other:2" },
		"rpm":      func(r *CreateRequest) { r.RpmLimit = 60 },
		"label":    func(r *CreateRequest) { r.Label = "other" },
		"auto_ban": func(r *CreateRequest) { r.Extra = []byte(`{"base_url":"docs-x.openai.azure.com"}`) },
		"base_url": func(r *CreateRequest) { r.Extra = []byte(`{"auto_ban":1,"base_url":"https://evil.example"}`) },
	} {
		req := base
		mutate(&req)
		if sameSubmission(&batch, req) {
			t.Errorf("%s differs but read as the same submission", name)
		}
	}
	// 聚合模式：密钥条数是内容的一部分（方案 B 不存密钥，条数不是密钥的导出）
	agg := models.Supply{Label: "batch-20260101-000000-abcd", Mode: "multi_to_single", KeyCount: 2}
	if !sameSubmission(&agg, CreateRequest{Label: "batch", Mode: "multi_to_single", Key: "k1\n\nk2 "}) {
		t.Errorf("a two-key aggregate replayed with the same two keys read as different")
	}
	if sameSubmission(&agg, CreateRequest{Label: "batch", Mode: "multi_to_single", Key: "k1\nk2\nk3"}) {
		t.Errorf("a replay carrying another key count read as the same submission")
	}
}

// isStatus reports whether err is a client error with that HTTP status.
func isStatus(err error, status int) bool {
	var ce *connection.Error
	return errors.As(err, &ce) && ce.Status == status
}
