package channels

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
)

// AWS 的 Claude 代理 (api.aws) 形态密钥「密钥,BaseURL」：解析器钉死——逗号或
// 空格分隔、BaseURL 白名单三个 AWS 官方地址（region 任意非空、scheme 可省）、
// 聚合多行同 Base URL；端到端钉「解析结果真的进了渠道」：推给站点的
// ChannelInput 带白名单内的 Base URL 与纯密钥（模板地址被覆盖），坏行整批
// 拒绝零推送。

func TestParseAwsClaudeProxyKey(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		raw      string
		wantKey  string
		wantBase string
		wantErr  string
	}{
		{name: "逗号分隔", raw: "sk-ant-xxx,https://bedrock-mantle.us-east-1.api.aws",
			wantKey: "sk-ant-xxx", wantBase: "https://bedrock-mantle.us-east-1.api.aws"},
		{name: "空格分隔", raw: "sk-ant-xxx https://bedrock-mantle.ap-southeast-1.api.aws",
			wantKey: "sk-ant-xxx", wantBase: "https://bedrock-mantle.ap-southeast-1.api.aws"},
		{name: "省 scheme 补 https", raw: "sk-ant-xxx,bedrock-runtime.us-east-1.amazonaws.com",
			wantKey: "sk-ant-xxx", wantBase: "bedrock-runtime.us-east-1.amazonaws.com"},
		{name: "尾部斜杠剥掉", raw: "sk-ant-xxx,https://aws-external-anthropic.eu-west-1.api.aws/",
			wantKey: "sk-ant-xxx", wantBase: "https://aws-external-anthropic.eu-west-1.api.aws"},
		{name: "单段只有密钥 → 报错点名", raw: "sk-ant-xxx", wantErr: "密钥,BaseURL"},
		{name: "三段 → 报错点名", raw: "a,b,c", wantErr: "密钥,BaseURL"},
		{name: "BaseURL 白名单外 → 报错", raw: "sk-ant-xxx,https://evil.example", wantErr: "不在白名单"},
		{name: "host 形似但后缀不符 → 报错", raw: "sk-ant-xxx,https://bedrock-mantle.evil.api.aws.com", wantErr: "不在白名单"},
		{name: "region 缺失 → 报错", raw: "sk-ant-xxx,https://bedrock-mantle.api.aws", wantErr: "不在白名单"},
		{name: "聚合多行同 Base URL → 纯密钥按行拼回", raw: "sk-ant-a,https://bedrock-mantle.us-east-1.api.aws\nsk-ant-b,https://bedrock-mantle.us-east-1.api.aws",
			wantKey: "sk-ant-a\nsk-ant-b", wantBase: "https://bedrock-mantle.us-east-1.api.aws"},
		{name: "聚合多行 Base URL 不一致 → 报错", raw: "sk-ant-a,https://bedrock-mantle.us-east-1.api.aws\nsk-ant-b,https://bedrock-runtime.us-east-1.amazonaws.com", wantErr: "必须一致"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			key, base, err := parseAwsClaudeProxyKey(tc.raw, nil)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("parseAwsClaudeProxyKey(%q) err = %v, want contains %q", tc.raw, err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseAwsClaudeProxyKey(%q): %v", tc.raw, err)
			}
			if key != tc.wantKey || base != tc.wantBase {
				t.Fatalf("parseAwsClaudeProxyKey(%q) = (%q, %q), want (%q, %q)", tc.raw, key, base, tc.wantKey, tc.wantBase)
			}
		})
	}
}

// awsCaptureAPI 记下每次推送的完整 ChannelInput：钉地址与纯密钥真的进了渠道。
type awsCaptureAPI struct {
	newapi.PoolAPI
	pushed []newapi.ChannelInput
	next   int
}

func (a *awsCaptureAPI) CreateChannel(_ context.Context, req newapi.CreateRequest) ([]int, error) {
	a.pushed = append(a.pushed, req.Channel)
	a.next++
	return []int{a.next}, nil
}

func (a *awsCaptureAPI) RecentChannels(context.Context, int) ([]newapi.ListedChannel, int, error) {
	return nil, 0, errors.New("reading the fresh list back is not part of this test")
}

func (a *awsCaptureAPI) Channel(context.Context, int) (newapi.Channel, error) {
	return newapi.Channel{}, errors.New("reading the fresh channel back is not part of this test")
}

var awsE2EDBRun atomic.Int64

// seedAws 摆一个 AWS 分组 + 启用模板 + 站点 + 调用者（与 Azure 端到端同款夹具）。
func seedAws(t *testing.T) (*gorm.DB, *awsCaptureAPI, models.ChannelGroup) {
	t.Helper()
	api := &awsCaptureAPI{}
	previous := runtime.SwapPools(connection.Fixed(
		&connection.Pool{ID: 901, Name: "home", QuotaPerUnit: 500000, AcceptNew: true, API: api},
	))
	t.Cleanup(func() { runtime.SwapPools(previous) })

	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), awsE2EDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	for _, m := range []any{&models.Supply{}, &models.Channel{}, &models.ChannelPlacement{}, &models.Template{},
		&models.ChannelGroup{}, &models.Pool{}, &models.ProxyPoolItem{}, &models.PortalProfile{}, &models.TypeModels{}} {
		if err := db.AutoMigrate(m); err != nil {
			t.Fatalf("migrate %T: %v", m, err)
		}
	}
	if err := db.Exec(`CREATE TABLE sys_user (user_id INTEGER PRIMARY KEY, create_by BIGINT)`).Error; err != nil {
		t.Fatalf("create sys_user: %v", err)
	}
	if err := db.Exec(`INSERT INTO sys_user (user_id, create_by) VALUES (7, 0)`).Error; err != nil {
		t.Fatalf("seed the caller: %v", err)
	}
	p := models.Pool{Id: 901, Name: "home", BaseUrl: "https://home.example", AcceptNew: true}
	if err := db.Create(&p).Error; err != nil {
		t.Fatalf("seed pool: %v", err)
	}
	group := models.ChannelGroup{Name: "g-aws", ChannelType: typeAWS, SettleRate: 1, Enabled: true}
	if err := db.Create(&group).Error; err != nil {
		t.Fatalf("seed the group: %v", err)
	}
	tpl := models.Template{Name: "aws", GroupIds: fmt.Sprint(group.Id), ChannelType: typeAWS,
		Models: "claude-3-7-sonnet", GroupName: "default", PoolId: 901, Enabled: true,
		BaseUrl: "https://template.example"}
	if err := db.Create(&tpl).Error; err != nil {
		t.Fatalf("seed template: %v", err)
	}
	return db, api, group
}

func TestCreateAwsClaudeProxyShapesChannel(t *testing.T) {
	db, api, group := seedAws(t)
	// claude_proxy 形态：渠道级 Base URL 随密钥行（模板地址 https://template.example 被覆盖）
	res, err := Create(context.Background(), db, 7, false, CreateRequest{
		Label: "aws-cp", Type: typeAWS, GroupID: group.Id, Models: "claude-3-7-sonnet", Mode: "single",
		Key:     "sk-ant-xxx,https://bedrock-mantle.us-east-1.api.aws",
		KeyMode: "claude_proxy",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if len(api.pushed) != 1 {
		t.Fatalf("%d channels pushed, want 1", len(api.pushed))
	}
	ch := api.pushed[0]
	if ch.BaseURL != "https://bedrock-mantle.us-east-1.api.aws" {
		t.Errorf("pushed BaseURL = %q, want the key's whitelisted Base URL (模板地址被覆盖)", ch.BaseURL)
	}
	if ch.Key != "sk-ant-xxx" {
		t.Errorf("pushed key = %q, want the bare key segment", ch.Key)
	}
	if len(res.Channels) != 1 {
		t.Fatalf("%d channel rows, want 1", len(res.Channels))
	}
	var row models.Channel
	if err := db.First(&row, "id = ?", res.Channels[0].ID).Error; err != nil {
		t.Fatalf("read the channel: %v", err)
	}
	if sp := ParseSpec(row.Spec); sp.BaseURL != "https://bedrock-mantle.us-east-1.api.aws" {
		t.Errorf("spec base = %q, want the key-resolved Base URL", sp.BaseURL)
	}
}

func TestCreateAwsBedrockKeyUntouched(t *testing.T) {
	db, api, group := seedAws(t)
	// bedrock 形态（key_mode=bedrock）：AK/SK 两段原样上送，地址走模板口径
	res, err := Create(context.Background(), db, 7, false, CreateRequest{
		Label: "aws-br", Type: typeAWS, GroupID: group.Id, Models: "claude-3-7-sonnet", Mode: "single",
		Key: "AKIA123|secret", KeyMode: "bedrock",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if len(api.pushed) != 1 {
		t.Fatalf("%d channels pushed, want 1", len(api.pushed))
	}
	ch := api.pushed[0]
	if ch.Key != "AKIA123|secret" {
		t.Errorf("pushed key = %q, want as pasted (系统探测)", ch.Key)
	}
	if ch.BaseURL != "https://template.example" {
		t.Errorf("pushed BaseURL = %q, want the template's (bedrock 地址随模板下发)", ch.BaseURL)
	}
	if len(res.Channels) != 1 {
		t.Fatalf("%d channel rows, want 1", len(res.Channels))
	}
}

func TestCreateAwsClaudeProxyBadFormatRejected(t *testing.T) {
	db, api, group := seedAws(t)
	// 白名单外的 Base URL：定型前就被拒——一个渠道都不建、一个站点都不碰
	_, err := Create(context.Background(), db, 7, false, CreateRequest{
		Label: "aws-bad", Type: typeAWS, GroupID: group.Id, Models: "claude-3-7-sonnet", Mode: "single",
		Key: "sk-ant-xxx,https://evil.example", KeyMode: "claude_proxy",
	})
	if err == nil || !strings.Contains(err.Error(), "不在白名单") {
		t.Fatalf("create with an off-whitelist Base URL = %v, want the whitelist error", err)
	}
	if len(api.pushed) != 0 {
		t.Errorf("%d channels pushed, want 0", len(api.pushed))
	}
	// key_mode 非法值也拦
	_, err = Create(context.Background(), db, 7, false, CreateRequest{
		Label: "aws-bad2", Type: typeAWS, GroupID: group.Id, Models: "claude-3-7-sonnet", Mode: "single",
		Key: "AKIA123|secret", KeyMode: "wat",
	})
	if err == nil || !strings.Contains(err.Error(), "bedrock 或 claude_proxy") {
		t.Fatalf("create with an unknown key_mode = %v, want the enum error", err)
	}
	// 非 AWS 类型携带 key_mode 也拦
	_, err = Create(context.Background(), db, 7, false, CreateRequest{
		Label: "aws-bad3", Type: 1, GroupID: group.Id, Models: "gpt-4o", Mode: "single",
		Key: "sk-x", KeyMode: "claude_proxy",
	})
	if err == nil || !strings.Contains(err.Error(), "仅 AWS") {
		t.Fatalf("create with key_mode on a non-AWS type = %v, want the AWS-only error", err)
	}
}
