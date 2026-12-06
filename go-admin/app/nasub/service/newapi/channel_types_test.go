package newapi

import (
	"encoding/json"
	"strings"
	"testing"
)

// listChannelInfo 的留存口径：多密钥按 key 禁用原因是子渠道的报错，必须随
// 同步走（单条截断防爆行）；时间戳丢弃；形状不认识的原样保留/回空对象。

func TestListChannelInfoKeepsKeyReasonsClipped(t *testing.T) {
	long := strings.Repeat("HTTP 429 ", 60) // 540 runes > 200
	raw := `{"is_multi_key":true,"multi_key_size":2,` +
		`"multi_key_disabled_reason":{"0":"` + long + `","1":"quota exceeded"},` +
		`"multi_key_disabled_time":{"0":1796500000}}`
	out := string(listChannelInfo(raw))
	var info struct {
		Reasons map[string]string `json:"multi_key_disabled_reason"`
		Time    map[string]int64  `json:"multi_key_disabled_time"`
		IsMulti bool              `json:"is_multi_key"`
	}
	if json.Unmarshal([]byte(out), &info) != nil {
		t.Fatalf("unreadable output: %s", out)
	}
	if !info.IsMulti {
		t.Fatal("is_multi_key lost")
	}
	if len(info.Time) != 0 {
		t.Fatalf("multi_key_disabled_time = %v, want dropped", info.Time)
	}
	r0, ok := info.Reasons["0"]
	if !ok {
		t.Fatalf("reason for key 0 missing: %s", out)
	}
	if len([]rune(r0)) != reasonClipRunes || !strings.HasPrefix(r0, "HTTP 429") {
		t.Fatalf("reason 0 not clipped to %d runes: %d runes, prefix %q", reasonClipRunes, len([]rune(r0)), r0[:20])
	}
	if info.Reasons["1"] != "quota exceeded" {
		t.Fatalf("reason 1 = %q, want verbatim", info.Reasons["1"])
	}
}

func TestListChannelInfoMalformedShapes(t *testing.T) {
	if got := string(listChannelInfo("not-json")); got != "{}" {
		t.Fatalf("unreadable channel_info → %q, want {}", got)
	}
	// reasons 不是对象（上游形状变了）：原样保留，不破坏
	out := string(listChannelInfo(`{"multi_key_disabled_reason":"legacy text"}`))
	if !strings.Contains(out, "legacy text") {
		t.Fatalf("unknown reason shape dropped: %s", out)
	}
}
