package channels

import "strings"

// EscapeLike 把用户输入收进 LIKE 的字面义：通配符 % 与 _ 和转义符本身都转
// 义，SQL 侧每处 LIKE 带 ESCAPE '\'（MySQL 的默认转义符即反斜杠；sqlite 需
// 显式子句）。不转义时用户输入的 % _ 会当通配符生效——模糊匹配变成噪音滤
// 镜，输入 "_" 会命中一切单字符位。
func EscapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.TrimSpace(s))
}
