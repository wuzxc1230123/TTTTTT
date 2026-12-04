package channels

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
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

func TestPushNameBuildsLabelTimestampNonce(t *testing.T) {
	for _, label := range []string{"主渠道", "abc"} {
		name := PushName(label)
		if !strings.HasPrefix(name, label+"-") {
			t.Errorf("PushName(%q) = %q; want the label first", label, name)
		}
		// label-20060102150405SSS-xxxx: 17-digit time and 4 random, dash-joined
		if got := len([]rune(name)) - len([]rune(label)); got != 23 {
			t.Errorf("PushName(%q) suffix = %d chars; want 23", label, got)
		}
	}
	if a, b := PushName("x"), PushName("x"); a == b {
		t.Errorf("two pushes of one label share a name: %q", a)
	}
}

func TestValidLabel(t *testing.T) {
	if got, err := validLabel("  x  "); err != nil || got != "x" {
		t.Errorf("a plain label refused: %q, %v", got, err)
	}
	// Empty is allowed now: Create fills it with an auto- label, so a
	// supplier never has to invent one.
	if got, err := validLabel("   "); err != nil || got != "" {
		t.Errorf("a blank label must pass clean: %q, %v", got, err)
	}
	if _, err := validLabel(strings.Repeat("a", 41)); err == nil {
		t.Error("41 characters accepted")
	}
	if _, err := validLabel("a\x00b"); err == nil {
		t.Error("a control character accepted")
	}
}

func TestAutoLabel(t *testing.T) {
	l := autoLabel()
	// auto-YYYYMMDD-HHMMSS-xxxx, the suffix from PushName's alphabet
	if !strings.HasPrefix(l, "auto-") || len(l) != len("auto-20060102-150405-abcd") {
		t.Errorf("autoLabel = %q; want auto-YYYYMMDD-HHMMSS-xxxx", l)
	}
	for _, r := range l[len(l)-4:] {
		if !strings.ContainsRune(nameAlphabet, r) {
			t.Errorf("autoLabel = %q; suffix rune %q outside the alphabet", l, r)
		}
	}
	if a, b := autoLabel(), autoLabel(); a == b {
		t.Errorf("two auto labels collided: %q", a)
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
