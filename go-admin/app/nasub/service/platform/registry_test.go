// 拓展性演练（多平台骨架的验收用例）：一个全新平台只需两步就能接入——
// 实现 SiteAPI + 注册描述符；service 面零改动。本用例模拟「新平台」的
// 最小接入路径：注册 → 查描述符 → 投影凭据 → Build → 当作 SiteAPI 用。
package platform

import (
	"context"
	"testing"
)

// fakePlatformClient 是一个「全新平台」的最小 adapter：只实现接口要求，
// 不依赖 newapi 包——证明扩展点与 newapi 解耦。
type fakePlatformClient struct {
	token     string
}

func (f *fakePlatformClient) Ping(ctx context.Context) error       { return nil }
func (f *fakePlatformClient) PingAuth(ctx context.Context) error   { return nil }

func (f *fakePlatformClient) SetProxy(raw string) error { return nil }

func (f *fakePlatformClient) SessionJSON() (string, bool) { return "", false }

func (f *fakePlatformClient) SetSessionStore(s SessionStore) {}

func (f *fakePlatformClient) Groups(ctx context.Context) ([]string, error) {
	return []string{"default"}, nil
}

func (f *fakePlatformClient) UserModels(ctx context.Context) ([]string, error) {
	return []string{"m"}, nil
}

func (f *fakePlatformClient) StreamProbe(ctx context.Context, modules []string, emit func(ProbeResult)) *ProbeReport {
	rows := []ProbeResult{
		{Key: "status", Group: ProbeGroupStatus, OK: true, Detail: "fake ok"},
	}
	for _, r := range rows {
		emit(r)
	}
	return &ProbeReport{Rows: rows, Groups: Verdicts([]string{ProbeGroupStatus}, rows)}
}

// —— 接口其余方法：本演练不关注，给空实现占位（编译器盯方法集完整性）。——

func (f *fakePlatformClient) CreateChannel(ctx context.Context, req CreateRequest) ([]int, error) {
	return nil, nil
}
func (f *fakePlatformClient) FindChannelByName(ctx context.Context, name string) (int, bool, error) {
	return 0, false, nil
}
func (f *fakePlatformClient) UpdateChannel(ctx context.Context, id int, name, models string, priority *int) error {
	return nil
}
func (f *fakePlatformClient) SetKey(ctx context.Context, id int, key, name, models, tag string) error {
	return nil
}
func (f *fakePlatformClient) SetStatus(ctx context.Context, id, status int) (bool, error) {
	return true, nil
}
func (f *fakePlatformClient) DeleteChannel(ctx context.Context, id int) error { return nil }
func (f *fakePlatformClient) Channel(ctx context.Context, id int) (ListedChannelRow, error) {
	return ListedChannelRow{}, nil
}
func (f *fakePlatformClient) ChannelPage(ctx context.Context, page, pageSize int) ([]ListedChannelRow, int64, error) {
	return nil, 0, nil
}
func (f *fakePlatformClient) TestChannel(ctx context.Context, id int, opts TestOptions) (bool, string, float64, error) {
	return true, "", 0, nil
}
func (f *fakePlatformClient) StreamLogs(ctx context.Context, start, end int64, fn func(LogRow) error) (ExportStat, error) {
	return ExportStat{}, nil
}
func (f *fakePlatformClient) LogPage(ctx context.Context, q LogQuery) ([]LogRow, int64, error) {
	return nil, 0, nil
}
func (f *fakePlatformClient) LogStat(ctx context.Context, channelID int, q LogQuery) (LogStat, error) {
	return LogStat{}, nil
}
func (f *fakePlatformClient) SiteStat(ctx context.Context, q LogQuery) (LogStat, error) {
	return LogStat{}, nil
}
func (f *fakePlatformClient) QuotaData(ctx context.Context, start, end int64) ([]QuotaDataRow, error) {
	return nil, nil
}
func (f *fakePlatformClient) SiteStatus(ctx context.Context) (float64, string, error) {
	return 1, "fake", nil
}
func (f *fakePlatformClient) ProbeSkeleton(modules []string) *ProbeReport { return &ProbeReport{} }

// 编译期断言：fake 平台 adapter 满足 SiteAPI。
var _ SiteAPI = (*fakePlatformClient)(nil)

func TestNewPlatformJoinsViaDescriptorOnly(t *testing.T) {
	// 1) 注册描述符（新平台接入的全部服务端动作）
	Register(PlatformDescriptor{
		Key: "fake_platform",
		Slots: []CredentialSlot{
			{Key: "token", Required: true, Secret: true},
		},
		Capabilities: []string{ProbeGroupStatus},
		Build: func(baseURL string, creds map[string]string, hooks PlatformHooks) (SiteAPI, error) {
			return &fakePlatformClient{token: creds["token"]}, nil
		},
	})
	// 2) 查描述符
	desc, ok := Descriptor("fake_platform")
	if !ok {
		t.Fatal("descriptor not found")
	}
	// 3) Build 出 SiteAPI（凭据槽投影）
	api, err := desc.Build("https://fake", map[string]string{"token": "sk-fake"}, PlatformHooks{})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	// 4) 当作 SiteAPI 用：探针跑通且裁决正确
	rep := api.StreamProbe(context.Background(), nil, func(ProbeResult) {})
	if len(rep.Rows) != 1 || !rep.Rows[0].OK {
		t.Fatalf("probe rows = %+v", rep.Rows)
	}
	if len(rep.Groups) != 1 || rep.Groups[0].Verdict != "pass" {
		t.Fatalf("verdicts = %+v", rep.Groups)
	}
	// 5) 未注册平台显式拒绝
	if _, ok := Descriptor("no_such_platform"); ok {
		t.Fatal("unregistered platform should not resolve")
	}
}
