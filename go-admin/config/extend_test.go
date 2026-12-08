package config

import (
	"strings"
	"testing"
)

func TestObjectStoreConfigured(t *testing.T) {
	if (ObjectStore{}).Configured() {
		t.Fatal("empty store reported as configured")
	}
	full := ObjectStore{Endpoint: "e", AccessKeyID: "a", AccessKeySecret: "s", BucketName: "b"}
	if !full.Configured() {
		t.Fatal("complete store reported as unconfigured")
	}
	if (ObjectStore{Endpoint: "e", AccessKeyID: "a"}).Configured() {
		t.Fatal("partial store reported as configured")
	}
}

func TestRateLimitThreshold(t *testing.T) {
	// Absent is the case an existing settings.yml hits after an upgrade: it has
	// no ratelimit section, and must keep the limit it always had.
	if got := (RateLimit{}).Threshold(); got != DefaultInboundQPS {
		t.Errorf("unconfigured limit = %v, want the default %v", got, DefaultInboundQPS)
	}

	zero := 0.0
	if got := (RateLimit{InboundQPS: &zero}).Threshold(); got != 0 {
		t.Errorf("explicit zero = %v, want 0 so the limiter can be turned off", got)
	}

	custom := 1500.0
	if got := (RateLimit{InboundQPS: &custom}).Threshold(); got != custom {
		t.Errorf("configured limit = %v, want %v", got, custom)
	}
}

func ptr(v int) *int { return &v }

// The zero-value rule is the same for all four fields, and it is the one the
// section would otherwise need a paragraph of documentation to survive: nil
// takes the default, a number that was written down is spent literally. A
// `server: 0` that quietly became five seconds would be the same class of
// failure this whole batch is about - configuration accepted and not applied.
func TestShutdownBudgetFallbacks(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   Shutdown
		want ShutdownBudget
	}{
		{
			// What an existing settings.yml hits after an upgrade: no
			// extend.shutdown section at all, and therefore the shutdown it
			// already had.
			name: "nothing configured",
			in:   Shutdown{},
			want: ShutdownBudget{Drain: 0, Server: 5, Cleanup: 3},
		},
		{
			name: "all four configured",
			in:   Shutdown{Drain: ptr(10), Server: ptr(8), Cleanup: ptr(4), Grace: ptr(30)},
			want: ShutdownBudget{Drain: 10, Server: 8, Cleanup: 4, Grace: 30},
		},
		{
			// The case a plain int could not express: do not wait for
			// in-flight requests, which is a reasonable thing to ask for when
			// the grace period is very short.
			name: "explicit zeros are spent, not replaced",
			in:   Shutdown{Drain: ptr(0), Server: ptr(0), Cleanup: ptr(0)},
			want: ShutdownBudget{Drain: 0, Server: 0, Cleanup: 0},
		},
		{
			name: "one field configured, the rest default",
			in:   Shutdown{Drain: ptr(15)},
			want: ShutdownBudget{Drain: 15, Server: 5, Cleanup: 3},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.in.Budget()
			if err != nil {
				t.Fatalf("Budget() = %v", err)
			}
			if got != tc.want {
				t.Errorf("Budget() = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// A negative is refused, not corrected. Turning it into zero would be the
// failure this section exists to remove - written down, accepted, and not what
// happens - and there is no reading of a negative wait to honour.
//
// The last row is what makes the other four mean anything: an implementation
// that refused every value would pass them all.
func TestShutdownBudgetRefusesNegativeSeconds(t *testing.T) {
	for _, tc := range []struct {
		name    string
		in      Shutdown
		wantErr bool
	}{
		{name: "negative drain", in: Shutdown{Drain: ptr(-1)}, wantErr: true},
		{name: "negative server", in: Shutdown{Server: ptr(-1)}, wantErr: true},
		{name: "negative cleanup", in: Shutdown{Cleanup: ptr(-1)}, wantErr: true},
		{name: "negative grace", in: Shutdown{Grace: ptr(-1)}, wantErr: true},
		{name: "explicit zeros are not negative", in: Shutdown{Drain: ptr(0), Server: ptr(0), Cleanup: ptr(0)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tc.in.Budget()
			if tc.wantErr && err == nil {
				t.Fatal("Budget() accepted a negative number of seconds")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("Budget() = %v, want the zeros taken literally", err)
			}
		})
	}
}

// The message has to name every field that is wrong, not the first one: a
// caller who fixes one and gets the same error back learns to distrust it.
func TestShutdownBudgetNamesEveryNegativeField(t *testing.T) {
	_, err := Shutdown{Drain: ptr(-1), Server: ptr(-30), Cleanup: ptr(-3), Grace: ptr(-9)}.Budget()
	if err == nil {
		t.Fatal("Budget() accepted four negative values")
	}
	for _, name := range []string{"drain", "server", "cleanup", "grace"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("%q does not name %s", err, name)
		}
	}
}

// The sum is what has to fit inside the orchestrator's grace period, and the
// verdict is only reached when a grace period was configured. A fixed
// threshold instead would warn about the manifest this repository ships.
func TestShutdownBudgetOverrun(t *testing.T) {
	resolved := func(s Shutdown) ShutdownBudget {
		b, err := s.Budget()
		if err != nil {
			t.Fatalf("Budget() = %v", err)
		}
		return b
	}
	for _, tc := range []struct {
		name        string
		budget      ShutdownBudget
		wantTotal   int
		wantOverrun int
	}{
		{
			name:      "defaults, no grace period to judge against",
			budget:    resolved(Shutdown{}),
			wantTotal: 8,
		},
		{
			name:      "fits with room to spare",
			budget:    resolved(Shutdown{Drain: ptr(10), Grace: ptr(30)}),
			wantTotal: 18,
		},
		{
			// Equal is not a fit. The grace period is when SIGKILL is sent, so
			// a budget that ends exactly then leaves the last callback no time
			// to return.
			name:        "exactly equal still overruns",
			budget:      resolved(Shutdown{Drain: ptr(22), Grace: ptr(30)}),
			wantTotal:   30,
			wantOverrun: 1,
		},
		{
			name:        "over by five",
			budget:      resolved(Shutdown{Drain: ptr(26), Grace: ptr(30)}),
			wantTotal:   34,
			wantOverrun: 5,
		},
		{
			// The reason the threshold is a configured value rather than a
			// constant: the same budget is wrong under `docker stop` and right
			// under a Kubernetes default.
			name:        "the docker default is the tighter one",
			budget:      resolved(Shutdown{Drain: ptr(10), Grace: ptr(10)}),
			wantTotal:   18,
			wantOverrun: 9,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.budget.Total(); got != tc.wantTotal {
				t.Errorf("Total() = %d, want %d", got, tc.wantTotal)
			}
			if got := tc.budget.Overrun(); got != tc.wantOverrun {
				t.Errorf("Overrun() = %d, want %d", got, tc.wantOverrun)
			}
			if over := tc.budget.Overrun(); over > 0 && tc.budget.Total()-over >= tc.budget.Grace {
				t.Errorf("Overrun() = %d does not bring %d under the %d grace period",
					over, tc.budget.Total(), tc.budget.Grace)
			}
		})
	}
}

// The settings file is the fallback source for the master key; a deployment
// that still relies on it should hear so at boot (decision point D4), which
// needs Resolve to say which source it used.
func TestMasterKeyProvenanceFollowsTheEnvironment(t *testing.T) {
	n := NaSub{MasterKey: strings.Repeat("k", 32)}
	t.Setenv(MasterKeyEnv, "")
	got, err := n.Resolve()
	if err != nil {
		t.Fatalf("key from the settings file: %v", err)
	}
	if !got.MasterKeyFromFile {
		t.Errorf("without %s the key comes from the settings file and must say so", MasterKeyEnv)
	}
	t.Setenv(MasterKeyEnv, strings.Repeat("e", 32))
	got, err = n.Resolve()
	if err != nil {
		t.Fatalf("key from the environment: %v", err)
	}
	if got.MasterKeyFromFile {
		t.Errorf("with %s set the settings file is not consulted for the key", MasterKeyEnv)
	}
	if string(got.MasterKey) != strings.Repeat("e", 32) {
		t.Errorf("the environment must win over the settings file")
	}
}

func TestNaSubTunablesDefaultsAndBounds(t *testing.T) {
	// A config that passes the required checks, so only the tunables vary.
	base := func(mod func(*NaSub)) NaSub {
		n := NaSub{MasterKey: strings.Repeat("k", 32)}
		mod(&n)
		return n
	}

	got, err := base(func(*NaSub) {}).Resolve()
	if err != nil {
		t.Fatalf("zero tunables: %v", err)
	}
	if got.ChannelEvery != 60 || got.SiteEvery != 300 || got.AuditKeepDays != 90 {
		t.Errorf("zero tunables = %d/%d/%d, want defaults 60/300/90",
			got.ChannelEvery, got.SiteEvery, got.AuditKeepDays)
	}
	if got.RequestLogEvery != 120 {
		t.Errorf("zero requestlogevery = %d, want default 120", got.RequestLogEvery)
	}
	got, err = base(func(n *NaSub) { n.RequestLogEvery = 60 }).Resolve()
	if err != nil {
		t.Fatalf("explicit requestlogevery: %v", err)
	}
	if got.RequestLogEvery != 60 {
		t.Errorf("explicit requestlogevery = %d, want 60", got.RequestLogEvery)
	}
	if _, err = base(func(n *NaSub) { n.RequestLogEvery = 30 }).Resolve(); err == nil {
		t.Errorf("requestlogevery below the 60s floor must be refused")
	}

	got, err = base(func(n *NaSub) { n.ChannelEvery, n.SiteEvery, n.AuditKeepDays = 120, 600, 30 }).Resolve()
	if err != nil {
		t.Fatalf("explicit tunables: %v", err)
	}
	if got.ChannelEvery != 120 || got.SiteEvery != 600 || got.AuditKeepDays != 30 {
		t.Errorf("explicit tunables = %d/%d/%d, want 120/600/30",
			got.ChannelEvery, got.SiteEvery, got.AuditKeepDays)
	}

	// 代理池心跳：间隔与探测 URL 的默认/显式取值。
	got, err = base(func(*NaSub) {}).Resolve()
	if err != nil {
		t.Fatalf("zero proxy tunables: %v", err)
	}
	if got.ProxyEvery != 300 || got.ProxyProbeURL != "https://www.gstatic.com/generate_204" {
		t.Errorf("zero proxy tunables = %d/%s, want 300/gstatic generate_204",
			got.ProxyEvery, got.ProxyProbeURL)
	}
	got, err = base(func(n *NaSub) { n.ProxyEvery, n.ProxyProbeURL = 120, "https://internal.example/ping" }).Resolve()
	if err != nil {
		t.Fatalf("explicit proxy tunables: %v", err)
	}
	if got.ProxyEvery != 120 || got.ProxyProbeURL != "https://internal.example/ping" {
		t.Errorf("explicit proxy tunables = %d/%s, want 120/https://internal.example/ping",
			got.ProxyEvery, got.ProxyProbeURL)
	}

	for _, tc := range []struct {
		name string
		mod  func(*NaSub)
		want string
	}{
		{"channelevery too fast", func(n *NaSub) { n.ChannelEvery = 30 }, "channelevery"},
		{"channelevery too slow", func(n *NaSub) { n.ChannelEvery = 3601 }, "channelevery"},
		{"siteevery too fast", func(n *NaSub) { n.SiteEvery = 59 }, "siteevery"},
		{"siteevery too slow", func(n *NaSub) { n.SiteEvery = 7200 }, "siteevery"},
		{"auditkeepdays too short", func(n *NaSub) { n.AuditKeepDays = 6 }, "auditkeepdays"},
		{"auditkeepdays too long", func(n *NaSub) { n.AuditKeepDays = 1096 }, "auditkeepdays"},
		{"proxyevery too fast", func(n *NaSub) { n.ProxyEvery = 29 }, "proxyevery"},
		{"proxyevery too slow", func(n *NaSub) { n.ProxyEvery = 3601 }, "proxyevery"},
	} {
		if _, err := base(tc.mod).Resolve(); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error = %v, want it to name %s", tc.name, err, tc.want)
		}
	}
}

func TestNaSubRequestLogDefaultsAndBounds(t *testing.T) {
	base := func(mod func(*NaSub)) NaSub {
		n := NaSub{MasterKey: strings.Repeat("k", 32)}
		mod(&n)
		return n
	}

	// 留空：默认开启，保留 15 天，不回填（从启用时刻起记）。
	got, err := base(func(*NaSub) {}).Resolve()
	if err != nil {
		t.Fatalf("zero request log config: %v", err)
	}
	if !got.RequestLog || got.RequestLogKeepDays != DefaultRequestLogKeepDays || got.RequestLogBackfillDays != 0 {
		t.Errorf("defaults = %v/%d/%d, want on/%d/0", got.RequestLog, got.RequestLogKeepDays, got.RequestLogBackfillDays, DefaultRequestLogKeepDays)
	}

	// 显式关闭是真的关：与「没配」区分开。
	off := false
	got, err = base(func(n *NaSub) { n.RequestLog = RequestLog{Enabled: &off} }).Resolve()
	if err != nil {
		t.Fatalf("switched off: %v", err)
	}
	if got.RequestLog {
		t.Errorf("enabled: false still resolved to on")
	}

	got, err = base(func(n *NaSub) { n.RequestLog = RequestLog{KeepDays: 7, BackfillDays: 7} }).Resolve()
	if err != nil {
		t.Fatalf("explicit request log config: %v", err)
	}
	if !got.RequestLog || got.RequestLogKeepDays != 7 || got.RequestLogBackfillDays != 7 {
		t.Errorf("explicit = %v/%d/%d, want on/7/7", got.RequestLog, got.RequestLogKeepDays, got.RequestLogBackfillDays)
	}

	for _, tc := range []struct {
		name string
		mod  func(*NaSub)
		want string
	}{
		{"keepdays zero-wide", func(n *NaSub) { n.RequestLog.KeepDays = -1 }, "keepdays"},
		{"keepdays past the ceiling", func(n *NaSub) { n.RequestLog.KeepDays = MaxRequestLogKeepDays + 1 }, "keepdays"},
		{"backfilldays negative", func(n *NaSub) { n.RequestLog.BackfillDays = -1 }, "backfilldays"},
		{"backfilldays past the ceiling", func(n *NaSub) { n.RequestLog.BackfillDays = MaxRequestLogKeepDays + 1 }, "backfilldays"},
		{"backfill beyond the retention", func(n *NaSub) { n.RequestLog.KeepDays, n.RequestLog.BackfillDays = 7, 8 }, "keepdays"},
	} {
		if _, err := base(tc.mod).Resolve(); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error = %v, want it to name %s", tc.name, err, tc.want)
		}
	}
}
