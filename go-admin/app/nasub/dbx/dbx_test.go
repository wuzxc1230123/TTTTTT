package dbx

import "testing"

// EscapeLike 的字面义：三个通配/转义字符逐个收编，其余原样；入参先 trim。
// 反斜杠翻倍是重点——它自己是 ESCAPE '\' 的转义符，不翻倍就会与后随字符
// 组成转义序列（a\b 被读成字面 ab、a\% 丢掉反斜杠），含反斜杠的关键字从
// 此匹配不上它自己。
func TestEscapeLike(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want string
	}{
		{"", ""},
		{"plain", "plain"},
		{"  trim me  ", "trim me"},
		{"100%", `100\%`},
		{"a_b", `a\_b`},
		{`a\b`, `a\\b`},    // a \ b   → a \ \ b
		{`a\%b`, `a\\\%b`}, // a \% b  → a \ \ \ % b（两个转义各自成立）
		{`%_\`, `\%\_\\`},  // % _ \   → \% \_ \\
	} {
		if got := EscapeLike(tc.in); got != tc.want {
			t.Errorf("EscapeLike(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
