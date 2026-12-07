package apis

import (
	"fmt"
	"strings"
)

// csvCell keeps one free-text cell from being run as a formula: a value that
// starts with = + - @ (or a tab / CR, after leading blanks) gets a leading
// quote, which every spreadsheet reads as text. 账号、昵称、备注、批次标识都是
// 用户敲进来的——对账单在管理员的表格软件里打开，那是一句以管理员身份执行
// 的话。Only for free-text columns: a minus sign on an amount is a number.
func csvCell(s string) string {
	t := strings.TrimLeft(s, " \t")
	if t != "" && strings.ContainsRune("=+-@\t\r", rune(t[0])) {
		return "'" + s
	}
	return s
}

// statementFilename builds the download name of a supplier statement: the
// account is cut back to letters, digits, - _ . — anything else (quotes,
// newlines, non-ASCII) becomes _ — so it can sit inside a quoted
// Content-Disposition parameter without breaking the header. A username has
// no character set rule (3–64 characters is all the form checks).
func statementFilename(username string, at int64) string {
	var b strings.Builder
	b.WriteString("statement-")
	for _, r := range username {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return fmt.Sprintf("%s-%d.csv", b.String(), at)
}
