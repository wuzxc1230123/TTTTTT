// Package dbx is the nasub-wide query-shape vocabulary: the pagination,
// enabled-filter scopes and LIKE escaping every hand-written list shares.
// It is a leaf on purpose (it must never grow a dependency back into the
// business packages).
//
// nasub 各手写列表共用的查询形状：分页、启用过滤 scope 与 LIKE 转义。
// 刻意保持叶子包（不得反向依赖任何业务包）。
package dbx

import (
	"strings"

	"gorm.io/gorm"
)

// PageScope applies the server-side page window: LIMIT pageSize OFFSET
// (pageIndex-1)*pageSize. The dto's GetPageIndex/GetPageSize carry the
// defaults (1 / 10), so the unguarded form is for requests whose DTO already
// normalizes them.
func PageScope(q *gorm.DB, pageIndex, pageSize int) *gorm.DB {
	return q.Limit(pageSize).Offset((pageIndex - 1) * pageSize)
}

// PageScopeOpt is the guarded variant for queries paged from raw request
// fields: pageSize <= 0 keeps the query unpaginated, a page below 2 starts
// at the first page (Offset 0) — same rows the inline `if pageSize > 0`
// ladders used to produce.
func PageScopeOpt(q *gorm.DB, pageIndex, pageSize int) *gorm.DB {
	if pageSize <= 0 {
		return q
	}
	if pageIndex < 2 {
		pageIndex = 1
	}
	return q.Limit(pageSize).Offset((pageIndex - 1) * pageSize)
}

// EnabledScope is the enabled-filter switch the list endpoints shared in
// three copies: the empty value and "enabled" keep only enabled rows
// （默认仅启用）, "disabled" keeps only disabled ones, anything else
// （"all"） filters nothing.
func EnabledScope(q *gorm.DB, col, v string) *gorm.DB {
	switch v {
	case "", "enabled":
		return q.Where(col+" = ?", true)
	case "disabled":
		return q.Where(col+" = ?", false)
	}
	return q
}

// ToggleScope is the explicit tri-state variant: only the literal values
// filter ("enabled" / "disabled"); the empty value lists everything — the
// shape the broadcast list uses, where "" means no status filter.
func ToggleScope(q *gorm.DB, col, v string) *gorm.DB {
	switch v {
	case "enabled":
		return q.Where(col+" = ?", true)
	case "disabled":
		return q.Where(col+" = ?", false)
	}
	return q
}

// EscapeLike 把用户输入收进 LIKE 的字面义：通配符 % 与 _ 和转义符本身都转
// 义（反斜杠必须翻倍 \\——不翻倍时输入里的 \ 会与后随字符组成转义序列，
// a\b 被读成字面 ab、a\% 丢掉反斜杠），SQL 侧每处 LIKE 带 ESCAPE '\'（MySQL
// 的默认转义符即反斜杠；sqlite 需显式子句）。不转义时用户输入的 % _ 会当通
// 配符生效——模糊匹配变成噪音滤镜，输入 "_" 会命中一切单字符位。
func EscapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.TrimSpace(s))
}

// LikeEscape 按方言给 LIKE ? 谓词补的 ESCAPE 子句（带前导空格，直接拼进
// Where 的谓词串；MySQL 上返回空串）。方言坑（2026-12-11 全量审计实锤）：
// Go 源码 "ESCAPE '\\'" 落到 SQL 文本是 ESCAPE '\'——MySQL 默认 sql_mode
// 下反斜杠转义收尾引号，成了未闭合的字符串字面量（Error 1064 语法错
// 误），全部关键字搜索接口线上直接红，而测试跑 sqlite（单反斜杠合法）一
// 直绿；MySQL 的 LIKE 默认转义符本就是反斜杠，省略子句语义不变。sqlite
// 没有默认转义符，必须显式 ESCAPE '\'。EscapeLike 的产物（\% \_ \\）在
// 两种形态下语义一致——全模块统一经本助手拼子句。
func LikeEscape(orm *gorm.DB) string {
	if orm.Dialector.Name() == "mysql" {
		return ""
	}
	return ` ESCAPE '\'`
}
