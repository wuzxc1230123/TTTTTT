package channels

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/newapi"
)

// 渠道编辑的分段（edit.go）。拆出 SetKey 之前，带地址的两种密钥形态
// （Azure 三段式、AWS Claude 代理）换密钥这条路没有任何用例直接走到——代理
// 治理的用例只改出口。这里把每一段各自钉住：每段只认自己的输入，断言不掺
// 站点与数据库。

func TestTakeKeyApartFollowsTheChannelTypesShape(t *testing.T) {
	const awsBase = "https://bedrock-runtime.us-east-1.amazonaws.com"
	cases := []struct {
		name       string
		typ        int
		key        string
		want       keyChange
		wantStatus int
	}{
		{"a plain type's key stays whole", 1, "sk-x\nsk-y", keyChange{key: "sk-x\nsk-y"}, 0},
		{"Azure: resource|key|version", typeAzure, "res-east|SECRET1|2024-06-01",
			keyChange{key: "SECRET1", base: "https://res-east.openai.azure.com", ver: "2024-06-01"}, 0},
		{"Azure: several lines share the address", typeAzure, "res-east|K1|2024-06-01\nres-east|K2|2024-06-01",
			keyChange{key: "K1\nK2", base: "https://res-east.openai.azure.com", ver: "2024-06-01"}, 0},
		{"Azure: a line that is not three segments", typeAzure, "SECRET1", keyChange{key: "SECRET1"}, http.StatusBadRequest},
		{"AWS Claude proxy: key,BaseURL", typeAWS, "sk-a," + awsBase,
			keyChange{key: "sk-a", awsMode: "claude_proxy", awsBase: awsBase}, 0},
		{"AWS Bedrock: no comma, the key stays whole", typeAWS, "AKIA-example", keyChange{key: "AKIA-example"}, 0},
		{"AWS Claude proxy: an address off the whitelist", typeAWS, "sk-a,https://evil.example",
			keyChange{key: "sk-a,https://evil.example"}, http.StatusBadRequest},
		{"no key: nothing is taken apart, whatever the type", typeAzure, "", keyChange{}, 0},
	}
	for _, tc := range cases {
		got, err := takeKeyApart(context.Background(), tc.typ, tc.key)
		if tc.wantStatus != 0 {
			if !isStatus(err, tc.wantStatus) {
				t.Errorf("%s: err = %v, want status %d", tc.name, err, tc.wantStatus)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("%s: takeKeyApart = %+v, %v; want %+v", tc.name, got, err, tc.want)
		}
	}
}

// azureSpec 是一条已上号的 Azure 渠道的 spec：地址与版本是当初密钥带出来的。
func azureSpec() Spec {
	sp := Spec{BaseURL: "https://old.openai.azure.com", Models: "a,b"}
	sp.Type = typeAzure
	sp.Extra = newapi.Extra{Other: "2024-01-01", BaseURL: "https://old.openai.azure.com", Tag: "keep"}
	return sp
}

func TestApplyExtraEditKeepsTheCurrentValueWhenNothingIsSubmitted(t *testing.T) {
	sp := azureSpec()
	before := sp
	extra, err := applyExtraEdit(&sp, keyChange{key: "NEW"}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(sp, before) || extra != before.Extra {
		t.Fatalf("an edit that carries no extra moved the spec:\nbefore %+v\nafter  %+v\nextra  %+v", before, sp, extra)
	}
}

// 新密钥带着地址：地址与版本无条件随密钥换装——表单里合出来的旧值、提交
// 进来的别的地址，都以密钥为准；模板冻结的其余字段原样留着。
func TestApplyExtraEditLetsTheKeysAddressWin(t *testing.T) {
	kc := keyChange{key: "NEW", base: "https://new.openai.azure.com", ver: "2025-02-01"}

	sp := azureSpec()
	extra, err := applyExtraEdit(&sp, kc, nil, false) // 只换密钥
	if err != nil {
		t.Fatal(err)
	}
	if sp.BaseURL != kc.base || sp.Extra.BaseURL != kc.base || sp.Extra.Other != kc.ver {
		t.Fatalf("address/version = %q / %q / %q, want the key's %q / %q / %q",
			sp.BaseURL, sp.Extra.BaseURL, sp.Extra.Other, kc.base, kc.base, kc.ver)
	}
	if extra != sp.Extra || extra.Tag != "keep" {
		t.Fatalf("the pushed extra %+v drifted from the spec %+v", extra, sp.Extra)
	}

	sp = azureSpec()
	patch := json.RawMessage(`{"base_url":"https://form.openai.azure.com"}`)
	if _, err := applyExtraEdit(&sp, kc, patch, false); err != nil { // 表单还提交了另一个地址
		t.Fatal(err)
	}
	if sp.BaseURL != kc.base {
		t.Fatalf("address = %q with a new key and a form address; want the key's %q", sp.BaseURL, kc.base)
	}
}

// 没换密钥的附加配置编辑：「留空 = 不动」回填渠道现值（供应商端看不到
// Azure 地址），提交的动态字段以提交为准，基线不被抹掉。
func TestApplyExtraEditRefillsWhatTheFormLeftOut(t *testing.T) {
	sp := azureSpec()
	extra, err := applyExtraEdit(&sp, keyChange{key: ""}, json.RawMessage(`{"other":"2025-03-01"}`), true)
	if err != nil {
		t.Fatal(err)
	}
	if sp.BaseURL != "https://old.openai.azure.com" || sp.Extra.BaseURL != "https://old.openai.azure.com" {
		t.Fatalf("address = %q / %q, want kept at the channel's", sp.BaseURL, sp.Extra.BaseURL)
	}
	if extra.Other != "2025-03-01" || extra.Tag != "keep" {
		t.Fatalf("extra = %+v, want the submitted version and the frozen tag", extra)
	}
	// 管理员提交了空版本：Azure 的版本对表单也是隐藏字段，同样回填。
	sp = azureSpec()
	if extra, err = applyExtraEdit(&sp, keyChange{}, json.RawMessage(`{"other":""}`), false); err != nil {
		t.Fatal(err)
	}
	if extra.Other != "2024-01-01" {
		t.Fatalf("version = %q after an empty submit, want the channel's kept", extra.Other)
	}
}

func TestApplyExtraEditRefusesWhatTheEditFormMayNotWrite(t *testing.T) {
	cases := []struct {
		name  string
		typ   int
		patch string
	}{
		{"the relay exit goes through its own fields", 1, `{"setting":"{\"proxy\":\"http://8.8.8.8:3128\"}"}`},
		{"an unknown key", 1, `{"nope":1}`},
		{"an address for a type whose address is the template's", 1, `{"base_url":"https://docs.openai.azure.com"}`},
		{"a broken object", 1, `{"auto_ban":2}`},
	}
	for _, tc := range cases {
		sp := Spec{}
		sp.Type = tc.typ
		if _, err := applyExtraEdit(&sp, keyChange{}, json.RawMessage(tc.patch), false); !isStatus(err, http.StatusBadRequest) {
			t.Errorf("%s: err = %v, want 400", tc.name, err)
		}
	}
}

// AWS Claude 代理换密钥：Base URL 随密钥行换装；地址之外的字段不动。
func TestApplyExtraEditMovesTheAwsClaudeProxyAddress(t *testing.T) {
	const awsBase = "https://bedrock-runtime.us-east-1.amazonaws.com"
	sp := Spec{BaseURL: "https://bedrock-runtime.eu-west-1.amazonaws.com", Models: "a"}
	sp.Type = typeAWS
	sp.Extra = newapi.Extra{BaseURL: sp.BaseURL, Other: "us-east-1"}
	kc, err := takeKeyApart(context.Background(), typeAWS, "sk-new,"+awsBase)
	if err != nil {
		t.Fatal(err)
	}
	extra, err := applyExtraEdit(&sp, kc, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if sp.BaseURL != awsBase || sp.Extra.BaseURL != awsBase || extra.BaseURL != awsBase {
		t.Fatalf("address = %q / %q / %q, want the key line's %q", sp.BaseURL, sp.Extra.BaseURL, extra.BaseURL, awsBase)
	}
	if extra.Other != "us-east-1" {
		t.Fatalf("other = %q, want left alone by the key line", extra.Other)
	}
}

func strp(s string) *string { return &s }

func intp(n int) *int { return &n }

// 出口 / RPM 是 patch 语义：nil 不动、显式空清除；掩码回显的原样提交等于
// 没改（凭据不能被抹掉）；推给站点的 extra 跟着 spec 的 setting 走。
func TestApplyRelayEditPatchesTheExitAndKeepsTheMaskedRoundTrip(t *testing.T) {
	const full = "http://pooluser:S3cret@proxy.example:8080"
	fresh := func() (Spec, newapi.Extra) {
		sp := Spec{}
		sp.Extra = newapi.Extra{Setting: composeSetting(full, 30, 5), Tag: "keep"}
		return sp, newapi.Extra{Setting: "stale"} // 推送用的那份，故意是旧的
	}

	// 没带出口字段：什么都不动，连 extra 都不重取。
	sp, extra := fresh()
	was, now, err := applyRelayEdit(&sp, &extra, RelayPolicy{})
	if err != nil || was != "" || now != "" || extra.Setting != "stale" {
		t.Fatalf("no relay fields = (%q, %q, %v), extra.Setting %q; want nothing touched", was, now, err, extra.Setting)
	}

	// 供应商把掩码回显原样提交回来 = 没改：凭据还在，RPM 也还在。
	sp, extra = fresh()
	was, now, err = applyRelayEdit(&sp, &extra, RelayPolicy{Proxy: strp("http://proxy.example:8080")})
	st := parseSettingPublic(extra.Setting)
	if err != nil || was != full || now != full || st.Proxy != full || st.RpmLimit != 30 || st.RpmRampMinutes != 5 {
		t.Fatalf("the masked round trip = (%q → %q, %v), setting %+v; want the full proxy and the RPM kept", was, now, err, st)
	}
	if extra != sp.Extra || extra.Tag != "keep" {
		t.Fatalf("the pushed extra %+v is not the spec's %+v — an RPM/proxy change would never reach the pools", extra, sp.Extra)
	}

	// 显式清空 = 清除；换成别的地址照常生效。
	sp, extra = fresh()
	was, now, err = applyRelayEdit(&sp, &extra, RelayPolicy{Proxy: strp("")})
	if err != nil || was != full || now != "" || parseSettingPublic(extra.Setting).Proxy != "" {
		t.Fatalf("clearing the proxy = (%q → %q, %v), setting %q; want it gone", was, now, err, extra.Setting)
	}
	sp, extra = fresh()
	if was, now, err = applyRelayEdit(&sp, &extra, RelayPolicy{Proxy: strp(" http://8.8.8.8:3128 "), RpmLimit: intp(0), RpmRampMinutes: intp(0)}); err != nil ||
		was != full || now != "http://8.8.8.8:3128" || extra.Setting != `{"proxy":"http://8.8.8.8:3128"}` {
		t.Fatalf("replacing the proxy = (%q → %q, %v), setting %q", was, now, err, extra.Setting)
	}
}

func TestApplyRelayEditRefusesWhatItCannotPush(t *testing.T) {
	cases := []struct {
		name string
		pol  RelayPolicy
	}{
		{"a negative RPM limit", RelayPolicy{RpmLimit: intp(-1)}},
		{"a ramp longer than an hour", RelayPolicy{RpmRampMinutes: intp(61)}},
		{"a ramp without a limit", RelayPolicy{RpmRampMinutes: intp(5)}},
		{"a private address", RelayPolicy{Proxy: strp("http://127.0.0.1:1080")}},
		{"an unsupported scheme", RelayPolicy{Proxy: strp("ftp://8.8.8.8:21")}},
	}
	for _, tc := range cases {
		sp := Spec{}
		extra := newapi.Extra{Setting: "untouched"}
		if _, _, err := applyRelayEdit(&sp, &extra, tc.pol); !isStatus(err, http.StatusBadRequest) {
			t.Errorf("%s: err = %v, want 400", tc.name, err)
		} else if extra.Setting != "untouched" || sp.Extra.Setting != "" {
			t.Errorf("%s: a refused edit moved the setting to %q / %q", tc.name, sp.Extra.Setting, extra.Setting)
		}
	}
}

// 端到端：给已上号的 Azure 渠道换一把带地址的密钥——站点收到纯密钥与新地址，
// 落库的 spec 跟着换装，密钥本身不落库（方案 B）；格式不对的密钥在碰到站点
// 之前就被拒。
func TestSetKeyMovesAnAzureChannelToTheKeysAddress(t *testing.T) {
	env := seedSubmission(t, false, models.Template{Name: "AZ", ChannelType: typeAzure,
		BaseUrl: "https://a.example", Models: "a,b"})
	// 模板按分组匹配，分组的类型得与提交一致。
	if err := env.db.Model(&env.group).Update("channel_type", typeAzure).Error; err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	admin := Caller{UserID: 7, AllData: true}
	res, err := Create(ctx, env.db, 7, false, CreateRequest{Label: "az", Type: typeAzure, GroupID: env.group.Id,
		Models: "a,b", Mode: "single", Key: "res-1|SECRET1|2024-06-01"})
	if err != nil || len(res.Channels) != 1 {
		t.Fatalf("create = %d channels, %v; want the Azure channel", len(res.Channels), err)
	}

	pending, err := (Service{}).SetKey(ctx, admin, res.Channels[0].ID, "res-2|SECRET2|2025-01-01", nil, nil, RelayPolicy{}, 7, "admin")
	if err != nil || len(pending) != 0 {
		t.Fatalf("set key = pending %v, %v; want delivered", pending, err)
	}
	if len(env.home.setKeys) != 1 || !strings.Contains(env.home.setKeys[0],
		`key="SECRET2"`) || !strings.Contains(env.home.setKeys[0],
		`base="https://res-2.openai.azure.com" other="2025-01-01"`) {
		t.Fatalf("the site was asked %v; want the bare key with the address and version its line carried", env.home.setKeys)
	}
	var row models.Channel
	if err := env.db.First(&row, "id = ?", res.Channels[0].ID).Error; err != nil {
		t.Fatal(err)
	}
	// 落库的 spec 只有一份地址：base_url 在 JSON 里是 ChannelInput 的那一列
	// （Extra.BaseURL 被同名列遮住，只在本次请求的内存里随密钥带上、进了上面的
	// 推送）——读回来认 sp.BaseURL。
	sp := ParseSpec(row.Spec)
	if sp.BaseURL != "https://res-2.openai.azure.com" || sp.Extra.Other != "2025-01-01" {
		t.Fatalf("recorded address/version = %q / %q, want the new key's", sp.BaseURL, sp.Extra.Other)
	}
	if sp.Key != "" {
		t.Fatalf("the spec holds the key %q: keys never land in the database (方案 B)", sp.Key)
	}

	if _, err := (Service{}).SetKey(ctx, admin, res.Channels[0].ID, "SECRET3", nil, nil, RelayPolicy{}, 7, "admin"); !isStatus(err, http.StatusBadRequest) {
		t.Fatalf("a key that is not three segments = %v, want 400", err)
	}
	if len(env.home.setKeys) != 1 {
		t.Fatalf("the site was asked %d times, want once: a malformed key must be refused before any pool is called", len(env.home.setKeys))
	}
}
