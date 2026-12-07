package channels

import (
	"context"
	"strings"
	"testing"

	"go-admin/app/nasub/models"
)

const (
	poolProxyWithAuth     = "http://pooluser:S3cret-Pool-Password@proxy.example:8080"
	poolProxyMasked       = "http://proxy.example:8080"
	supplierProxyWithAuth = "socks5://me:pw@mine.example:1080"
)

func (e *submissionEnv) readSetting(t *testing.T, channelID int) string {
	t.Helper()
	var row models.Channel
	if err := e.db.First(&row, channelID).Error; err != nil {
		t.Fatalf("read channel: %v", err)
	}
	return ParseSpec(row.Spec).Extra.Setting
}

func settingProxy(t *testing.T, raw string) string {
	t.Helper()
	return parseSettingPublic(raw).Proxy
}

// 代理池的凭据是平台共享基础设施的钥匙，不随渠道视图下发给供应商：
//   - 提交留空代理 → 平台从池里分配，URL 连凭据冻进渠道 setting（站点要用）；
//   - 供应商读列表/详情拿到的是去掉凭据的地址，管理员照旧看全量；
//   - 编辑表单把掩码地址原样提交回来 = 没改：渠道的出口不被抹掉凭据；
//   - 换成别的地址、清空，照常生效；供应商自己填的带凭据代理不在遮蔽之列。
func TestPoolProxyCredentialsStayServerSide(t *testing.T) {
	env := seedSubmission(t, true, models.Template{Name: "A", ChannelType: 1, BaseUrl: "https://a.example", Models: "a,b"})
	env.makeSupplier(t, models.LevelSupplier)
	ctx := context.Background()
	res, err := Create(ctx, env.db, 8, false, CreateRequest{Label: "batch", Type: 1, GroupID: env.group.Id,
		Models: "a,b", Mode: "single", Key: "sk-first"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	id := res.Channels[0].ID
	supplier := Caller{UserID: 8, Supplier: true}
	admin := Caller{UserID: 7, AllData: true}

	if got := settingProxy(t, env.readSetting(t, id)); got != poolProxyWithAuth {
		t.Fatalf("the channel froze setting.proxy = %q; want the pool proxy with its credentials", got)
	}
	got, err := (Service{}).Get(ctx, supplier, id)
	if err != nil || got.EditSetting == nil {
		t.Fatalf("get as supplier: %+v, %v", got.EditSetting, err)
	}
	if got.EditSetting.Proxy != poolProxyMasked {
		t.Fatalf("supplier sees edit_setting.proxy = %q; want %q (no credentials)", got.EditSetting.Proxy, poolProxyMasked)
	}
	adm, err := (Service{}).Get(ctx, admin, id)
	if err != nil || adm.EditSetting == nil || adm.EditSetting.Proxy != poolProxyWithAuth {
		t.Fatalf("admin sees %+v, %v; want the full address", adm.EditSetting, err)
	}
	items, _, _, _, err := (Service{}).List(ctx, supplier, ListQuery{})
	if err != nil || len(items) != 1 || items[0].EditSetting == nil || items[0].EditSetting.Proxy != poolProxyMasked {
		t.Fatalf("supplier list = %d rows, %v; want the one channel with the masked proxy", len(items), err)
	}

	// 编辑往返：掩码地址原样提交 = 没改
	masked := poolProxyMasked
	if _, err := (Service{}).SetKey(ctx, supplier, id, "sk-NEW", nil, nil, RelayPolicy{Proxy: &masked}, 8, "gys"); err != nil {
		t.Fatalf("edit with the masked proxy: %v", err)
	}
	if got := settingProxy(t, env.readSetting(t, id)); got != poolProxyWithAuth {
		t.Fatalf("after the round trip setting.proxy = %q; want the credentials kept", got)
	}
	if len(env.home.setKeys) != 1 || !strings.Contains(env.home.setKeys[0], poolProxyWithAuth) {
		t.Fatalf("the site was asked for %v; want the edit pushed with the real proxy", env.home.setKeys)
	}

	// 换成供应商自己的代理
	other := supplierProxyWithAuth
	if _, err := (Service{}).SetKey(ctx, supplier, id, "", nil, nil, RelayPolicy{Proxy: &other}, 8, "gys"); err != nil {
		t.Fatalf("replace the proxy: %v", err)
	}
	if got := settingProxy(t, env.readSetting(t, id)); got != supplierProxyWithAuth {
		t.Fatalf("after replacing setting.proxy = %q; want the supplier's own", got)
	}
	got, err = (Service{}).Get(ctx, supplier, id)
	if err != nil || got.EditSetting == nil || got.EditSetting.Proxy != supplierProxyWithAuth {
		t.Fatalf("supplier's own proxy = %+v, %v; want it echoed in full (it is theirs)", got.EditSetting, err)
	}

	// 清空
	empty := ""
	if _, err := (Service{}).SetKey(ctx, supplier, id, "", nil, nil, RelayPolicy{Proxy: &empty}, 8, "gys"); err != nil {
		t.Fatalf("clear the proxy: %v", err)
	}
	if got := settingProxy(t, env.readSetting(t, id)); got != "" {
		t.Fatalf("after clearing setting.proxy = %q; want none", got)
	}
}

// 供应商自填的中转代理与池代理同一把尺：出口代理由站点去拨，内网/回环
// 地址会让站点变成对方手里的内网端口探针——上号与修改两条入口都拒收。
func TestRelayProxyRefusesPrivateAddresses(t *testing.T) {
	for _, bad := range []string{
		"socks5://127.0.0.1:1080", "http://10.0.0.5:8080", "http://192.168.1.2:3128",
		"http://169.254.169.254:80", "http://localhost:8080", "http://LOCALHOST:8080",
		"http://[::1]:8080", "socks5h://0.0.0.0:1080", "http://172.16.0.1:3128",
	} {
		if err := validRelayProxy(bad); err == nil {
			t.Errorf("validRelayProxy(%q) accepted a private/loopback address", bad)
		}
	}
	for _, ok := range []string{
		"socks5://user:pass@proxy.example.com:1080", "http://8.8.8.8:3128", "https://proxy.example.com",
		"socks5h://[2001:db8::1]:1080",
	} {
		if err := validRelayProxy(ok); err != nil {
			t.Errorf("validRelayProxy(%q) = %v; want accepted", ok, err)
		}
	}
	for _, malformed := range []string{"ftp://proxy.example.com:21", "socks5://", "not a url"} {
		if err := validRelayProxy(malformed); err == nil {
			t.Errorf("validRelayProxy(%q) accepted a malformed line", malformed)
		}
	}

	env := seedSubmission(t, false, models.Template{Name: "A", ChannelType: 1, BaseUrl: "https://a.example", Models: "a,b"})
	ctx := context.Background()
	if _, err := Create(ctx, env.db, 8, false, CreateRequest{Label: "batch", Type: 1, GroupID: env.group.Id,
		Models: "a,b", Mode: "single", Key: "sk-first", Proxy: "socks5://127.0.0.1:1080"}); !isStatus(err, 400) {
		t.Fatalf("onboarding with a loopback proxy = %v; want 400", err)
	}
	if env.pushes() != 0 || env.channelCount(t) != 0 {
		t.Fatalf("the refused submission pushed %d channels and recorded %d; want none",
			env.pushes(), env.channelCount(t))
	}
	res, err := Create(ctx, env.db, 8, false, CreateRequest{Label: "batch", Type: 1, GroupID: env.group.Id,
		Models: "a,b", Mode: "single", Key: "sk-first", Proxy: supplierProxyWithAuth})
	if err != nil {
		t.Fatalf("onboarding with a public proxy: %v", err)
	}
	inside := "http://192.168.1.2:3128"
	if _, err := (Service{}).SetKey(ctx, Caller{UserID: 8, Supplier: true}, res.Channels[0].ID, "", nil, nil,
		RelayPolicy{Proxy: &inside}, 8, "gys"); !isStatus(err, 400) {
		t.Fatalf("editing the proxy to a private address = %v; want 400", err)
	}
}
