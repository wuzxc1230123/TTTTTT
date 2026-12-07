package apis

import (
	"strconv"
	"strings"
	"testing"
)

// 审计 target_id 列宽 64：渠道 id 从 10000 起，十一个就撑破列——此前整行插入
// 失败、无人察觉。放得下全列，放不下列前若干个、以「+N」收尾（整批计数在
// detail.count），任何数量都落得进行。
func TestAuditTargetIDFitsTheColumn(t *testing.T) {
	idsFrom := func(first, n, width int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = strconv.Itoa(first + i)
			if len(out[i]) < width {
				out[i] = strings.Repeat("1", width-len(out[i])) + out[i]
			}
		}
		return out
	}
	for _, tc := range []struct {
		name string
		ids  []string
		kept int // 前几个 id 原样保留
		tail string
	}{
		{"none", nil, 0, ""},
		{"ten five-digit ids fit in full", idsFrom(10001, 10, 5), 10, ""},
		{"eleven: ten kept, one counted", idsFrom(10001, 11, 5), 10, "+1"},
		{"thirty: ten kept, twenty counted", idsFrom(10001, 30, 5), 10, "+20"},
		{"nine six-digit ids fit, the tenth is counted", idsFrom(100001, 12, 6), 9, "+3"},
	} {
		got := auditTargetID(tc.ids)
		if len(got) > 64 {
			t.Errorf("%s: %d characters, want ≤ 64: %q", tc.name, len(got), got)
		}
		want := ""
		if tc.kept > 0 {
			want = strings.Join(tc.ids[:tc.kept], ",")
		}
		if got != want+tc.tail {
			t.Errorf("%s = %q; want %q + %q", tc.name, got, want, tc.tail)
		}
	}
}
