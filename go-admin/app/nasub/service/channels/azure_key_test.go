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

// Azure 的三段式上号密钥（资源段|密钥|API版本）：解析器逐写法钉死——资源名
// /完整地址/地区三种第一段、聚合多行的一致性约束、坏行报错点名行号。端到
// 端那一条钉「解析结果真的进了渠道」：推给站点的 ChannelInput 带的是解析
// 出的地址/版本/纯密钥（模板基线不参与、请求 extra 的旧入口被覆盖）。

func TestParseAzureKey(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		raw       string
		wantKey   string
		wantBase  string
		wantVer   string
		wantError string
	}{
		{name: "资源名 → openai.azure.com", raw: "citoai-xxx|abcd1234|2025-04-01-preview",
			wantKey: "abcd1234", wantBase: "https://citoai-xxx.openai.azure.com", wantVer: "2025-04-01-preview"},
		{name: "完整地址（带协议）→ 按粘的调用", raw: "https://citoai-xxx.services.ai.azure.com|abcd1234|2025-04-01-preview",
			wantKey: "abcd1234", wantBase: "https://citoai-xxx.services.ai.azure.com", wantVer: "2025-04-01-preview"},
		{name: "完整地址尾部斜杠剥掉", raw: "https://citoai-xxx.openai.azure.com/|abcd|v",
			wantKey: "abcd", wantBase: "https://citoai-xxx.openai.azure.com", wantVer: "v"},
		{name: "cognitiveservices.azure.com 同样照收", raw: "https://x.cognitiveservices.azure.com|abcd|v",
			wantKey: "abcd", wantBase: "https://x.cognitiveservices.azure.com", wantVer: "v"},
		{name: "省协议的主机名补 https", raw: "docs-x.openai.azure.com|abcd|v",
			wantKey: "abcd", wantBase: "https://docs-x.openai.azure.com", wantVer: "v"},
		{name: "地区 → api.cognitive.microsoft.com", raw: "eastus|abcd|v",
			wantKey: "abcd", wantBase: "https://eastus.api.cognitive.microsoft.com", wantVer: "v"},
		{name: "地区大小写不敏感", raw: "EastUS2|abcd|v",
			wantKey: "abcd", wantBase: "https://eastus2.api.cognitive.microsoft.com", wantVer: "v"},
		{name: "非地区的裸词按资源名", raw: "myres|abcd|v",
			wantKey: "abcd", wantBase: "https://myres.openai.azure.com", wantVer: "v"},
		// SSRF 收口（原"照收 localhost"口径已废）：供应商粘的资源段只许落
		// 在 Azure 官方域，内网/回环地址在 upstreamURL 处拒绝——本用例钉住
		// 这条红线不再回潮。
		{name: "内网地址 → 报错（SSRF 红线）", raw: "http://localhost|abcd|v",
			wantError: "内网地址不可用"},
		{name: "非官方域 → 报错", raw: "https://res.evil.example|abcd|v",
			wantError: "不在 Azure 官方域内"},
		{name: "只给两段 → 报错点名", raw: "citoai-xxx|abcd", wantError: "资源|密钥|API版本"},
		{name: "四段 → 报错点名", raw: "a|b|c|d", wantError: "资源|密钥|API版本"},
		{name: "资源段为空 → 报错", raw: "|abcd|v", wantError: "不能为空"},
		{name: "密钥段为空 → 报错", raw: "citoai-xxx||v", wantError: "不能为空"},
		{name: "版本为空 → 报错", raw: "citoai-xxx|abcd|", wantError: "不能为空"},
		{name: "非 http(s) 协议 → 报错", raw: "ftp://x.example|abcd|v", wantError: "http(s)"},
		{name: "聚合多行一致 → 纯密钥按行拼回", raw: "citoai-xxx|k1|v1\ncitoai-xxx|k2|v1",
			wantKey: "k1\nk2", wantBase: "https://citoai-xxx.openai.azure.com", wantVer: "v1"},
		{name: "聚合多行地址不一致 → 报错", raw: "citoai-xxx|k1|v1\nother-res|k2|v1", wantError: "必须一致"},
		{name: "聚合多行版本不一致 → 报错", raw: "citoai-xxx|k1|v1\ncitoai-xxx|k2|v2", wantError: "必须一致"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			key, base, ver, err := parseAzureKey(tc.raw, nil)
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) {
					t.Fatalf("parseAzureKey(%q) err = %v, want contains %q", tc.raw, err, tc.wantError)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseAzureKey(%q): %v", tc.raw, err)
			}
			if key != tc.wantKey || base != tc.wantBase || ver != tc.wantVer {
				t.Fatalf("parseAzureKey(%q) = (%q, %q, %q), want (%q, %q, %q)",
					tc.raw, key, base, ver, tc.wantKey, tc.wantBase, tc.wantVer)
			}
		})
	}
}

// azureCaptureAPI 记下每次推送的完整 ChannelInput：钉的是地址/版本/纯密钥
// 真的按解析结果进了渠道。
type azureCaptureAPI struct {
	newapi.PoolAPI
	pushed []newapi.ChannelInput
	next   int
}

func (a *azureCaptureAPI) CreateChannel(_ context.Context, req newapi.CreateRequest) ([]int, error) {
	a.pushed = append(a.pushed, req.Channel)
	a.next++
	return []int{a.next}, nil
}

func (a *azureCaptureAPI) RecentChannels(context.Context, int) ([]newapi.ListedChannel, int, error) {
	return nil, 0, errors.New("reading the fresh list back is not part of this test")
}

func (a *azureCaptureAPI) Channel(context.Context, int) (newapi.Channel, error) {
	return newapi.Channel{}, errors.New("reading the fresh channel back is not part of this test")
}

var azureE2EDBRun atomic.Int64

func TestCreateAzureKeyShapesChannel(t *testing.T) {
	api := &azureCaptureAPI{}
	previous := runtime.SwapPools(connection.Fixed(
		&connection.Pool{ID: 901, Name: "home", QuotaPerUnit: 500000, AcceptNew: true, API: api},
	))
	t.Cleanup(func() { runtime.SwapPools(previous) })

	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), azureE2EDBRun.Add(1))), &gorm.Config{})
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
	group := models.ChannelGroup{Name: "g-azure", ChannelType: typeAzure, SettleRate: 1, Enabled: true}
	if err := db.Create(&group).Error; err != nil {
		t.Fatalf("seed the group: %v", err)
	}
	// 模板不带 base_url 与版本基线（新口径：两者都随密钥）；extra 里故意留
	// 旧入口的值，钉「密钥权威、旧值被覆盖」。
	tpl := models.Template{Name: "az", GroupIds: fmt.Sprint(group.Id), ChannelType: typeAzure,
		Models: "gpt-4o", GroupName: "default", PoolId: 901, Enabled: true,
		Extra: &models.TemplateExtra{Other: "2023-05-15"}}
	if err := db.Create(&tpl).Error; err != nil {
		t.Fatalf("seed template: %v", err)
	}

	res, err := Create(context.Background(), db, 7, false, CreateRequest{
		Label: "az-key", Type: typeAzure, GroupID: group.Id, Models: "gpt-4o", Mode: "single",
		Key: "citoai-xxx|abcd1234|2025-04-01-preview",
		Extra: []byte(`{"base_url":"https://evil.example","other":"2023-05-15"}`),
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if len(api.pushed) != 1 {
		t.Fatalf("%d channels pushed, want 1", len(api.pushed))
	}
	ch := api.pushed[0]
	// 资源段解析成地址、版本随密钥、推送的是纯密钥——旧入口的 base_url 被覆盖。
	if ch.BaseURL != "https://citoai-xxx.openai.azure.com" {
		t.Errorf("pushed BaseURL = %q, want the key's resolved endpoint", ch.BaseURL)
	}
	if ch.Extra.Other != "2025-04-01-preview" {
		t.Errorf("pushed extra.other = %q, want the key's version (template/请求旧值被覆盖)", ch.Extra.Other)
	}
	if ch.Key != "abcd1234" {
		t.Errorf("pushed key = %q, want the bare middle segment", ch.Key)
	}
	// 落库的 spec 与推送同形状：改密/改配置从这里出发。
	if len(res.Channels) != 1 {
		t.Fatalf("%d channel rows, want 1", len(res.Channels))
	}
	var row models.Channel
	if err := db.First(&row, "id = ?", res.Channels[0].ID).Error; err != nil {
		t.Fatalf("read the channel: %v", err)
	}
	sp := ParseSpec(row.Spec)
	if sp.BaseURL != "https://citoai-xxx.openai.azure.com" || sp.Extra.Other != "2025-04-01-preview" {
		t.Errorf("spec base/other = %q/%q, want the key-derived pair", sp.BaseURL, sp.Extra.Other)
	}
	// 密钥本身不落库（方案 B）：spec 只有形状，key 只随推送飞行（上面已钉）。
}

func TestCreateAzureKeyBadFormatRejected(t *testing.T) {
	api := &azureCaptureAPI{}
	previous := runtime.SwapPools(connection.Fixed(
		&connection.Pool{ID: 901, Name: "home", QuotaPerUnit: 500000, AcceptNew: true, API: api},
	))
	t.Cleanup(func() { runtime.SwapPools(previous) })

	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), azureE2EDBRun.Add(1))), &gorm.Config{})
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
	group := models.ChannelGroup{Name: "g-azure-bad", ChannelType: typeAzure, SettleRate: 1, Enabled: true}
	if err := db.Create(&group).Error; err != nil {
		t.Fatalf("seed the group: %v", err)
	}
	tpl := models.Template{Name: "az-bad", GroupIds: fmt.Sprint(group.Id), ChannelType: typeAzure,
		Models: "gpt-4o", GroupName: "default", PoolId: 901, Enabled: true}
	if err := db.Create(&tpl).Error; err != nil {
		t.Fatalf("seed template: %v", err)
	}
	// 两段式（旧写法）在定型前就被拒：一个渠道都不建、一个站点都不碰。
	_, err = Create(context.Background(), db, 7, false, CreateRequest{
		Label: "az-bad", Type: typeAzure, GroupID: group.Id, Models: "gpt-4o", Mode: "single",
		Key: "citoai-xxx|abcd1234",
	})
	if err == nil || !strings.Contains(err.Error(), "资源|密钥|API版本") {
		t.Fatalf("create with a two-segment key = %v, want the format error", err)
	}
	if len(api.pushed) != 0 {
		t.Errorf("%d channels pushed, want 0", len(api.pushed))
	}
}
