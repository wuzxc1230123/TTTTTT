package apis

import (
	"strings"
	"testing"
)

// 对账单 CSV 的自由文本格：以公式字符开头的值垫一个单引号，其余原样。
func TestCSVCellNeutralisesFormulas(t *testing.T) {
	for _, bad := range []string{"=1+1", "+cmd", "-2+3", "@SUM(A1)", "\rcmd", "  =1+1", "\t=1+1", "=HYPERLINK(\"http://x\",\"y\")"} {
		if got := csvCell(bad); !strings.HasPrefix(got, "'") {
			t.Errorf("csvCell(%q) = %q; want a leading quote so the spreadsheet reads text", bad, got)
		}
	}
	for _, ok := range []string{"", "alice", "客户A-20261201", "a-b", "备注：已核对", "  spaced"} {
		if got := csvCell(ok); got != ok {
			t.Errorf("csvCell(%q) = %q; want it unchanged", ok, got)
		}
	}
}

// 文件名里的账号收进 ASCII 安全字符：引号、换行、非 ASCII 一律换成 _。
func TestStatementFilenameIsHeaderSafe(t *testing.T) {
	for raw, want := range map[string]string{
		"alice":                "statement-alice-1700000000.csv",
		`a";x="y`:              `statement-a__x__y-1700000000.csv`,
		"供应商甲":                 "statement-____-1700000000.csv",
		"../../etc/passwd":     "statement-.._.._etc_passwd-1700000000.csv",
		"a\r\nSet-Cookie: x=1": "statement-a__Set-Cookie__x_1-1700000000.csv",
	} {
		if got := statementFilename(raw, 1700000000); got != want {
			t.Errorf("statementFilename(%q) = %q, want %q", raw, got, want)
		}
	}
}
