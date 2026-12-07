package service

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 注册表防线：code 唯一且非空、中文文案非空，且**每条中文仍存在于源码中**——
// 服务端改文案/删错误而忘了同步注册表时，这里会点名陈旧条目（这正是
// 「映射需人工同步」风险的自动化守门）。遍历 service 与 channels 两个目录。
func TestErrCodesStaysAlignedWithSource(t *testing.T) {
	var buf strings.Builder
	dirs := []string{".", "channels"}
	for _, dir := range dirs {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatalf("glob %s: %v", dir, err)
		}
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			raw, err := os.ReadFile(f)
			if err != nil {
				t.Fatalf("read %s: %v", f, err)
			}
			buf.Write(raw)
		}
	}
	src := buf.String()
	if src == "" {
		t.Fatal("no source read — glob paths wrong")
	}

	seen := map[string]bool{}
	for code, zh := range ErrCodes {
		if code == "" || zh == "" {
			t.Fatalf("empty code or message: %q -> %q", code, zh)
		}
		if seen[zh] {
			t.Fatalf("duplicate Chinese message for a new code: %q (%s)", zh, code)
		}
		seen[zh] = true
		if !strings.Contains(src, zh) {
			t.Errorf("registry entry %q: message %q no longer exists in source — update or drop it", code, zh)
		}
	}
}

// 反查：收录文案命中 code；未收录返回空串。
func TestErrorCodeOf(t *testing.T) {
	if got := ErrorCodeOf("用户不存在"); got != "user.not_found" {
		t.Fatalf("ErrorCodeOf(用户不存在) = %q, want user.not_found", got)
	}
	if got := ErrorCodeOf("从未收录的文案"); got != "" {
		t.Fatalf("uncatalogued message should reverse to empty, got %q", got)
	}
}
