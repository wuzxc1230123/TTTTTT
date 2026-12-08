package channels

import (
	"context"
	"encoding/json"
	"testing"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/newapi"
)

func (e *submissionEnv) readSpec(t *testing.T, channelID int) Spec {
	t.Helper()
	var row models.Channel
	if err := e.db.First(&row, channelID).Error; err != nil {
		t.Fatalf("read channel: %v", err)
	}
	return ParseSpec(row.Spec)
}

// extraJSON 按值比较附加配置（Extra 带指针字段，结构体不能直接 ==）。
func extraJSON(t *testing.T, extra newapi.Extra) string {
	t.Helper()
	b, err := json.Marshal(extra)
	if err != nil {
		t.Fatalf("marshal extra: %v", err)
	}
	return string(b)
}

// 上号与修改对「运营侧基线字段」同一口径：供应商的请求带不了状态码映射 /
// header 覆盖 / 参数覆盖 / 自动禁用 / 标签——只认模板，模板没配就是没有；
// 管理员的请求照旧逐字段覆盖模板。动态字段（组织 / 模型映射 / settings）
// 供应商照常可填。标签列另有系统盖章：上号把批次名称盖进 tag（供应商与
// 管理员同盖，提交者带不进自己的标签），故两边的 Extra.Tag 都是回执里的
// 批次名称。
func TestSupplierOnboardingKeepsOperatorBaseline(t *testing.T) {
	one := 1
	env := seedSubmission(t, false, models.Template{Name: "A", ChannelType: 1, BaseUrl: "https://a.example", Models: "a,b",
		Extra: &models.TemplateExtra{StatusCodeMapping: `{"429":200}`, HeaderOverride: `{"X-Tpl":"baseline"}`,
			AutoBan: &one, Tag: "tpl-tag", ModelMapping: `{"a":"a-up"}`}})
	env.makeSupplier(t, models.LevelSupplier)
	ctx := context.Background()
	submit := CreateRequest{Label: "batch", Type: 1, GroupID: env.group.Id, Models: "a,b", Mode: "single", Key: "sk-first",
		Extra: json.RawMessage(`{"status_code_mapping":"{\"500\":200}","header_override":"{\"X-Req\":\"supplier\"}",` +
			`"param_override":"{\"x\":1}","auto_ban":0,"tag":"supplier-tag","openai_organization":"org-x"}`)}

	res, err := Create(ctx, env.db, 8, false, submit)
	if err != nil {
		t.Fatalf("supplier create: %v", err)
	}
	got := env.readSpec(t, res.Channels[0].ID).Extra
	want := newapi.Extra{StatusCodeMapping: `{"429":200}`, HeaderOverride: `{"X-Tpl":"baseline"}`,
		AutoBan: &one, Tag: res.Label, ModelMapping: `{"a":"a-up"}`, OpenAIOrganization: "org-x"}
	if extraJSON(t, got) != extraJSON(t, want) {
		t.Fatalf("supplier submission froze extra = %s; want the template baseline with the batch tag %s", extraJSON(t, got), extraJSON(t, want))
	}
	if pushed := env.home.pushed[0].Channel.Extra; extraJSON(t, pushed) != extraJSON(t, want) {
		t.Fatalf("the site was asked for extra = %s; want %s", extraJSON(t, pushed), extraJSON(t, want))
	}

	// 管理员：请求逐字段覆盖模板，没带的由模板补；标签列仍是批次名称
	res, err = Create(ctx, env.db, 7, false, submit)
	if err != nil {
		t.Fatalf("admin create: %v", err)
	}
	got = env.readSpec(t, res.Channels[0].ID).Extra
	zero := 0
	want = newapi.Extra{StatusCodeMapping: `{"500":200}`, HeaderOverride: `{"X-Req":"supplier"}`, ParamOverride: `{"x":1}`,
		AutoBan: &zero, Tag: res.Label, ModelMapping: `{"a":"a-up"}`, OpenAIOrganization: "org-x"}
	if extraJSON(t, got) != extraJSON(t, want) {
		t.Fatalf("admin submission froze extra = %s; want the request over the template with the batch tag %s", extraJSON(t, got), extraJSON(t, want))
	}
}

// 模板没配基线时，供应商请求里的运营侧字段直接丢弃，而不是「模板没有所以
// 请求补上」；标签列照旧盖批次名称。
func TestSupplierOnboardingDropsOperatorFieldsWithoutBaseline(t *testing.T) {
	env := seedSubmission(t, false, models.Template{Name: "A", ChannelType: 1, BaseUrl: "https://a.example", Models: "a,b"})
	env.makeSupplier(t, models.LevelSupplier)
	res, err := Create(context.Background(), env.db, 8, false, CreateRequest{Label: "batch", Type: 1,
		GroupID: env.group.Id, Models: "a,b", Mode: "single", Key: "sk-first",
		Extra: json.RawMessage(`{"header_override":"{\"Authorization\":\"Bearer x\"}","auto_ban":0,"settings":"{\"vertex_key_type\":\"api_key\"}"}`)})
	if err != nil {
		t.Fatalf("supplier create: %v", err)
	}
	got := env.readSpec(t, res.Channels[0].ID).Extra
	want := newapi.Extra{Settings: `{"vertex_key_type":"api_key"}`, Tag: res.Label}
	if extraJSON(t, got) != extraJSON(t, want) {
		t.Fatalf("extra froze = %s; want the dynamic field plus the batch tag %s", extraJSON(t, got), extraJSON(t, want))
	}
}
