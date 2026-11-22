package channels

import (
	"encoding/json"
	"strings"
	"testing"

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
	if _, err := validLabel("  x  "); err != nil {
		t.Errorf("a plain label refused: %v", err)
	}
	if _, err := validLabel(""); err == nil {
		t.Error("an empty label accepted")
	}
	if _, err := validLabel(strings.Repeat("a", 41)); err == nil {
		t.Error("41 characters accepted")
	}
	if _, err := validLabel("a\x00b"); err == nil {
		t.Error("a control character accepted")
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
