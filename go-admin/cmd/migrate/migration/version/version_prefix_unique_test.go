package version

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// 迁移的注册键是文件名前 13 位毫秒时间戳（GetFilename 截断到下划线前），
// 不是整个文件名：同前缀的两个文件在 registry 里是同一个键，包内 init 按
// 文件名序执行，后注册的会静默覆盖先注册的——被覆盖的那个永远不跑，也不
// 报任何错。1836000000000_nasub_admin_keys.go 就这样被 1836000000000_
// nasub_key_log_index.go 盖掉：密钥管理的菜单与 sys_api 从未落库，页面在
// 前端等一个不存在的入口（改名成 1841000000000 才补回来）。此测试把同前
// 缀冲突在提交层面拦下——宁可响亮失败，也不静默丢一个迁移。
func TestMigrationVersionPrefixesAreUnique(t *testing.T) {
	versionPrefix := regexp.MustCompile(`^\d{13}_`)
	// version-local 是兄弟包目录（doc.go 说明其定位），同规则的文件一并
	// 纳入：它注册进的是同一个 registry。
	dirs := []string{".", filepath.Join("..", "version-local")}

	seen := map[string]string{} // 前缀 → 首个文件名
	var dups []string
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("read %s: %v", dir, err)
		}
		for _, e := range entries {
			name := e.Name()
			if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || name == "doc.go" {
				continue
			}
			if dir == "." && !versionPrefix.MatchString(name) {
				// version/ 里每个非测试文件都必须是迁移：GetFilename 对
				// 无时间戳前缀的名字会 panic，这里提前给出可读的报错。
				t.Fatalf("%s: 迁移文件名必须是 <13位毫秒时间戳>_<描述>.go", name)
			}
			if !versionPrefix.MatchString(name) {
				continue // version-local 里非迁移命名的文件由该目录自管
			}
			prefix := name[:13]
			if prev, ok := seen[prefix]; ok {
				dups = append(dups, prefix+": "+prev+" 与 "+filepath.Join(dir, name))
				continue
			}
			seen[prefix] = name
		}
	}
	if len(dups) > 0 {
		sort.Strings(dups)
		t.Fatalf("迁移文件前 13 位版本前缀重复（注册键相同，后注册者静默覆盖先注册者）：\n  %s\n改名让其中一个用未占用的号位；已跑过的那个保留旧号，被盖掉的那个改新号重新落库。",
			strings.Join(dups, "\n  "))
	}
}
