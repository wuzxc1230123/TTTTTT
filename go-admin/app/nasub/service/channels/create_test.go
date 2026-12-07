package channels

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/glebarez/sqlite"
	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
	"gorm.io/gorm"
)

func TestPickModelsKeepsTheTemplateOrder(t *testing.T) {
	got, err := pickModels("a, b ,c", "c,b")
	if err != nil || got != "b,c" {
		t.Fatalf("pickModels = %q, %v; want b,c", got, err)
	}
	if _, err := pickModels("a,b", "a,d"); err == nil {
		t.Error("a model outside the template accepted")
	}
	if _, err := pickModels("a,b", "  "); err == nil {
		t.Error("an empty selection accepted")
	}
}

func TestPushNameBuildsLabelDateTimeNonce(t *testing.T) {
	for _, label := range []string{"主渠道", "abc"} {
		name := PushName(label)
		// 「标识-日期-时间-随机码」：label-YYYYMMDD-HHMMSS-xxxx，标签后
		// 1+8+1+6+1+4 = 21 个字符
		if !strings.HasPrefix(name, label+"-") {
			t.Errorf("PushName(%q) = %q; want the label first", label, name)
		}
		if got := len([]rune(name)) - len([]rune(label)); got != 21 {
			t.Errorf("PushName(%q) suffix = %d chars; want 21 (date-time-nonce)", label, got)
		}
	}
	if a, b := PushName("x"), PushName("x"); a == b {
		t.Errorf("two pushes of one label share a name: %q", a)
	}
	// 种子上限 40：生成名 ≤61 字符，在主表 label 列（64）与 new-api 的 128 之内
	if got := len([]rune(PushName(strings.Repeat("a", 40)))); got > 64 {
		t.Errorf("PushName of a 40-rune seed = %d runes; want ≤64", got)
	}
}

func TestValidLabel(t *testing.T) {
	if got, err := validLabel("  x  "); err != nil || got != "x" {
		t.Errorf("a plain label refused: %q, %v", got, err)
	}
	// Empty is refused: the 批次名称 is the main table's own name and the
	// query key — a submission without one has nothing to hang under.
	if _, err := validLabel("   "); err == nil {
		t.Error("a blank label accepted")
	}
	if _, err := validLabel(strings.Repeat("a", 41)); err == nil {
		t.Error("41 characters accepted")
	}
	if _, err := validLabel("a\x00b"); err == nil {
		t.Error("a control character accepted")
	}
}

// 单模板上号已下线：渠道必须挂在渠道主表（上传批次）下才有出账与结算的
// 归属。传了 template_id 直接 400——不碰库、不碰站点。
func TestCreateRefusesRetiredTemplatePath(t *testing.T) {
	_, err := Create(context.Background(), nil, 1, true, CreateRequest{TemplateID: 5, Key: "k"})
	var ce *connection.Error
	if !errors.As(err, &ce) || ce.Status != http.StatusBadRequest {
		t.Fatalf("Create with template_id = %v; want a 400", err)
	}
}

// 不挂批次的渠道不落库：createChannels 没拿到主表行就拒绝。
func TestCreateChannelsRefuseNoBatch(t *testing.T) {
	if _, err := createChannels(context.Background(), nil, []NewChannel{{Label: "x"}}, nil); !errors.Is(err, ErrNoBatch) {
		t.Fatalf("createChannels without a batch = %v; want ErrNoBatch", err)
	}
}

func TestPushStateSums(t *testing.T) {
	for _, c := range []struct {
		states []string
		want   string
	}{
		{[]string{"created", "created"}, "done"},
		{[]string{"created", "pending"}, "partial"},
		{[]string{"failed", "pending"}, "failed"},
		{[]string{"pending"}, "pending"},
		{nil, "pending"},
	} {
		var ps []Placement
		for _, s := range c.states {
			ps = append(ps, Placement{State: s})
		}
		if got := pushState(ps); got != c.want {
			t.Errorf("pushState(%v) = %s, want %s", c.states, got, c.want)
		}
	}
}

func TestCleanKeyDropsEmptyLines(t *testing.T) {
	if got := CleanKey(" k1 \n\nk2\n"); got != "k1\nk2" {
		t.Errorf("CleanKey = %q", got)
	}
}

func TestCheckMode(t *testing.T) {
	if err := checkMode(CreateRequest{Mode: "single"}, "k1\nk2"); err == nil {
		t.Error("two plain keys in single mode accepted")
	}
	if err := checkMode(CreateRequest{Mode: "single"}, "{\n\"a\": 1\n}"); err != nil {
		t.Errorf("a JSON key spanning lines refused: %v", err)
	}
	if err := checkMode(CreateRequest{Mode: "batch", Type: typeCodex}, "k"); err == nil {
		t.Error("a Codex batch accepted")
	}
	if err := checkMode(CreateRequest{Mode: "multi_to_single", MultiKeyMode: "stride"}, "k"); err == nil {
		t.Error("an unknown multi_key_mode accepted")
	}
}

func TestParseSpecRoundTrip(t *testing.T) {
	sp := Spec{ChannelInput: newapi.ChannelInput{Models: "m"}, Mode: "single"}
	raw, err := json.Marshal(sp)
	if err != nil {
		t.Fatal(err)
	}
	back := parseSpec(raw)
	if back.Mode != "single" || back.Models != "m" || back.Type != 0 {
		t.Errorf("round trip: %+v", back)
	}
	if back := parseSpec(nil); back.Mode != "" { // a spec from before pools
		t.Errorf("empty spec: %+v", back)
	}
	if back := parseSpec(json.RawMessage("not json")); back.Mode != "" { // logged, answered empty
		t.Errorf("unreadable spec: %+v", back)
	}
}

func TestNewRemarkDistinguishesOwners(t *testing.T) {
	a, b := newRemark(7, 7), newRemark(7, 7)
	if !strings.HasPrefix(a, "admin:a7:") || !strings.HasPrefix(b, "admin:a7:") || a == b {
		t.Errorf("admin remarks: %q %q", a, b)
	}
	c := newRemark(7, 3)
	if !strings.HasPrefix(c, "portal:u7:") {
		t.Errorf("supplier remark: %q", c)
	}
}

// applyTemplateExtra：请求值覆盖模板基线，请求缺的字段由模板补底；模板
// 没有 extra 时请求原样通过。
func TestApplyTemplateExtra(t *testing.T) {
	one, zero := 1, 0
	tpl := Template{Extra: &models.TemplateExtra{
		Other: `{"default":"global"}`, ModelMapping: `{"m":"t"}`, Tag: "vip",
		AutoBan: &zero, OpenAIOrganization: "org-t"}}
	req := newapi.Extra{Other: "us-east5", AutoBan: &one}
	got := applyTemplateExtra(req, tpl)
	if got.Other != "us-east5" { // 请求覆盖
		t.Errorf("other: %q", got.Other)
	}
	if got.ModelMapping != `{"m":"t"}` { // 模板补底
		t.Errorf("model_mapping: %q", got.ModelMapping)
	}
	if got.Tag != "vip" || got.OpenAIOrganization != "org-t" {
		t.Errorf("template fill: %q %q", got.Tag, got.OpenAIOrganization)
	}
	if got.AutoBan == nil || *got.AutoBan != 1 { // 请求已设,模板不覆盖
		t.Errorf("auto_ban: %v", got.AutoBan)
	}
	empty := applyTemplateExtra(newapi.Extra{Tag: "own"}, Template{})
	if empty.Tag != "own" || empty.ModelMapping != "" {
		t.Errorf("no baseline: %+v", empty)
	}
	fallback := applyTemplateExtra(newapi.Extra{}, tpl)
	if fallback.AutoBan == nil || *fallback.AutoBan != 0 { // 请求未设,模板补
		t.Errorf("auto_ban fallback: %v", fallback.AutoBan)
	}
}

// Spec 的代理快照随 JSON 往返（[]byte 走 base64），且不进 CreateRequest：
// 密钥与代理都只在推送时注入，spec 里的 key 字段恒为空。
func TestSpecProxySealedRoundTrip(t *testing.T) {
	sp := Spec{ChannelInput: newapi.ChannelInput{Models: "m"}, Mode: "single", ProxySealed: []byte{1, 2, 0xFF}}
	raw, err := json.Marshal(sp)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"key":`) && !strings.Contains(string(raw), `"key":""`) {
		t.Errorf("spec 不应携带密钥值: %s", raw)
	}
	back := parseSpec(raw)
	if !bytes.Equal(back.ProxySealed, []byte{1, 2, 0xFF}) {
		t.Errorf("proxy round trip: %v", back.ProxySealed)
	}
	// CreateRequest 只带 ChannelInput：代理密文不会发往远端。
	req := newapi.CreateRequest{Mode: back.Mode, Channel: back.ChannelInput}
	body, _ := json.Marshal(req)
	if strings.Contains(string(body), "proxy") {
		t.Errorf("proxy 不应出现在远端请求体: %s", body)
	}
}

// overlayEditExtra：编辑表单字段（other/settings/组织/地址）与模型映射以
// 提交为准（可清空——表单回填会带回现值，清掉是提交方的明确选择），其余
// 字段保留 spec 冻结值——模板基线（覆盖/标签）不随一次改密钥被抹掉。
func TestOverlayEditExtra(t *testing.T) {
	spec := newapi.Extra{Other: "us-central1", Settings: `{"aws_key_type":"ak_sk"}`,
		ModelMapping: `{"m":"t"}`, HeaderOverride: `{"X-Up":"key"}`, Tag: "vip"}
	form := newapi.Extra{Other: "us-east5", Settings: `{"aws_key_type":"api_key"}`,
		OpenAIOrganization: "org", ModelMapping: `{"m":"t2"}`}
	got := overlayEditExtra(spec, form)
	if got.Other != "us-east5" || got.Settings != `{"aws_key_type":"api_key"}` {
		t.Errorf("表单字段应以提交为准: %+v", got)
	}
	if got.ModelMapping != `{"m":"t2"}` {
		t.Errorf("模型映射应以表单为准: %+v", got)
	}
	if got.HeaderOverride != `{"X-Up":"key"}` || got.Tag != "vip" {
		t.Errorf("基线字段被抹掉: %+v", got)
	}
	// 表单清空动态字段与模型映射：可清（必填类型由 extraRules 拦截），其余基线仍保留。
	empty := overlayEditExtra(spec, newapi.Extra{})
	if empty.Other != "" || empty.Settings != "" || empty.ModelMapping != "" {
		t.Errorf("清空语义: %+v", empty)
	}
	if empty.HeaderOverride != `{"X-Up":"key"}` || empty.Tag != "vip" {
		t.Errorf("清空误伤基线: %+v", empty)
	}
}

// supplierEditExtra：供应商的编辑回含动态字段与模型映射（可看可改）——
// 其余模板基线（含可能带凭据的 header_override）不随渠道列表回显泄漏。
func TestSupplierEditExtra(t *testing.T) {
	e := newapi.Extra{Other: "us-central1", Settings: `{"vertex_key_type":"json"}`,
		OpenAIOrganization: "org", ModelMapping: `{"m":"t"}`, HeaderOverride: `{"X-Up":"key"}`,
		ParamOverride: `{"a":1}`, Tag: "vip", BaseURL: "https://x.example"}
	got := supplierEditExtra(e)
	if got.Other != "us-central1" || got.Settings != `{"vertex_key_type":"json"}` || got.OpenAIOrganization != "org" {
		t.Errorf("表单字段丢失: %+v", got)
	}
	if got.ModelMapping != `{"m":"t"}` {
		t.Errorf("模型映射应回显: %+v", got)
	}
	if got.HeaderOverride != "" || got.ParamOverride != "" ||
		got.Tag != "" || got.BaseURL != "" {
		t.Errorf("基线字段泄漏给供应商: %+v", got)
	}
}

// mergeEditExtra（管理员编辑）：请求里出现的基线键替换（空串即清空），
// 没出现的保留 spec 冻结值——老客户端不带新键时不会误清。
func TestMergeEditExtra(t *testing.T) {
	spec := newapi.Extra{ModelMapping: `{"m":"t"}`, HeaderOverride: `{"X-Up":"key"}`,
		ParamOverride: `{"a":1}`, Tag: "vip"}
	keys := editExtraKeys(json.RawMessage(`{"model_mapping":"","tag":"new"}`))
	got := mergeEditExtra(spec, newapi.Extra{ModelMapping: "", Tag: "new"}, keys)
	if got.ModelMapping != "" { // 请求带键且为空串 → 清空
		t.Errorf("present-empty 应清空: %q", got.ModelMapping)
	}
	if got.Tag != "new" { // 带键非空 → 替换
		t.Errorf("present 应替换: %q", got.Tag)
	}
	if got.HeaderOverride != `{"X-Up":"key"}` || got.ParamOverride != `{"a":1}` { // 缺键 → 保留
		t.Errorf("absent 应保留: %+v", got)
	}
	// 非法 JSON 或空体：键集为空,全保留
	legacy := mergeEditExtra(spec, newapi.Extra{}, editExtraKeys(nil))
	if legacy.ModelMapping != `{"m":"t"}` || legacy.Tag != "vip" {
		t.Errorf("legacy 全保留: %+v", legacy)
	}
}

// 补齐失败命中的守卫路径（在触达任何推送/模板逻辑之前返回）：
//   - 批次不存在 → 404「要补齐的批次不存在」；
//   - 批次存在但归属他人且非全数据 → 同样 404（不确认存在性）；
//   - 提交幂等键命中时，幂等回放优先于补齐查询——重复提交永不 404。
var retryRun atomic.Int64

func TestCreateRetryOfSupplyRefusals(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:retry-refusal-%d?mode=memory&cache=shared", retryRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Supply{}, &models.Channel{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	// 批次不存在
	_, err = Create(context.Background(), db, 7, false, CreateRequest{RetryOfSupply: 999, Key: "sk-x"})
	if err == nil || !strings.Contains(err.Error(), "要补齐的批次不存在") {
		t.Fatalf("未知批次应 404, 得 %v", err)
	}

	// 归属他人且非全数据
	mine := models.Supply{OwnerUserId: 8, Label: "audit-b", Status: 1}
	if err := db.Create(&mine).Error; err != nil {
		t.Fatalf("seed supply: %v", err)
	}
	_, err = Create(context.Background(), db, 7, false, CreateRequest{RetryOfSupply: int(mine.Id), Key: "sk-x"})
	if err == nil || !strings.Contains(err.Error(), "要补齐的批次不存在") {
		t.Fatalf("他人批次对非全数据调用者应 404, 得 %v", err)
	}

	// 幂等键命中优先：同 request_id 的重放即使带着未知 retry_of_supply 也
	// 返回原批次（预检在补齐查询之前）。批次行照 createMatched 落库的形态
	// 播种——名称是「标识-日期-时间-随机码」、模式已定型——回放要拿它比对
	// 内容（见 replayAllowed），不是只认键。
	rid := "retry-idem-1"
	idem := models.Supply{OwnerUserId: 7, Label: "audit-idem-20260101-000000-abcd", Mode: "single", KeyCount: 1,
		Status: 1, RequestId: &rid}
	if err := db.Create(&idem).Error; err != nil {
		t.Fatalf("seed idem supply: %v", err)
	}
	if err := db.Create(&models.Channel{Id: 700, OwnerUserId: 7, SupplyId: &[]int{int(idem.Id)}[0]}).Error; err != nil {
		t.Fatalf("seed channel: %v", err)
	}
	if err := db.Exec("UPDATE nasub_channel SET deleted_at = 0 WHERE id = 700").Error; err != nil {
		t.Fatalf("fix deleted_at: %v", err)
	}
	res, err := Create(context.Background(), db, 7, false,
		CreateRequest{RequestId: rid, Label: "audit-idem", RetryOfSupply: 999, Key: "sk-x"})
	if err != nil {
		t.Fatalf("幂等回放不应失败, 得 %v", err)
	}
	if !res.Replayed {
		t.Errorf("幂等回放应带 Replayed 标记")
	}
	if res.SupplyID != int(idem.Id) || len(res.Channels) != 1 || res.Channels[0].ID != 700 {
		t.Fatalf("幂等回放应返回原批次, 得 %+v", res)
	}
}
