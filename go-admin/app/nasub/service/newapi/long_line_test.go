package newapi

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// 导出流里有一行超出读取上限（一条日志的超大元数据）：读完这一行、丢掉这
// 一行，流接着走。此前扫描器在这行上报错，整次导出算断流——不管窗口缩到
// 多小都断在同一行，这个站点的请求日志同步就永远停在这一窗。
func TestStreamLogsTakesALongLineInStride(t *testing.T) {
	oversized := line(8, 1800000090, LogTypeConsume, 55, "gpt-x", 500)
	oversized = strings.Replace(oversized, `"other":`, `"other":"`+strings.Repeat("x", 2*1024*1024)+`","dropped":`, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		fmt.Fprint(w, line(9, 1800000099, LogTypeConsume, 55, "gpt-x", 500)+"\n")
		fmt.Fprint(w, oversized+"\n")
		fmt.Fprint(w, line(7, 1800000080, LogTypeConsume, 55, "gpt-x", 300)+"\n")
		fmt.Fprint(w, `{"success":true,"data":{"count":3}}`+"\n")
	}))
	defer srv.Close()

	var rows []LogRow
	stat, err := NewClient(srv.URL, "nap_test").StreamLogs(context.Background(), 100, 200, func(r LogRow) error {
		rows = append(rows, r)
		return nil
	})
	if err != nil {
		t.Fatalf("stream: %v — one oversized line must not end the export", err)
	}
	if len(rows) != 2 || rows[0].ID != 9 || rows[1].ID != 7 {
		t.Fatalf("rows = %+v, want 9 and 7 read around the oversized line", rows)
	}
	if stat.Lines != 2 || stat.Skipped != 1 || stat.Reported != 3 {
		t.Fatalf("stat = %+v, want 2 lines, 1 skipped, the site's count of 3", stat)
	}
	if !stat.Complete() {
		t.Fatal("the window must count as read whole: the skipped row was seen and dropped by choice, not left owed")
	}
}

func TestNextLineBoundaries(t *testing.T) {
	exact := strings.Repeat("a", maxLine) + "\n"
	over := strings.Repeat("b", maxLine+1) + "\n"
	huge := strings.Repeat("c", 3*64*1024+17) + "\n"
	cases := []struct {
		name string
		in   string
	}{
		{"one short line", "x\r\n"},
		{"several lines", "one\ntwo\n\nthree\n"},
		{"the last line without a newline", "one\ntwo"},
		{"a line exactly at the limit", exact},
		{"a line one over the limit", over},
		{"a line spanning several buffers", huge},
		{"oversized lines among ordinary ones", "before\n" + over + huge + "after\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			br := bufio.NewReaderSize(strings.NewReader(c.in), 64*1024)
			var got []string
			var skipped int
			for {
				line, tooLong, err := nextLine(br)
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.Fatalf("nextLine: %v", err)
				}
				if tooLong {
					skipped++
					continue
				}
				got = append(got, string(line))
			}
			// 期望：每行去掉了行尾；超长的那些不计，其余原样、按序。
			var want []string
			wantSkipped := 0
			for _, raw := range strings.Split(strings.TrimSuffix(c.in, "\n"), "\n") {
				raw = strings.TrimSuffix(raw, "\r")
				if len(raw) > maxLine {
					wantSkipped++
					continue
				}
				want = append(want, raw)
			}
			if strings.Join(got, "|") != strings.Join(want, "|") || skipped != wantSkipped {
				t.Fatalf("got %d lines (%d skipped), want %d lines (%d skipped)", len(got), skipped, len(want), wantSkipped)
			}
		})
	}
}
