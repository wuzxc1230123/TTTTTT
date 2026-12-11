package dbx

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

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

// LikeEscape 的方言分支：sqlite 要显式 ESCAPE '\'（没有默认转义符）；
// MySQL 必须省略子句——Go 源码 "ESCAPE '\'" 落到 SQL 文本是
// ESCAPE '\'，默认 sql_mode 下是未闭合字符串字面量（Error 1064），而
// MySQL 的 LIKE 默认转义符本就是反斜杠，省略即同语义。这条「测试绿、
// 线上红」的方言坑在这里钉死，谁改回带子句的写法当场红。
func TestLikeEscapeDialectBranches(t *testing.T) {
	sqliteOrm, err := gorm.Open(sqlite.Open("file:likeescape-"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if got := LikeEscape(sqliteOrm); got != ` ESCAPE '\'` {
		t.Fatalf("LikeEscape(sqlite) = %q, want explicit ESCAPE clause", got)
	}
	// mysql 方言走 DryRun（不连库，只看方言名）；SkipInitializeWithVersion
	// 免去连库探测版本
	mysqlOrm, err := gorm.Open(mysql.New(mysql.Config{SkipInitializeWithVersion: true}), &gorm.Config{DryRun: true, DisableAutomaticPing: true})
	if err != nil {
		t.Fatalf("open mysql(dryrun): %v", err)
	}
	if got := LikeEscape(mysqlOrm); got != "" {
		t.Fatalf("LikeEscape(mysql) = %q, want empty (backslash is the default escape)", got)
	}
}
