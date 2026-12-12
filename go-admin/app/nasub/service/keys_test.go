package service

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-admin-team/go-admin-core/v2/logger"
	"github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/dto"
)

// keysDB 给密钥测试装库：站点与规则之外，还要模型目录、两张密钥表与
// 消费/错误两张日志表。
func keysDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := siteDB(t)
	if err := db.AutoMigrate(&models.ModelConfig{}, &models.SupplyKey{}, &models.SupplyKeyChannel{},
		&models.PortalProfile{}, &models.DiscountGroup{},
		&models.KeyRequestLog{}, &models.KeyErrorLog{}, &models.KeyLogCursor{}, &adminmodels.SysUser{}); err != nil {
		t.Fatalf("migrate supply keys: %v", err)
	}
	return db
}

func keysSvc(db *gorm.DB) *Keys {
	return &Keys{Service: service.Service{Orm: db, Log: logger.NewHelper(logger.DefaultLogger)}}
}

func keyPushSvc(db *gorm.DB) *KeyPush {
	return &KeyPush{Service: service.Service{Orm: db, Log: logger.NewHelper(logger.DefaultLogger)}}
}

func logSvc(db *gorm.DB) service.Service {
	return service.Service{Orm: db, Log: logger.NewHelper(logger.DefaultLogger)}
}

// seedModelList 给一个分类播两条启用模型。
func seedModelList(t *testing.T, db *gorm.DB, channelType string, names ...string) {
	t.Helper()
	for _, n := range names {
		if err := db.Create(&models.ModelConfig{ChannelType: channelType, Name: n, Enabled: true}).Error; err != nil {
			t.Fatalf("seed model %s: %v", n, err)
		}
	}
}

// fakeChannelSite 是一台接受建渠道的站点：记录每次 create 的请求体，可按
// 需要回复 4xx（确认拒绝）/5xx（歧义失败），search 按需回行（按名找回），
// /api/log/ 按需回消费日志清单（按页切，新在前），/api/channel/ 清单按需
// 回渠道行（状态回读对账），status/delete 计数可见。日志同步面另有开关：
// exportStream 打开导出流（NDJSON），exportTruncate 演练流被截（行交半
// 数、信封照报全数），exportFailAt 演练流第 N 次请求 500，bareList 演练无
// items/total 信封的裸数组老部署。
type fakeChannelSite struct {
	*httptest.Server
	mu             sync.Mutex
	creates        []newapiCreateBody
	puts           []fakePutBody // 换钥/摘接/配置重推的请求体（钥串断言用）
	status         int           // create 的应答 HTTP 码（0 = 200 带 ids）
	bizRefuse      bool          // create 回 HTTP 200 + success=false（new-api 业务拒绝的信封形态）
	refusePut      bool          // 换钥/配置重推回 HTTP 200 + success=false
	search         []listedChannelShape
	logs           []keyLogShape
	channels       []channelRowShape // 渠道清单（状态回读对账）
	sets           int               // SetStatus 调用计数
	deletes        int               // DeleteChannel 调用计数
	deleteFail     bool              // DeleteChannel 回 500（换址残留演练）
	setKeys        int               // SetKey 调用计数
	nextID         int
	listHits       int
	exportStream   bool   // /api/log/export 回 NDJSON 流（false = 404，客户端回退分页清单）
	exportTruncate bool   // 导出流只交半数行、信封 count 照报全数
	exportFailAt   int    // 导出流第 N 次请求回 500（0 = 不失败）
	bareList       bool   // /api/log/ 回裸数组（无 items/total 信封）
	exportHits     int    // 导出流被请求的次数
	testModel      string // 最近一次渠道测试的 model 查询参数（透传断言用）
	testChannelId  int    // 最近一次渠道测试路径里的渠道 id（挑行断言用）
	testFail       bool   // 渠道测试回 success=false（站点判失败是结果不是错误）
	testDelay      time.Duration // 渠道测试应答前的延迟（异步在途窗口断言用）
}

// fakePutBody 是 PUT /api/channel/ 请求体的测试解码（SetKey/UpdateChannel）。
type fakePutBody struct {
	ID     int    `json:"id"`
	Name   string `json:"name"`
	Models string `json:"models"`
	Key    string `json:"key"`
	Tag    string `json:"tag"`
}

// channelRowShape 是渠道清单的一行（状态回读读 status/used_quota）。
type channelRowShape struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	Status    int    `json:"status"`
	UsedQuota int64  `json:"used_quota"`
}

// newapiCreateBody 是 create 请求体的测试解码（结构与 newapi.CreateRequest
// 一致，避免测试包直接依赖客户端内部类型之外的别名）。
type newapiCreateBody struct {
	Mode         string `json:"mode"`
	MultiKeyMode string `json:"multi_key_mode"`
	Channel      struct {
		Type     int    `json:"type"`
		Key      string `json:"key"`
		Name     string `json:"name"`
		BaseURL  string `json:"base_url"`
		Other    string `json:"other"`
		Setting  string `json:"setting"`
		Models   string `json:"models"`
		Group    string `json:"group"`
		Priority int    `json:"priority"`
		Weight   int    `json:"weight"`
		Status   int    `json:"status"`
		Remark   string `json:"remark"`
		Tag      string `json:"tag"`
	} `json:"channel"`
}

type listedChannelShape struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// keyLogShape 是站点日志清单的一行（与 newapi.LogRow 同形，测试独立解码）。
type keyLogShape struct {
	ID               int64  `json:"id"`
	CreatedAt        int64  `json:"created_at"`
	Type             int    `json:"type"`
	Content          string `json:"content"`
	TokenName        string `json:"token_name"`
	ModelName        string `json:"model_name"`
	Quota            int64  `json:"quota"`
	PromptTokens     int64  `json:"prompt_tokens"`
	CompletionTokens int64  `json:"completion_tokens"`
	UseTime          int64  `json:"use_time"`
	ChannelID        int    `json:"channel"`
}

// filterLogs 就地过滤出谓词命中的行。
func filterLogs(all []keyLogShape, keep func(keyLogShape) bool) []keyLogShape {
	out := all[:0]
	for _, l := range all {
		if keep(l) {
			out = append(out, l)
		}
	}
	return out
}

func newFakeChannelSite(t *testing.T) *fakeChannelSite {
	t.Helper()
	f := &fakeChannelSite{nextID: 100}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/channel", func(w http.ResponseWriter, r *http.Request) {
		f.handleChannel(w, r)
	})
	mux.HandleFunc("/api/channel/", func(w http.ResponseWriter, r *http.Request) {
		f.handleChannel(w, r)
	})
	mux.HandleFunc("/api/channel/search", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		rows := f.search
		f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": rows})
	})
	// 消费日志清单：按窗口与分页过滤（真站点口径——start/end 闭区间，新在前）
	mux.HandleFunc("/api/log/export", func(w http.ResponseWriter, r *http.Request) {
		if !f.exportStream {
			// fake 不提供导出流：404 = 客户端回退分页清单
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Header.Get("Authorization") != "Bearer sk-1" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		f.mu.Lock()
		f.exportHits++
		hit := f.exportHits
		fail := f.exportFailAt > 0 && hit == f.exportFailAt
		truncate := f.exportTruncate
		f.mu.Unlock()
		if fail {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		all := f.windowLogs(r)
		total := len(all)
		if truncate && len(all) > 1 {
			// 流被截：只交半数行，信封 count 照报全数——同步侧该发现答数
			// 对不上并回退分页清单
			all = all[:len(all)/2]
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		bw := bufio.NewWriter(w)
		for _, l := range all {
			line, _ := json.Marshal(l)
			bw.Write(line)
			bw.WriteByte('\n')
		}
		_ = json.NewEncoder(bw).Encode(map[string]any{"success": true, "data": map[string]any{"count": total}})
		bw.Flush()
	})
	mux.HandleFunc("/api/log/", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk-1" {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "message": "bad token"})
			return
		}
		all := f.windowLogs(r)
		page, size := 1, 100
		if v, err := strconv.Atoi(r.URL.Query().Get("p")); err == nil && v > 0 {
			page = v
		}
		if v, err := strconv.Atoi(r.URL.Query().Get("page_size")); err == nil && v > 0 {
			size = v
		}
		lo := (page - 1) * size
		if lo > len(all) {
			lo = len(all)
		}
		hi := lo + size
		if hi > len(all) {
			hi = len(all)
		}
		if f.bareList {
			// 裸数组形态：信封的 data 直接是数组（无 items/total 字段）
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": all[lo:hi]})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true,
			"data": map[string]any{"items": all[lo:hi], "total": len(all)}})
	})
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Server.Close)
	return f
}

// windowLogs 按请求的窗口参数过滤日志（start/end 闭区间，新在前）——
// /api/log/ 与 /api/log/export 两条路共用同一份真站点口径。
func (f *fakeChannelSite) windowLogs(r *http.Request) []keyLogShape {
	f.mu.Lock()
	all := append([]keyLogShape(nil), f.logs...)
	f.mu.Unlock()
	start, _ := strconv.ParseInt(r.URL.Query().Get("start_timestamp"), 10, 64)
	end, _ := strconv.ParseInt(r.URL.Query().Get("end_timestamp"), 10, 64)
	if start > 0 {
		all = filterLogs(all, func(l keyLogShape) bool { return l.CreatedAt >= start })
	}
	if end > 0 {
		all = filterLogs(all, func(l keyLogShape) bool { return l.CreatedAt <= end })
	}
	sort.Slice(all, func(i, j int) bool { return all[i].CreatedAt > all[j].CreatedAt })
	return all
}

func (f *fakeChannelSite) handleChannel(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer sk-1" {
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "message": "bad token"})
		return
	}
	// 状态下发（POST /api/channel/<id>/status）
	if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/status") {
		f.mu.Lock()
		f.sets++
		f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": true})
		return
	}
	// 渠道测试（GET /api/channel/test/<id>）
	if r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/test/") {
		id, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/api/channel/test/"))
		f.mu.Lock()
		f.testModel = r.URL.Query().Get("model")
		f.testChannelId = id
		fail, delay := f.testFail, f.testDelay
		f.mu.Unlock()
		if delay > 0 {
			time.Sleep(delay)
		}
		if fail {
			_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "message": "无可用渠道", "time": 0})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "message": "测试通过", "time": 1.2})
		return
	}
	switch r.Method {
	case http.MethodGet: // 清单/探测（Ping）/状态回读翻页
		f.mu.Lock()
		f.listHits++
		all := append([]channelRowShape(nil), f.channels...)
		f.mu.Unlock()
		pageSize := 1
		if v, err := strconv.Atoi(r.URL.Query().Get("page_size")); err == nil && v > 0 {
			pageSize = v
		}
		lo := 0
		if v, err := strconv.Atoi(r.URL.Query().Get("p")); err == nil && v > 1 {
			lo = (v - 1) * pageSize
		}
		if lo > len(all) {
			lo = len(all)
		}
		hi := lo + pageSize
		if hi > len(all) {
			hi = len(all)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true,
			"data": map[string]any{"items": all[lo:hi], "total": len(all)}})
	case http.MethodDelete: // 撤下（幂等，缺 id 也不报错）
		f.mu.Lock()
		f.deletes++
		fail := f.deleteFail
		f.mu.Unlock()
		if fail {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": nil})
	case http.MethodPut: // 换钥/配置重推（PATCH 语义）
		var body fakePutBody
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		refuse := f.refusePut
		f.puts = append(f.puts, body)
		f.setKeys++
		f.mu.Unlock()
		if refuse {
			_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "message": "无权进行该操作"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": nil})
	case http.MethodPost:
		var body newapiCreateBody
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		status := f.status
		bizRefuse := f.bizRefuse
		f.creates = append(f.creates, body)
		f.nextID++
		id := f.nextID
		f.mu.Unlock()
		if status != 0 {
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "message": "refused by fake"})
			return
		}
		if bizRefuse {
			// new-api 业务拒绝的信封形态：HTTP 200 + success=false（Rejected Status 0）
			_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "message": "分组不存在或不合法"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": map[string]any{"ids": []int{id}}})
	}
}

func (f *fakeChannelSite) snapshot() (body []newapiCreateBody, status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]newapiCreateBody(nil), f.creates...), f.status
}

// snapshotPuts 换钥/摘接重写的请求体清单（钥串断言用）。
func (f *fakeChannelSite) snapshotPuts() []fakePutBody {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakePutBody(nil), f.puts...)
}

// enabledSiteWithRule 造一台启用站点 + 一条启用规则（分组/分流/明细按参），
// 返回站点 id。
func enabledSiteWithRule(t *testing.T, db *gorm.DB, url, group string, split int,
	modelsLine []dto.SiteRuleModel) int {
	t.Helper()
	s := siteSvc(db)
	view, err := s.Create(context.Background(), dto.SiteControl{
		Name: "密钥站-" + strings.TrimPrefix(url, "http://"), BaseUrl: url,
		Platform: models.PlatformNewAPIToken, Token: "sk-1",
	}, 1, "a")
	if err != nil {
		t.Fatalf("create site: %v", err)
	}
	if err := s.AddRule(context.Background(), view.Id, dto.SitePushRuleAddReq{
		ChannelType: "anthropic", GroupName: group, Split: split, Models: modelsLine,
	}); err != nil {
		t.Fatalf("add rule: %v", err)
	}
	if err := s.SetRuleStatus(context.Background(), view.Id, "anthropic", true); err != nil {
		t.Fatalf("enable rule: %v", err)
	}
	return view.Id
}

// 上传：批量逐行去重、自动标签、冻结规则口径、子表任务面、幂等回放。
func TestSupplyKeysCreateLifecycle(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	seedModelList(t, db, "anthropic", "claude-opus-4-5", "glm-4")
	// 规则明细：opus 启用（0.8 折扣），glm 停用（不推）——可推模型只剩 opus
	enabledSiteWithRule(t, db, f.URL, "vip", 2, []dto.SiteRuleModel{
		{Model: "claude-opus-4-5", Rate: 0.8, Enabled: true},
		{Model: "glm-4", Rate: 0, Enabled: false},
	})

	s := keysSvc(db)
	ctx := context.Background()
	for _, selection := range [][]string{nil, {}, {"unsupported-model"}} {
		_, err := s.Create(ctx, 7, dto.SupplyKeyCreateReq{
			ChannelType: "anthropic", Mode: models.SupplyKeyModeSingle,
			Key: "sk-a", Models: selection,
		})
		if err == nil || !strings.Contains(err.Error(), "模型") {
			t.Fatalf("invalid selection %v: %v", selection, err)
		}
	}
	res, err := s.Create(ctx, 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeBatch,
		Key: "sk-a\nsk-b\n\nsk-a\n", RequestID: "req-1",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if res.KeyCount != 2 {
		t.Fatalf("key count = %d, want 2（空行丢弃、重复行去重）", res.KeyCount)
	}
	if res.Replayed {
		t.Fatal("first submit must not be a replay")
	}
	// 自动标签：PushName 口径「rand4-YYYYMMDD-HHMMSS-rand6」，恒 27 字符
	if n := len(res.Label); n != 27 {
		t.Fatalf("auto label = %q (%d bytes), want rand4+timestamp+rand6 shape (27)", res.Label, n)
	}
	if len(res.Matches) != 1 || res.Matches[0].SiteName == "" || res.Matches[0].Group != "vip" ||
		res.Matches[0].Split != 2 || res.Matches[0].Models != 1 || res.Matches[0].Keys != 2 {
		t.Fatalf("matches = %+v, want one rule with group vip/split 2/1 model/2 keys", res.Matches)
	}
	if res.Tasks != 2 || len(res.Skipped) != 0 {
		t.Fatalf("tasks = %d skipped = %+v, want 2 tasks no skips", res.Tasks, res.Skipped)
	}

	// 主表与子表：密文不是明文且可解封；子表冻结 group/split/模型、pending
	var keyRows []models.SupplyKey
	if err := db.Find(&keyRows).Error; err != nil {
		t.Fatalf("load keys: %v", err)
	}
	if len(keyRows) != 2 {
		t.Fatalf("key rows = %d, want 2", len(keyRows))
	}
	box, err := runtime.MasterBox()
	if err != nil {
		t.Fatalf("master box: %v", err)
	}
	plain := map[string]bool{}
	for i := range keyRows {
		if keyRows[i].OwnerUserId != 7 || keyRows[i].SubmitId != "req-1" || keyRows[i].Label != res.Label {
			t.Fatalf("key row %d = %+v", i, keyRows[i])
		}
		if keyRows[i].Models != `["claude-opus-4-5"]` || keyRows[i].Mode != models.SupplyKeyModeBatch {
			t.Fatalf("key row %d upload settings = %s / %s", i, keyRows[i].Models, keyRows[i].Mode)
		}
		raw, err := box.Open("supply_key", keyRows[i].KeySealed)
		if err != nil {
			t.Fatalf("open sealed key: %v", err)
		}
		plain[string(raw)] = true
		if strings.Contains(string(keyRows[i].KeySealed), "sk-a") {
			t.Fatalf("sealed key leaks plaintext: %q", keyRows[i].KeySealed)
		}
	}
	if !plain["sk-a"] || !plain["sk-b"] {
		t.Fatalf("sealed roundtrip lost keys: %v", plain)
	}

	var subs []models.SupplyKeyChannel
	if err := db.Order("id ASC").Find(&subs).Error; err != nil {
		t.Fatalf("load subs: %v", err)
	}
	if len(subs) != 2 {
		t.Fatalf("sub rows = %d, want 2", len(subs))
	}
	for i := range subs {
		if subs[i].State != models.SupplyKeyChannelPending || subs[i].Split != 2 ||
			subs[i].GroupName != "vip" || subs[i].ChannelName == "" || subs[i].Remark == "" {
			t.Fatalf("sub row %d = %+v", i, subs[i])
		}
		if subs[i].Models != `["claude-opus-4-5"]` {
			t.Fatalf("sub row %d models = %s, want rule-blocked glm dropped", i, subs[i].Models)
		}
	}

	// 幂等回放：同 requestId 再交 = 回放，不新增行
	res2, err := s.Create(ctx, 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeBatch,
		Key: "sk-a\nsk-b\n", RequestID: "req-1",
	})
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if !res2.Replayed || res2.KeyCount != 2 || res2.Label != res.Label {
		t.Fatalf("replay result = %+v", res2)
	}
	var n int64
	db.Model(&models.SupplyKey{}).Count(&n)
	if n != 2 {
		t.Fatalf("rows after replay = %d, want 2", n)
	}
}

// 停用规则与空模型面进 skipped；无任何命中整单拒绝。
func TestSupplyKeysCreateSkipsAndNoMatch(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	seedModelList(t, db, "anthropic", "claude-opus-4-5")
	s := siteSvc(db)
	ctx := context.Background()
	view, err := s.Create(ctx, dto.SiteControl{
		Name: "规则站", BaseUrl: f.URL, Platform: models.PlatformNewAPIToken, Token: "sk-1",
	}, 1, "a")
	if err != nil {
		t.Fatalf("create site: %v", err)
	}
	// 规则未启用（出厂态）
	if err := s.AddRule(ctx, view.Id, dto.SitePushRuleAddReq{
		ChannelType: "anthropic", GroupName: "default", Split: 1,
	}); err != nil {
		t.Fatalf("add rule: %v", err)
	}
	ks := keysSvc(db)
	// 规则未启用：不落库，整单拒绝且原因带上「推送规则未启用」
	_, err = ks.Create(ctx, 1, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Mode: models.SupplyKeyModeSingle, Key: "sk-x", RequestID: "r0",
	})
	if err == nil || !strings.Contains(err.Error(), "推送规则未启用") {
		t.Fatalf("disabled rule: err = %v", err)
	}

	// 启用规则但模型明细把目录名单全停：无可推模型 → 拒绝且原因点名
	if err := s.AddRule(ctx, view.Id, dto.SitePushRuleAddReq{
		ChannelType: "openai", GroupName: "default", Split: 1,
		Models: []dto.SiteRuleModel{{Model: "gpt-4o", Rate: 1, Enabled: false}},
	}); err != nil {
		t.Fatalf("add openai rule: %v", err)
	}
	seedModelList(t, db, "openai", "gpt-4o")
	if err := s.SetRuleStatus(ctx, view.Id, "openai", true); err != nil {
		t.Fatalf("enable openai rule: %v", err)
	}
	_, err = ks.Create(ctx, 1, dto.SupplyKeyCreateReq{
		ChannelType: "openai", Mode: models.SupplyKeyModeSingle, Key: "sk-y", RequestID: "r1",
	})
	if err == nil || !strings.Contains(err.Error(), "无可推模型") {
		t.Fatalf("starved rule: err = %v", err)
	}

	// 分类停用：整单拒绝
	if err := db.Model(&models.ChannelType{}).Where("value = ?", "openai").
		Update("enabled", false).Error; err != nil {
		t.Fatalf("disable openai: %v", err)
	}
	_, err = ks.Create(ctx, 1, dto.SupplyKeyCreateReq{
		ChannelType: "openai", Models: []string{"gpt-4o"}, Mode: models.SupplyKeyModeSingle, Key: "sk-z", RequestID: "r2",
	})
	if err == nil || !strings.Contains(err.Error(), "渠道分类不存在或已停用") {
		t.Fatalf("disabled type: err = %v", err)
	}

	// 全部规则都不接单（该分类无任何规则行）：整单拒绝
	_, err = ks.Create(ctx, 1, dto.SupplyKeyCreateReq{
		ChannelType: "awsb", Mode: models.SupplyKeyModeSingle, Key: "sk-v", RequestID: "r4",
	})
	if err == nil || !strings.Contains(err.Error(), "没有启用的站点规则") {
		t.Fatalf("no rules: err = %v", err)
	}
}

// 渠道外呼代理（textarea 多行口径）：1 行=全部密钥共用；多行=与密钥逐行
// 对应（行数须一致，否则整单拒绝）；行格式非法整单拒绝；冻结进主表与子表。
func TestSupplyKeysCreateProxy(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	seedModelList(t, db, "anthropic", "claude-opus-4-5")
	s := siteSvc(db)
	view, err := s.Create(context.Background(), dto.SiteControl{
		Name: "代理站", BaseUrl: f.URL, Platform: models.PlatformNewAPIToken, Token: "sk-1",
	}, 1, "a")
	if err != nil {
		t.Fatalf("create site: %v", err)
	}
	if err := s.AddRule(context.Background(), view.Id, dto.SitePushRuleAddReq{
		ChannelType: "anthropic", GroupName: "default", Split: 1,
	}); err != nil {
		t.Fatalf("add rule: %v", err)
	}
	if err := s.SetRuleStatus(context.Background(), view.Id, "anthropic", true); err != nil {
		t.Fatalf("enable rule: %v", err)
	}

	// 非法行：整单拒绝，行不落库
	for _, bad := range []string{"ftp://10.0.0.1:21", "socks5://", "http://"} {
		_, err := keysSvc(db).Create(context.Background(), 7, dto.SupplyKeyCreateReq{
			ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeBatch,
			Key: "sk-x1\nsk-x2", Proxy: bad, RequestID: "req-bad-" + bad,
		})
		if err == nil || !strings.Contains(err.Error(), "代理地址须为") {
			t.Fatalf("bad proxy %q: err = %v, want 代理地址须为", bad, err)
		}
	}
	// 行数不匹配：2 行代理配 2 把密钥合法；2 行配 1 把拒绝
	_, err = keysSvc(db).Create(context.Background(), 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeSingle,
		Key: "sk-x0", Proxy: "http://a:1\nhttp://b:2", RequestID: "req-count-mismatch",
	})
	if err == nil || !strings.Contains(err.Error(), "代理行数须为 1 或与密钥行数一致") {
		t.Fatalf("count mismatch: err = %v, want 行数须为 1 或与密钥行数一致", err)
	}

	// 1 行 = 全部共用：2 把密钥冻结同一代理
	if _, err := keysSvc(db).Create(context.Background(), 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeBatch,
		Key: "sk-ok1\nsk-ok2", Proxy: " http://10.0.0.1:8080 ", RequestID: "req-proxy-shared",
	}); err != nil {
		t.Fatalf("upload shared proxy: %v", err)
	}
	var keyRows []models.SupplyKey
	if err := db.Where("channel_type = ?", "anthropic").Order("id ASC").Find(&keyRows).Error; err != nil {
		t.Fatalf("load keys: %v", err)
	}
	if len(keyRows) != 2 || keyRows[0].Proxy != "http://10.0.0.1:8080" || keyRows[1].Proxy != "http://10.0.0.1:8080" {
		t.Fatalf("shared proxies = %q / %q, want same trimmed value", keyRows[0].Proxy, keyRows[1].Proxy)
	}

	// 多行 = 与密钥逐行对应：两把各自冻结自己的代理
	if _, err := keysSvc(db).Create(context.Background(), 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeBatch,
		Key: "sk-ok3\nsk-ok4",
		Proxy: "http://10.0.0.1:8080\nsocks5://u:p@10.0.0.2:1080",
		RequestID: "req-proxy-perline",
	}); err != nil {
		t.Fatalf("upload per-line proxies: %v", err)
	}
	var first, second models.SupplyKey
	if err := db.Where("submit_id = ?", "req-proxy-perline").Order("line_no ASC").
		First(&first).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Where("submit_id = ?", "req-proxy-perline").Order("line_no DESC").
		First(&second).Error; err != nil {
		t.Fatal(err)
	}
	if first.Proxy != "http://10.0.0.1:8080" || second.Proxy != "socks5://u:p@10.0.0.2:1080" {
		t.Fatalf("per-line proxies = %q / %q, want per-key freeze", first.Proxy, second.Proxy)
	}
	var sub models.SupplyKeyChannel
	if err := db.Where("supply_key_id = ?", first.Id).First(&sub).Error; err != nil {
		t.Fatalf("load sub: %v", err)
	}
	if sub.Proxy != first.Proxy {
		t.Fatalf("sub proxy = %q, want frozen %q", sub.Proxy, first.Proxy)
	}
}

// awsb_proxy 上传：行内 BaseURL 过白名单、规则 split 被强制成 1（一把一
// 渠道一地址）、RPM/TPM 冻结进主表与子表。
func TestSupplyKeysCreateAwsbProxy(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	seedModelList(t, db, ChannelValueAwsbProxy, "claude-opus-4-5")
	s := siteSvc(db)
	view, err := s.Create(context.Background(), dto.SiteControl{
		Name: "代理站", BaseUrl: f.URL, Platform: models.PlatformNewAPIToken, Token: "sk-1",
	}, 1, "a")
	if err != nil {
		t.Fatalf("create site: %v", err)
	}
	// 规则故意给 split=5：该分类必须被覆盖成 1
	if err := s.AddRule(context.Background(), view.Id, dto.SitePushRuleAddReq{
		ChannelType: ChannelValueAwsbProxy, GroupName: "default", Split: 5,
	}); err != nil {
		t.Fatalf("add rule: %v", err)
	}
	if err := s.SetRuleStatus(context.Background(), view.Id, ChannelValueAwsbProxy, true); err != nil {
		t.Fatalf("enable rule: %v", err)
	}

	res, err := keysSvc(db).Create(context.Background(), 7, dto.SupplyKeyCreateReq{
		ChannelType: ChannelValueAwsbProxy, Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeBatch,
		Key: "sk-ant-a https://bedrock-mantle.us-east-1.api.aws\nsk-ant-b,https://bedrock-runtime.eu-west-3.amazonaws.com/",
		Tpm: 600000, Rpm: 300, RequestID: "req-proxy",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if res.Matches[0].Split != 1 {
		t.Fatalf("split = %d, want 1（行内 BaseURL 禁止聚批）", res.Matches[0].Split)
	}
	var keyRows []models.SupplyKey
	if err := db.Order("line_no ASC").Find(&keyRows).Error; err != nil {
		t.Fatalf("load keys: %v", err)
	}
	if len(keyRows) != 2 || keyRows[0].Rpm != 300 || keyRows[0].Tpm != 600000 {
		t.Fatalf("key rows rpm/tpm = %+v", keyRows)
	}
	var subs []models.SupplyKeyChannel
	if err := db.Order("supply_key_id ASC").Find(&subs).Error; err != nil {
		t.Fatalf("load subs: %v", err)
	}
	if len(subs) != 2 {
		t.Fatalf("sub rows = %d, want 2", len(subs))
	}
	if subs[0].BaseURL != "https://bedrock-mantle.us-east-1.api.aws" ||
		subs[1].BaseURL != "https://bedrock-runtime.eu-west-3.amazonaws.com" {
		t.Fatalf("base_url freeze = %q / %q（尾斜杠应剥掉）", subs[0].BaseURL, subs[1].BaseURL)
	}
	if subs[0].Split != 1 || subs[0].Rpm != 300 || subs[0].Tpm != 600000 {
		t.Fatalf("sub row = %+v", subs[0])
	}
}

// 统一 AWS 分类仍须冻结每把密钥的地址，且不能按规则聚批。
func TestSupplyKeysCreateAwsbWithBaseURL(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	seedModelList(t, db, "awsb", "claude-opus-4-5")
	s := siteSvc(db)
	view, err := s.Create(context.Background(), dto.SiteControl{
		Name: "AWS", BaseUrl: f.URL, Platform: models.PlatformNewAPIToken, Token: "sk-1",
	}, 1, "a")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddRule(context.Background(), view.Id, dto.SitePushRuleAddReq{
		ChannelType: "awsb", GroupName: "default", Split: 5,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRuleStatus(context.Background(), view.Id, "awsb", true); err != nil {
		t.Fatal(err)
	}
	res, err := keysSvc(db).Create(context.Background(), 7, dto.SupplyKeyCreateReq{
		ChannelType: "awsb", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeBatch,
		Key:       "sk-ant-a https://bedrock-mantle.us-east-1.api.aws\nsk-ant-b,https://bedrock-runtime.eu-west-3.amazonaws.com/",
		RequestID: "req-aws-baseurl",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Matches[0].Split != 1 {
		t.Fatalf("split = %d", res.Matches[0].Split)
	}
	var rows []models.SupplyKeyChannel
	if err := db.Order("supply_key_id ASC").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].ChannelType != "awsb" || rows[0].BaseURL != "https://bedrock-mantle.us-east-1.api.aws" || rows[1].BaseURL != "https://bedrock-runtime.eu-west-3.amazonaws.com" {
		t.Fatalf("incorrect frozen AWS channels: %+v", rows)
	}
	resetSiteGuard()
	keyPushSvc(db).Sweep(context.Background())
	creates, _ := f.snapshot()
	if len(creates) != 2 {
		t.Fatalf("created %d channels, want 2 individual channels", len(creates))
	}
	for i := range creates {
		if creates[i].Channel.Type != 33 || creates[i].Channel.BaseURL != rows[i].BaseURL {
			t.Fatalf("AWS type or URL lost in downstream request: %+v", creates[i].Channel)
		}
	}
	for _, raw := range []string{"sk-ant-a https://evil.example", "sk-ant-a http://bedrock-mantle.us-east-1.api.aws"} {
		if _, err := parseSubmitKeys(models.SupplyKeyModeSingle, "awsb", raw); err == nil {
			t.Fatal("accepted invalid AWS URL")
		}
	}
	for _, raw := range []string{"AKIAxxx|secret", "ABSKxxx"} {
		keys, err := parseSubmitKeys(models.SupplyKeyModeSingle, "awsb", raw)
		if err != nil || len(keys) != 1 || keys[0].Key != raw || keys[0].BaseURL != "" {
			t.Fatalf("ordinary AWS key changed: %v", err)
		}
	}
}

// Vertex 部署地区：region 随渠道子表冻结；非 Vertex 分类拒收；JSON 形态
// 值须全为字符串；推送随渠道 other 下发。
func TestSupplyKeysCreateVertexRegion(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	seedModelList(t, db, ChannelValueVertexGemini, "gemini-2.0-flash")
	seedModelList(t, db, "anthropic", "claude-opus-4-5")
	// 两个分类各配一条启用规则（同站点同 split）
	s := siteSvc(db)
	view, err := s.Create(context.Background(), dto.SiteControl{
		Name: "Vertex站", BaseUrl: f.URL, Platform: models.PlatformNewAPIToken, Token: "sk-1",
	}, 1, "a")
	if err != nil {
		t.Fatalf("create site: %v", err)
	}
	for _, ct := range []string{ChannelValueVertexGemini, "anthropic"} {
		if err := s.AddRule(context.Background(), view.Id, dto.SitePushRuleAddReq{
			ChannelType: ct, GroupName: "default", Split: 1,
		}); err != nil {
			t.Fatalf("add rule %s: %v", ct, err)
		}
		if err := s.SetRuleStatus(context.Background(), view.Id, ct, true); err != nil {
			t.Fatalf("enable rule %s: %v", ct, err)
		}
	}
	ks := keysSvc(db)
	ctx := context.Background()

	// 非 Vertex 分类带 region：整单拒绝
	_, err = ks.Create(ctx, 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeSingle,
		Key: "sk-a", Region: "global", RequestID: "r-vertex-a",
	})
	if err == nil || !strings.Contains(err.Error(), "该分类不支持部署地区") {
		t.Fatalf("non-vertex region: err = %v", err)
	}

	// JSON 值非字符串：拒绝
	_, err = ks.Create(ctx, 7, dto.SupplyKeyCreateReq{
		ChannelType: ChannelValueVertexGemini, Models: []string{"gemini-2.0-flash"}, Mode: models.SupplyKeyModeSingle,
		Key: "AIza-a", Region: `{"default":"global","gemini-2.0-flash":1}`, RequestID: "r-vertex-b",
	})
	if err == nil || !strings.Contains(err.Error(), "区域字符串") {
		t.Fatalf("region non-string value: err = %v", err)
	}

	// 坏 JSON：拒绝
	_, err = ks.Create(ctx, 7, dto.SupplyKeyCreateReq{
		ChannelType: ChannelValueVertexGemini, Models: []string{"gemini-2.0-flash"}, Mode: models.SupplyKeyModeSingle,
		Key: "AIza-a", Region: `{"default":`, RequestID: "r-vertex-c",
	})
	if err == nil || !strings.Contains(err.Error(), "JSON 格式不正确") {
		t.Fatalf("region bad json: err = %v", err)
	}

	// 合法 JSON：冻结进子表
	if _, err = ks.Create(ctx, 7, dto.SupplyKeyCreateReq{
		ChannelType: ChannelValueVertexGemini, Models: []string{"gemini-2.0-flash"}, Mode: models.SupplyKeyModeBatch,
		Key: "AIza-a\nAIza-b", Region: `{"default":"global","gemini-2.0-flash":"europe-west2"}`,
		RequestID: "r-vertex-d",
	}); err != nil {
		t.Fatalf("vertex create: %v", err)
	}
	var subs []models.SupplyKeyChannel
	if err := db.Where("channel_type = ?", ChannelValueVertexGemini).Find(&subs).Error; err != nil {
		t.Fatalf("load subs: %v", err)
	}
	if len(subs) != 2 {
		t.Fatalf("vertex sub rows = %d, want 2", len(subs))
	}
	for i := range subs {
		if subs[i].VertexRegion != `{"default":"global","gemini-2.0-flash":"europe-west2"}` {
			t.Fatalf("vertex region freeze = %q", subs[i].VertexRegion)
		}
	}
	// anthropic 行不存在（带 region 的那次提交被整单拒绝）
	var anthropicRows int64
	db.Model(&models.SupplyKeyChannel{}).Where("channel_type = ?", "anthropic").Count(&anthropicRows)
	if anthropicRows != 0 {
		t.Fatalf("anthropic rows = %d, want 0（提交被拒不应落行）", anthropicRows)
	}
}

// 表单边界：mode、single 多行、批量行数上限、标签长度、awsb_proxy 行内 BaseURL。
func TestSupplyKeysParseAndValidate(t *testing.T) {
	if _, err := parseSubmitKeys("bogus", "openai", "sk-a"); err == nil || !strings.Contains(err.Error(), "mode 只能") {
		t.Fatalf("bogus mode: err = %v", err)
	}
	if _, err := parseSubmitKeys(models.SupplyKeyModeSingle, "openai", "sk-a\nsk-b"); err == nil ||
		!strings.Contains(err.Error(), "单个上传只能填一个密钥") {
		t.Fatalf("single multi-line: err = %v", err)
	}
	keys, err := parseSubmitKeys(models.SupplyKeyModeSingle, "openai", "{\n  \"key\": \"v\"\n}")
	if err != nil || len(keys) != 1 || keys[0].Key == "" || keys[0].BaseURL != "" {
		t.Fatalf("single JSON credential: keys = %v err = %v", keys, err)
	}
	many := make([]string, models.SupplyKeyMaxLines+1)
	for i := range many {
		many[i] = "sk-" + string(rune('a'+i%26)) + string(rune('0'+i/26))
	}
	_, err = parseSubmitKeys(models.SupplyKeyModeBatch, "openai", strings.Join(many, "\n"))
	if err == nil || !strings.Contains(err.Error(), "一次最多上传 50 把密钥") {
		t.Fatalf("over cap: err = %v", err)
	}
	if _, err = parseSubmitKeys(models.SupplyKeyModeBatch, "openai", ""); err == nil ||
		!strings.Contains(err.Error(), "请粘贴密钥") {
		t.Fatalf("empty: err = %v", err)
	}
	// awsb_proxy：行内「APIKey<空格|逗号>BaseURL」，白名单外的地址整单拒绝。
	proxyOK, err := parseSubmitKeys(models.SupplyKeyModeBatch, ChannelValueAwsbProxy,
		"sk-ant-a https://bedrock-mantle.us-east-1.api.aws\nsk-ant-b,https://bedrock-runtime.eu-west-3.amazonaws.com")
	if err != nil || len(proxyOK) != 2 ||
		proxyOK[0].BaseURL != "https://bedrock-mantle.us-east-1.api.aws" ||
		proxyOK[1].Key != "sk-ant-b" ||
		proxyOK[1].BaseURL != "https://bedrock-runtime.eu-west-3.amazonaws.com" {
		t.Fatalf("awsb_proxy parse: keys = %+v err = %v", proxyOK, err)
	}
	if _, err = parseSubmitKeys(models.SupplyKeyModeBatch, ChannelValueAwsbProxy,
		"sk-ant-a https://evil.example.com"); err == nil || !strings.Contains(err.Error(), "BaseURL 只能是 AWS 官方地址") {
		t.Fatalf("awsb_proxy foreign base_url: err = %v", err)
	}
	if _, err = parseSubmitKeys(models.SupplyKeyModeBatch, ChannelValueAwsbProxy, "sk-ant-a"); err == nil ||
		!strings.Contains(err.Error(), "每行须为") {
		t.Fatalf("awsb_proxy missing base_url: err = %v", err)
	}
	if _, err = parseSubmitKeys(models.SupplyKeyModeSingle, ChannelValueAwsbProxy, "sk-ant-a\nsk-ant-b"); err == nil ||
		!strings.Contains(err.Error(), "单个上传只能填一个密钥") {
		t.Fatalf("awsb_proxy single multi-line: err = %v", err)
	}
	// Vertex 单个上传从紧：整体一份 JSON 对象 = 一把；逐行多个服务账号 /
	// 多行 AIza = 多把，一律拒绝。
	oneDoc, err := parseSubmitKeys(models.SupplyKeyModeSingle, ChannelValueVertexGemini,
		"{\n  \"project_id\": \"p\",\n  \"private_key\": \"k\"\n}")
	if err != nil || len(oneDoc) != 1 {
		t.Fatalf("vertex single pretty json: keys = %v err = %v", oneDoc, err)
	}
	if _, err = parseSubmitKeys(models.SupplyKeyModeSingle, ChannelValueVertexGemini,
		"{\"project_id\":\"a\"}\n{\"project_id\":\"b\"}"); err == nil ||
		!strings.Contains(err.Error(), "单个上传只能填一个密钥") {
		t.Fatalf("vertex single multi json lines: err = %v", err)
	}
	if _, err = parseSubmitKeys(models.SupplyKeyModeSingle, ChannelValueVertexClaude,
		"AIza-a\nAIza-b"); err == nil ||
		!strings.Contains(err.Error(), "单个上传只能填一个密钥") {
		t.Fatalf("vertex single multi api keys: err = %v", err)
	}
	if _, err = validSubmitLabel(strings.Repeat("标", models.SupplyKeyLabelMax+1)); err == nil ||
		!strings.Contains(err.Error(), "标签须为") {
		t.Fatalf("long label: err = %v", err)
	}
	if label, err := validSubmitLabel(" 七月批次 "); err != nil || label != "七月批次" {
		t.Fatalf("trim label = %q err = %v", label, err)
	}
	if label, err := validSubmitLabel(""); err != nil || label != "" {
		t.Fatalf("empty label = %q err = %v", label, err)
	}
}

// PushName：唯一性（随机段）、格式与空标签口径。
func TestPushName(t *testing.T) {
	a, b := PushName("七月"), PushName("七月")
	if a == b {
		t.Fatalf("push names collide: %s", a)
	}
	// 「标签-日期-时间-随机码」四段，随机段 6 位
	parts := strings.Split(a, "-")
	if len(parts) != 4 || parts[0] != "七月" || len(parts[3]) != 6 {
		t.Fatalf("push name shape = %q", a)
	}
	// 空标签 = 随机四位前缀顶上：「rand4-日期-时间-随机码」四段，永不留空
	empty := PushName("")
	eParts := strings.Split(empty, "-")
	if len(eParts) != 4 || len(eParts[0]) != 4 || len(eParts[1]) != 8 ||
		len(eParts[2]) != 6 || len(eParts[3]) != 6 {
		t.Fatalf("empty-seed name = %q, want rand4-date-time-rand6", empty)
	}
	// 满长标签（40 字符）生成名 ≤63：落 new-api 128 与 label 列 64 之内
	long := PushName(strings.Repeat("标", models.SupplyKeyLabelMax))
	if n := len([]rune(long)); n > 63 {
		t.Fatalf("long-label name = %d runes, want ≤63", n)
	}
}

// 查询：清单按提交聚合（计数现查）、过滤、分页；渠道明细归属校验与状态过滤。
func TestSupplyKeysListAndChannels(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	seedModelList(t, db, "anthropic", "claude-opus-4-5")
	enabledSiteWithRule(t, db, f.URL, "vip", 1, nil)

	s := keysSvc(db)
	ctx := context.Background()
	// 提交一：三把密钥 → 3 个任务；提交二：一把 → 1 个任务
	res1, err := s.Create(ctx, 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeBatch,
		Key: "sk-a\nsk-b\nsk-c", RequestID: "req-1", Label: "七月批次",
	})
	if err != nil {
		t.Fatalf("submit 1: %v", err)
	}
	res2, err := s.Create(ctx, 7, dto.SupplyKeyCreateReq{
		ChannelType: "anthropic", Models: []string{"claude-opus-4-5"}, Mode: models.SupplyKeyModeSingle,
		Key: "sk-d", RequestID: "req-2",
	})
	if err != nil {
		t.Fatalf("submit 2: %v", err)
	}
	// 模拟 worker 推进：提交一 1 建 1 败 1 待
	var subs1 []models.SupplyKeyChannel
	if err := db.Joins("JOIN nasub_supply_key k ON k.id = nasub_supply_key_channel.supply_key_id").
		Where("k.submit_id = ?", "req-1").Order("nasub_supply_key_channel.id ASC").
		Find(&subs1).Error; err != nil {
		t.Fatalf("load subs: %v", err)
	}
	if len(subs1) != 3 {
		t.Fatalf("subs of req-1 = %d, want 3", len(subs1))
	}
	states := map[int]string{subs1[0].Id: models.SupplyKeyChannelCreated, subs1[1].Id: models.SupplyKeyChannelFailed}
	for id, st := range states {
		if err := db.Model(&models.SupplyKeyChannel{}).Where("id = ?", id).Update("state", st).Error; err != nil {
			t.Fatalf("set state: %v", err)
		}
	}

	// 清单：按提交聚合，最新在前；计数现查
	list := make([]dto.SupplyKeyItem, 0)
	var count int64
	if err := s.List(ctx, 7, dto.SupplyKeyGetPageReq{}, &list, &count); err != nil {
		t.Fatalf("list: %v", err)
	}
	if count != 2 || len(list) != 2 {
		t.Fatalf("count=%d len=%d, want 2/2", count, len(list))
	}
	first, second := list[0], list[1]
	if first.SubmitId != "req-2" || first.KeyCount != 1 || first.Tasks != 1 || first.Pending != 1 {
		t.Fatalf("row(req-2) = %+v, want 1 key 1 task pending", first)
	}
	if second.SubmitId != "req-1" || second.Label != res1.Label || second.KeyCount != 3 ||
		second.Tasks != 3 || second.Pending != 1 || second.Pushed != 1 || second.Failed != 1 {
		t.Fatalf("row(req-1) = %+v, want 3 keys / 1待1建1败", second)
	}
	_ = res2

	// 状态聚合：一把停用整批按停用（保守口径），全启用才算启用
	if err := db.Model(&models.SupplyKey{}).Where("submit_id = ? AND line_no = ?", "req-1", 1).
		Update("status", models.SupplyKeyStatusOff).Error; err != nil {
		t.Fatalf("disable one key: %v", err)
	}
	list = make([]dto.SupplyKeyItem, 0)
	if err := s.List(ctx, 7, dto.SupplyKeyGetPageReq{}, &list, &count); err != nil {
		t.Fatalf("relist: %v", err)
	}
	if list[1].Status != models.SupplyKeyStatusOff || list[0].Status != models.SupplyKeyStatusOn {
		t.Fatalf("status = %d/%d, want req-1 off（混合批次）/ req-2 on", list[1].Status, list[0].Status)
	}

	// 过滤：分类精确、标签模糊
	list = make([]dto.SupplyKeyItem, 0)
	if err := s.List(ctx, 7, dto.SupplyKeyGetPageReq{ChannelType: "openai"}, &list, &count); err != nil {
		t.Fatalf("list by type: %v", err)
	}
	if count != 0 {
		t.Fatalf("openai filter count = %d, want 0", count)
	}
	if err := s.List(ctx, 7, dto.SupplyKeyGetPageReq{Label: "七月"}, &list, &count); err != nil {
		t.Fatalf("list by label: %v", err)
	}
	if count != 1 || list[0].SubmitId != "req-1" {
		t.Fatalf("label filter = %d rows, want only req-1", count)
	}

	// 时间窗口：左闭右开，口径=行上「最后更新时间」（密钥行与渠道子表行
	// 取大）——把 req-1 一条子表行拨到未来，仅罩子表时间的窗口也能捞出整
	// 个提交；窗口外的时间不回（密钥行时间在此之上仍算数）
	future := time.Now().Add(2 * time.Hour)
	if err := db.Model(&models.SupplyKeyChannel{}).Where("id = ?", subs1[2].Id).
		Update("updated_at", future).Error; err != nil {
		t.Fatalf("bump channel time: %v", err)
	}
	list = make([]dto.SupplyKeyItem, 0)
	if err := s.List(ctx, 7, dto.SupplyKeyGetPageReq{
		Start: future.Add(-time.Minute).Unix(), End: future.Add(time.Minute).Unix(),
	}, &list, &count); err != nil {
		t.Fatalf("list by future window: %v", err)
	}
	if count != 1 || len(list) != 1 || list[0].SubmitId != "req-1" {
		t.Fatalf("future window = count %d rows %v, want only req-1", count, list)
	}
	list = make([]dto.SupplyKeyItem, 0)
	if err := s.List(ctx, 7, dto.SupplyKeyGetPageReq{
		Start: future.Add(time.Minute).Unix(), End: future.Add(2 * time.Minute).Unix(),
	}, &list, &count); err != nil {
		t.Fatalf("list beyond window: %v", err)
	}
	if count != 0 || len(list) != 0 {
		t.Fatalf("beyond window = count %d rows %d, want 0", count, len(list))
	}
	// 拨回去：下面的渠道明细时间窗断言按原始 updated_at 口径计数
	if err := db.Model(&models.SupplyKeyChannel{}).Where("id = ?", subs1[2].Id).
		Update("updated_at", time.Now()).Error; err != nil {
		t.Fatalf("restore channel time: %v", err)
	}

	// 分页：pageSize=1 只回最新一条，总数仍 2
	list = make([]dto.SupplyKeyItem, 0)
	page := dto.SupplyKeyGetPageReq{}
	page.PageIndex, page.PageSize = 1, 1
	if err := s.List(ctx, 7, page, &list, &count); err != nil {
		t.Fatalf("paged list: %v", err)
	}
	if count != 2 || len(list) != 1 || list[0].SubmitId != "req-2" {
		t.Fatalf("paged = count %d rows %d first %s", count, len(list), list[0].SubmitId)
	}

	// 渠道明细：全部 3 行，站点名带上；state 过滤只回命中行
	channels := make([]dto.SupplyKeyChannelItem, 0)
	pageReq := dto.SupplyKeyChannelGetReq{SubmitId: "req-1"}
	if err := s.KeyChannels(ctx, 7, pageReq, &channels, &count); err != nil {
		t.Fatalf("channels: %v", err)
	}
	if count != 3 || len(channels) != 3 || channels[0].SiteName == "" ||
		channels[0].Models != 1 || channels[0].GroupName != "vip" {
		t.Fatalf("channels = count %d first %+v", count, channels[0])
	}
	// 冻结名单的模型名随行回（模型测试弹窗的清单源）
	if len(channels[0].ModelNames) != 1 || channels[0].ModelNames[0] != "claude-opus-4-5" {
		t.Fatalf("modelNames = %v, want [claude-opus-4-5]", channels[0].ModelNames)
	}
	pageReq.State = models.SupplyKeyChannelFailed
	if err := s.KeyChannels(ctx, 7, pageReq, &channels, &count); err != nil {
		t.Fatalf("channels by state: %v", err)
	}
	if count != 1 || channels[0].State != models.SupplyKeyChannelFailed {
		t.Fatalf("failed filter = %d rows state %s", count, channels[0].State)
	}

	// 渠道名称模糊过滤：按推送名找回（渠道名是站点侧定位渠道的唯一锚）
	if err := db.Model(&models.SupplyKeyChannel{}).Where("id = ?", subs1[0].Id).
		Update("channel_name", "auto-20261210-090000-zz99").Error; err != nil {
		t.Fatalf("rename channel: %v", err)
	}
	pageReq = dto.SupplyKeyChannelGetReq{SubmitId: "req-1", ChannelName: "zz99"}
	if err := s.KeyChannels(ctx, 7, pageReq, &channels, &count); err != nil {
		t.Fatalf("channels by name: %v", err)
	}
	if count != 1 || len(channels) != 1 || channels[0].ChannelName != "auto-20261210-090000-zz99" {
		t.Fatalf("name filter = count %d rows %d, want the renamed row", count, len(channels))
	}

	// 站点/供应商模糊过滤：站点名命中整批、供应商（归属人用户名）命中同
	// 一批，不命中的条件查空
	if err := db.Create(&adminmodels.SysUser{UserId: 7, Username: "gys", NickName: "n"}).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}
	pageReq = dto.SupplyKeyChannelGetReq{SubmitId: "req-1", SiteName: "密钥站"}
	if err := s.KeyChannels(ctx, 7, pageReq, &channels, &count); err != nil {
		t.Fatalf("channels by site: %v", err)
	}
	if count != 3 {
		t.Fatalf("site filter = %d, want all 3 rows", count)
	}
	pageReq = dto.SupplyKeyChannelGetReq{SubmitId: "req-1", Owner: "gys"}
	if err := s.KeyChannels(ctx, 7, pageReq, &channels, &count); err != nil {
		t.Fatalf("channels by owner: %v", err)
	}
	if count != 3 {
		t.Fatalf("owner filter = %d, want all 3 rows", count)
	}
	pageReq = dto.SupplyKeyChannelGetReq{SubmitId: "req-1", SiteName: "无此站", Owner: "gys"}
	if err := s.KeyChannels(ctx, 7, pageReq, &channels, &count); err != nil {
		t.Fatalf("channels by missing site: %v", err)
	}
	if count != 0 {
		t.Fatalf("missing site filter = %d, want 0", count)
	}

	// 状态过滤（站点侧现状口径，与渠道管理同款）：快照未刷时启用/禁用都
	// 不点名（created 行 cached_status 缺省 0）；快照启用进「启用」，摘出
	// 后进「禁用」
	pageReq = dto.SupplyKeyChannelGetReq{SubmitId: "req-1", Status: "1"}
	if err := s.KeyChannels(ctx, 7, pageReq, &channels, &count); err != nil {
		t.Fatalf("channels by status 1: %v", err)
	}
	if count != 0 {
		t.Fatalf("status 1 before snapshot = %d, want 0", count)
	}
	if err := db.Model(&models.SupplyKeyChannel{}).Where("id = ?", subs1[0].Id).
		Update("cached_status", 1).Error; err != nil {
		t.Fatalf("set cached status: %v", err)
	}
	if err := s.KeyChannels(ctx, 7, pageReq, &channels, &count); err != nil {
		t.Fatalf("channels by status 1 after snapshot: %v", err)
	}
	if count != 1 || channels[0].Id != subs1[0].Id {
		t.Fatalf("status 1 = count %d, want the snapshot-enabled row", count)
	}
	if err := db.Model(&models.SupplyKeyChannel{}).Where("id = ?", subs1[0].Id).
		Update("excluded", true).Error; err != nil {
		t.Fatalf("set excluded: %v", err)
	}
	pageReq.Status = "2"
	if err := s.KeyChannels(ctx, 7, pageReq, &channels, &count); err != nil {
		t.Fatalf("channels by status 2: %v", err)
	}
	if count != 1 || channels[0].Id != subs1[0].Id {
		t.Fatalf("status 2 = count %d, want the excluded row", count)
	}

	// 时间范围（渠道行 updated_at）：窗口外查空，覆盖窗口回全量
	now := time.Now()
	pageReq = dto.SupplyKeyChannelGetReq{SubmitId: "req-1", End: now.Add(-time.Hour).Unix()}
	if err := s.KeyChannels(ctx, 7, pageReq, &channels, &count); err != nil {
		t.Fatalf("channels stale window: %v", err)
	}
	if count != 0 {
		t.Fatalf("stale window = %d, want 0", count)
	}
	pageReq = dto.SupplyKeyChannelGetReq{SubmitId: "req-1", Start: now.Add(-time.Hour).Unix(), End: now.Add(time.Hour).Unix()}
	if err := s.KeyChannels(ctx, 7, pageReq, &channels, &count); err != nil {
		t.Fatalf("channels wide window: %v", err)
	}
	if count != 3 {
		t.Fatalf("wide window = %d, want 3", count)
	}

	// 归属：别人的提交查不到（同一口径「提交不存在」）
	pageReq = dto.SupplyKeyChannelGetReq{SubmitId: "req-1"}
	if err := s.KeyChannels(ctx, 8, pageReq, &channels, &count); err == nil ||
		!strings.Contains(err.Error(), "提交不存在") {
		t.Fatalf("foreign submit: err = %v", err)
	}
	// 清单同理只回自己的
	if err := s.List(ctx, 8, dto.SupplyKeyGetPageReq{}, &list, &count); err != nil {
		t.Fatalf("foreign list: %v", err)
	}
	if count != 0 {
		t.Fatalf("foreign list count = %d, want 0", count)
	}
}

// 上号选项：只有「启用站点 × 启用规则 × 有可推模型 × 有类型码」的分类
// 进候选（工作台门 /upload-options 的口径），groups/models 是命中并集
// （glm 停用行剔除）；目录里其余分类无类型码/无规则，一个都进不来。
func TestSupplyKeysUploadOptions(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	seedModelList(t, db, "anthropic", "claude-opus-4-5", "glm-4")
	enabledSiteWithRule(t, db, f.URL, "vip", 2, []dto.SiteRuleModel{
		{Model: "claude-opus-4-5", Rate: 0.8, Enabled: true},
		{Model: "glm-4", Rate: 0, Enabled: false},
	})

	s := keysSvc(db)
	list := make([]dto.SupplyKeyUploadOption, 0)
	if err := s.UploadOptions(context.Background(), &list); err != nil {
		t.Fatalf("upload options: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("options = %+v, want exactly the anthropic row", list)
	}
	got := list[0]
	if got.Value != "anthropic" || got.Name == "" {
		t.Fatalf("option = %+v, want anthropic row", got)
	}
	if len(got.Groups) != 1 || got.Groups[0] != "vip" {
		t.Fatalf("groups = %v, want [vip]", got.Groups)
	}
	if len(got.Models) != 1 || got.Models[0] != "claude-opus-4-5" {
		t.Fatalf("models = %v, want [claude-opus-4-5] (disabled glm dropped)", got.Models)
	}
}
