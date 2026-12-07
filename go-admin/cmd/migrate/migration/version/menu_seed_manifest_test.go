package version

import (
	"encoding/json"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// menu-seed.json 是「菜单种子」的对账清单，供 go-admin-ui 的
// scripts/check-i18n-data.mjs 消费：en-US/menu.ts 的键必须是后端播种的
// sys_menu.menu_name，而后端的菜单种子如今一半在 config/db.sql（框架菜单）、
// 一半散在本目录的迁移里（nasub 菜单）——菜单在迁移链里还会被后续迁移删除
// （drop_* 一族按 menu_id 删）、改名（只改 title）、换 id 重建，所以"迁移里
// 出现过的名字"并不等于"还活着的名字"。
//
// 本测试把整条迁移链按文件名序走一遍，静态提取对 sys_menu 的全部写操作，
// 推导最终活着的 M/C 菜单集，与提交在 go-admin-ui/scripts/menu-seed.json
// 的黄金清单比对。清单漂移（加/删/改了菜单）时测试失败，用开关重生成：
//
//	go test ./cmd/migrate/migration/version -run TestMenuSeedManifest -update-menu-seed
//
// 识别口径（迁移的操作词汇表；新词汇必须进来登记，否则测试报错——宁可响亮
// 失败也不静默漏报）：
//   - 插入/整体 upsert：adminmodels.SysMenu{...} 组合字面量（单只、切片元素），
//     MenuId/MenuName/Title 齐全，值允许引用包内常量与「常量 + 整数字面量」
//     的基址算术；MenuType 通常随字面量，也认 range 循环体里 `m.MenuType =
//     "C"` 的补型写法。&adminmodels.SysMenu{} 这类零元素空模型是 upsert
//     助手的占位实参，跳过。
//   - 删除（Exec 原生 SQL）："DELETE FROM sys_menu WHERE menu_id IN (9501,
//     9502)"、"menu_id = 9607" 内联字面量；"IN (?)" / "menu_id = ?" 占位符 +
//     实参（整型字面量、包内常量、包级 []int 变量、range []int 的循环变量）；
//     以及按名字的 "menu_name = ?" + 字符串实参。
//   - 改 title：Exec 的 "UPDATE sys_menu SET title = '…' WHERE menu_id = N"
//     与 gorm 链 Model(&adminmodels.SysMenu{}).Where("menu_id = ?",
//     id).Update("title", "…")；还认 renames := []struct{id…;title…}{…} 的
//     匿名结构切片 + 循环内 Updates(map{"title": r.title})（regroup 一族）。
//     menu_name 一律不许改（改了键控就断，必须删旧建新）——SQL 与 Updates
//     map 里出现 menu_name 即报错。
//   - 其余对 SysMenu 的 Model(...).Update(s)（icon/parent_id/paths/component
//     等）不影响键控，忽略。
//
// F（按钮）不进清单：menu.ts 只键控可见的 M/C 行。
type menuSeedRow struct {
	Id    int    `json:"id"`
	Name  string `json:"name"`
	Title string `json:"title"`
	Type  string `json:"type"`
}

type menuSeedManifest struct {
	Menus        []menuSeedRow `json:"menus"`
	DeletedIds   []int         `json:"deletedIds"`
	DeletedNames []string      `json:"deletedNames"`
}

var menuSeedUpdate = flag.Bool("update-menu-seed", false, "重写 go-admin-ui/scripts/menu-seed.json 黄金清单")

// menuOp 是迁移链上的一条菜单写操作，按 (文件名序, 文件内源码序) 生效。
type menuOp struct {
	kind  string // upsert / deleteIds / deleteNames / rename / renameName
	ids   []int
	names []string
	row   menuSeedRow
	name  string // renameName 的新 menu_name
	title string // rename / renameName 的新 title（renameName 可为空 = 不动）
	where string // 报错与日志定位用
}

// menuRenameRow 是 renames 匿名结构切片的一行：id + 各字符串字段（title/icon/…）。
type menuRenameRow struct {
	id        int
	strFields map[string]string
}

// menuRangeCtx 是 range 循环对菜单词汇的语境：循环变量名、循环体补的
// MenuType、以及匿名结构切片的重命名行（没有就是 nil）。
type menuRangeCtx struct {
	sym      string
	menuType string
	rows     []menuRenameRow
}

const menuSeedRelPath = "go-admin-ui/scripts/menu-seed.json"

const menuSeedRegenHint = "（在 go-admin/ 下）go test ./cmd/migrate/migration/version -run TestMenuSeedManifest -update-menu-seed"

func TestMenuSeedManifest(t *testing.T) {
	ops := collectMenuOps(t)
	live := map[int]menuSeedRow{}
	deadIds := map[int]bool{}
	deadNames := map[string]bool{}

	for _, op := range ops {
		switch op.kind {
		case "upsert":
			live[op.row.Id] = op.row
			delete(deadIds, op.row.Id)
		case "deleteIds":
			for _, id := range op.ids {
				delete(live, id)
				deadIds[id] = true
			}
		case "deleteNames":
			for _, name := range op.names {
				for id, row := range live {
					if row.Name == name {
						delete(live, id)
					}
				}
				deadNames[name] = true
			}
		case "rename": // 只改 title，menu_name 不动（见文件头口径）
			if row, ok := live[op.ids[0]]; ok {
				row.Title = op.title
				live[op.ids[0]] = row
			}
		case "renameName": // 原地改 menu_name（1801600000000：保 role_menu 绑定）
			if row, ok := live[op.ids[0]]; ok {
				if op.name != "" { // name/title 谁带值改谁（title-only 展开不碰名字）
					row.Name = op.name
				}
				if op.title != "" {
					row.Title = op.title
				}
				live[op.ids[0]] = row
			}
		}
	}

	manifest := menuSeedManifest{}
	for _, row := range live {
		if row.Type == "F" {
			continue // 按钮位不进清单
		}
		if row.Name == "" || row.Title == "" {
			t.Fatalf("菜单 #%d（%s）的 name/title 为空，字面量解析出了问题", row.Id, row.Name)
		}
		manifest.Menus = append(manifest.Menus, row)
	}
	sort.Slice(manifest.Menus, func(i, j int) bool { return manifest.Menus[i].Id < manifest.Menus[j].Id })
	for id := range deadIds {
		if _, ok := live[id]; !ok { // 删过又重建的 id 归活不归死
			manifest.DeletedIds = append(manifest.DeletedIds, id)
		}
	}
	sort.Ints(manifest.DeletedIds)
	for name := range deadNames {
		manifest.DeletedNames = append(manifest.DeletedNames, name)
	}
	sort.Strings(manifest.DeletedNames)

	// go-admin-ui 与 go-admin 是同级的兄弟目录（check-i18n-data.mjs 的
	// GO_ADMIN_PATH 默认值按同一关系回指）。
	path := filepath.Join(repoRoot(t), "..", menuSeedRelPath)
	want, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	want = append(want, '\n')

	if *menuSeedUpdate {
		if err := os.WriteFile(path, want, 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
		t.Logf("menu seed manifest rewritten: %d live menus, %d dead ids, %d dead names",
			len(manifest.Menus), len(manifest.DeletedIds), len(manifest.DeletedNames))
		return
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v；重生成：%s", path, err, menuSeedRegenHint)
	}
	if reflect.DeepEqual(got, want) {
		t.Logf("menu seed manifest in sync: %d live menus, %d dead ids, %d dead names",
			len(manifest.Menus), len(manifest.DeletedIds), len(manifest.DeletedNames))
		return
	}
	t.Errorf("迁移链的菜单写操作与 %s 黄金清单不一致（加/删/改了菜单？）。重生成：%s",
		menuSeedRelPath, menuSeedRegenHint)
	menuSeedDiff(t, got, want)
}

// menuSeedDiff 打印两侧清单的差集明细（按 id / 集合元素），让漂移一眼可见。
func menuSeedDiff(t *testing.T, got, want []byte) {
	t.Helper()
	var old, fresh menuSeedManifest
	if err := json.Unmarshal(got, &old); err != nil {
		t.Logf("现有清单不可解析（%v），以重生成输出为准", err)
		return
	}
	if err := json.Unmarshal(want, &fresh); err != nil {
		return
	}
	oldById := map[int]menuSeedRow{}
	for _, row := range old.Menus {
		oldById[row.Id] = row
	}
	newById := map[int]menuSeedRow{}
	for _, row := range fresh.Menus {
		newById[row.Id] = row
	}
	for id, row := range newById {
		if prev, ok := oldById[id]; !ok {
			t.Logf("  + 菜单 #%d %s（%s）", id, row.Name, row.Title)
		} else if prev != row {
			t.Logf("  ~ 菜单 #%d：(%s,%s,%s) → (%s,%s,%s)", id,
				prev.Name, prev.Title, prev.Type, row.Name, row.Title, row.Type)
		}
	}
	for id, row := range oldById {
		if _, ok := newById[id]; !ok {
			t.Logf("  - 菜单 #%d %s（%s）", id, row.Name, row.Title)
		}
	}
	menuSeedSetDiff(t, "deletedIds", old.DeletedIds, fresh.DeletedIds)
	menuSeedSetDiff(t, "deletedNames", old.DeletedNames, fresh.DeletedNames)
}

func menuSeedSetDiff[T int | string](t *testing.T, label string, old, fresh []T) {
	t.Helper()
	oldSet := map[T]bool{}
	for _, v := range old {
		oldSet[v] = true
	}
	freshSet := map[T]bool{}
	for _, v := range fresh {
		freshSet[v] = true
	}
	for _, v := range fresh {
		if !oldSet[v] {
			t.Logf("  + %s %v", label, v)
		}
	}
	for _, v := range old {
		if !freshSet[v] {
			t.Logf("  - %s %v", label, v)
		}
	}
}

// ── 静态提取：整条迁移链的菜单写操作 ─────────────────────────────────

func collectMenuOps(t *testing.T) []menuOp {
	t.Helper()

	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read migration dir: %v", err)
	}
	var files []string
	for _, entry := range entries {
		name := entry.Name()
		// 同宽 13 位数字前缀，字符串序即迁移执行序；测试夹具不参与。
		if strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") {
			files = append(files, name)
		}
	}
	sort.Strings(files)
	if len(files) == 0 {
		t.Fatal("migration dir has no non-test .go files")
	}

	fset := token.NewFileSet()
	parsed := map[string]*ast.File{}
	intConsts := map[string]int{}    // 包内整型常量/变量（跨文件共享，Go 语义）
	strConsts := map[string]string{} // 包内字符串常量/变量
	intSlices := map[string][]int{}  // 包级 []int 菜单 id 名单（drop_* 一族的删除名单）
	rangeVars := map[string][]int{}  // range []int{…} 的循环变量 → 元素（文件局部）

	// 第一遍：常量与切片名单，全目录合并（包级作用域）。
	for _, name := range files {
		parsed[name] = parseMigrationFile(t, fset, name)
		ast.Inspect(parsed[name], func(n ast.Node) bool {
			decl, ok := n.(*ast.GenDecl)
			if !ok || (decl.Tok != token.CONST && decl.Tok != token.VAR) {
				return true
			}
			for _, spec := range decl.Specs {
				valueSpec, ok := spec.(*ast.ValueSpec)
				if !ok || len(valueSpec.Values) != 1 || len(valueSpec.Names) != 1 {
					continue
				}
				sym := valueSpec.Names[0].Name
				switch v := valueSpec.Values[0].(type) {
				case *ast.BasicLit:
					if v.Kind == token.INT {
						if i, err := strconv.Atoi(v.Value); err == nil {
							intConsts[sym] = i
						}
					} else if v.Kind == token.STRING {
						if s, err := strconv.Unquote(v.Value); err == nil {
							strConsts[sym] = s
						}
					}
				case *ast.CompositeLit:
					if ids, ok := intSliceLiteral(v); ok {
						intSlices[sym] = ids
					}
				}
			}
			return true
		})
	}

	// 第二遍：按迁移执行序提取写操作（文件内 ast.Inspect 即源码序）。
	var ops []menuOp
	for _, name := range files {
		for k := range rangeVars {
			delete(rangeVars, k) // 循环变量是文件局部词汇
		}
		// 文件内局部结构切片变量（renames := []struct{id…;title…}{…}），
		// 供 range-over-变量 的循环语境取行。
		localRows := map[string][]menuRenameRow{}
		// 变量补型写法（1800000000000：page := SysMenu{…无 MenuType…} 后跟
		// `page.ParentId, page.MenuType, … = …, "C", …`）——先收每个变量的
		// MenuType 落点。
		varMenuType := map[string]string{}
		ast.Inspect(parsed[name], func(n ast.Node) bool {
			assign, ok := n.(*ast.AssignStmt)
			if !ok {
				return true
			}
			for i, lhs := range assign.Lhs {
				sel, ok := lhs.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "MenuType" {
					continue
				}
				if sym := identName(sel.X); sym != "" && i < len(assign.Rhs) {
					if mt, ok := evalMenuStr(assign.Rhs[i], strConsts); ok {
						varMenuType[sym] = mt
					}
				}
			}
			return true
		})
		ast.Inspect(parsed[name], func(n ast.Node) bool {
			var lhs, rhs ast.Expr
			if v, ok := n.(*ast.AssignStmt); ok && len(v.Lhs) == 1 && len(v.Rhs) == 1 {
				lhs, rhs = v.Lhs[0], v.Rhs[0]
			}
			if lhs != nil {
				if sym := identName(lhs); sym != "" {
					if rows := structSliceRows(rhs, intConsts, strConsts); rows != nil {
						localRows[sym] = rows
					}
				}
			}
			return true
		})
		// 每个 range 循环的菜单语境（补 MenuType / renames 重命名行），先收好。
		rangeCtxByRange := map[*ast.RangeStmt]*menuRangeCtx{}
		ast.Inspect(parsed[name], func(n ast.Node) bool {
			rs, ok := n.(*ast.RangeStmt)
			if !ok {
				return true
			}
			sym := identName(rs.Value)
			if sym == "" {
				return true
			}
			ctx := &menuRangeCtx{sym: sym}
			if ids, ok := rangeList(rs.X, intSlices); ok {
				rangeVars[sym] = ids // for _, menuID := range []int{9520, …}
			}
			ctx.menuType = menuTypeAssignedIn(rs.Body, sym, strConsts)
			ctx.rows = structSliceRows(rs.X, intConsts, strConsts)
			if ctx.rows == nil {
				if target := identName(rs.X); target != "" {
					ctx.rows = localRows[target] // range renames（局部变量）
				}
			}
			rangeCtxByRange[rs] = ctx
			return true
		})
		// 节点进出配对栈：字面量/调用借它找最近的 range 循环语境。
		var stack []ast.Node
		handledLit := map[ast.Node]bool{} // 随赋值语句处理过的字面量（补型写法）
		ast.Inspect(parsed[name], func(n ast.Node) bool {
			if n == nil {
				stack = stack[:len(stack)-1]
				return true
			}
			stack = append(stack, n)
			enclosing := func() *menuRangeCtx {
				for i := len(stack) - 1; i >= 0; i-- {
					if rs, ok := stack[i].(*ast.RangeStmt); ok {
						return rangeCtxByRange[rs]
					}
				}
				return nil
			}
			switch node := n.(type) {
			case *ast.AssignStmt:
				// page := adminmodels.SysMenu{…无 MenuType…} 后跟
				// page.ParentId, page.MenuType, … = …, "C", …
				if len(node.Lhs) == 1 && len(node.Rhs) == 1 && node.Tok == token.DEFINE {
					if lit, ok := node.Rhs[0].(*ast.CompositeLit); ok && isSysMenuType(lit.Type) && !litHasMenuType(lit) {
						if sym := identName(node.Lhs[0]); sym != "" && varMenuType[sym] != "" {
							if op, state := menuRowFromLiteral(lit, varMenuType[sym], intConsts, strConsts); state == menuRowOK {
								ops = append(ops, op)
								handledLit[lit] = true
							}
						}
					}
				}
			case *ast.CompositeLit:
				if handledLit[node] {
					break // 已随赋值语句处理，跳过
				}
				menuOpsFromComposite(node, fset, intConsts, strConsts, enclosing, &ops, t)
			case *ast.CallExpr:
				ops = append(ops, menuExecOps(node, fset, intConsts, strConsts, intSlices, rangeVars)...)
				for _, op := range menuGormUpdateOps(node, fset, intConsts, enclosing(), t) {
					ops = append(ops, op)
				}
			}
			return true
		})
	}
	return ops
}

func parseMigrationFile(t *testing.T, fset *token.FileSet, name string) *ast.File {
	t.Helper()
	file, err := parser.ParseFile(fset, name, nil, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", name, err)
	}
	return file
}

// menuTypeAssignedIn 在 range 循环体里找 `m.MenuType = "C"`（含多重赋值
// `m.ParentId, m.MenuType = …, "C"` 的按位对应），返回补上的类型。
func menuTypeAssignedIn(body *ast.BlockStmt, sym string, strs map[string]string) string {
	found := ""
	ast.Inspect(body, func(n ast.Node) bool {
		assign, ok := n.(*ast.AssignStmt)
		if !ok {
			return true
		}
		for i, lhs := range assign.Lhs {
			sel, ok := lhs.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "MenuType" || identName(sel.X) != sym {
				continue
			}
			if i < len(assign.Rhs) {
				if mt, ok := evalMenuStr(assign.Rhs[i], strs); ok {
					found = mt
				}
			}
		}
		return true
	})
	return found
}

// structSliceRows 识别匿名结构切片字面量（renames :=
// []struct{id…; title…; …}{…}），按结构体字段名解出每行的 id 与字符串
// 字段；不是这个形状就返回 nil。
func structSliceRows(expr ast.Expr, ints map[string]int, strs map[string]string) []menuRenameRow {
	lit, ok := expr.(*ast.CompositeLit)
	if !ok {
		return nil
	}
	arr, ok := lit.Type.(*ast.ArrayType)
	if !ok {
		return nil
	}
	st, ok := arr.Elt.(*ast.StructType)
	if !ok {
		return nil
	}
	var fieldNames []string
	for _, field := range st.Fields.List {
		if len(field.Names) != 1 {
			return nil
		}
		fieldNames = append(fieldNames, field.Names[0].Name)
	}
	var rows []menuRenameRow
	for _, elt := range lit.Elts {
		elem, ok := elt.(*ast.CompositeLit)
		if !ok || elem.Type != nil || len(elem.Elts) != len(fieldNames) {
			return nil // 按位置对应才认；键名混写等留给响亮报错
		}
		row := menuRenameRow{strFields: map[string]string{}}
		for i, expr := range elem.Elts {
			switch fieldNames[i] {
			case "id":
				if id, ok := evalMenuInt(expr, ints); ok {
					row.id = id
				} else {
					return nil
				}
			default:
				if s, ok := evalMenuStr(expr, strs); ok {
					row.strFields[fieldNames[i]] = s
				} else {
					return nil
				}
			}
		}
		rows = append(rows, row)
	}
	return rows
}

// ── SysMenu 组合字面量 → upsert 操作 ─────────────────────────────────

const (
	menuRowBad         = iota // 菜单行但解析不动
	menuRowNoType             // 四件套可解析、只缺 MenuType
	menuRowOK                 // 完整解析出 upsert
	menuRowPlaceholder        // 零元素空模型（upsert 助手的表占位）
)

// menuOpsFromComposite 从 SysMenu 字面量（单只）或 []adminmodels.SysMenu 切片
// 字面量的元素里提取 upsert 操作；解析不动的形状响亮报错。
func menuOpsFromComposite(lit *ast.CompositeLit, fset *token.FileSet,
	ints map[string]int, strs map[string]string, enclosing func() *menuRangeCtx, ops *[]menuOp, t *testing.T) {
	var rows []*ast.CompositeLit
	typed := false
	if isSysMenuType(lit.Type) {
		typed = true
		rows = append(rows, lit)
	} else if arr, ok := lit.Type.(*ast.ArrayType); ok && isSysMenuType(arr.Elt) {
		for _, elt := range lit.Elts {
			if eltLit, ok := elt.(*ast.CompositeLit); ok {
				rows = append(rows, eltLit) // 切片元素的 Type 为 nil
			}
		}
	}
	if len(rows) == 0 {
		return
	}
	for _, row := range rows {
		fallbackType := ""
		if !typed { // 切片元素缺 MenuType 时借所在 range 循环补型
			if ctx := enclosing(); ctx != nil {
				fallbackType = ctx.menuType
			}
		}
		op, state := menuRowFromLiteral(row, fallbackType, ints, strs)
		switch state {
		case menuRowOK:
			*ops = append(*ops, op)
		case menuRowPlaceholder: // &adminmodels.SysMenu{} 空模型占位
			if !typed {
				t.Errorf("%s: 切片元素没有 MenuName——不完整的菜单行", fset.Position(row.Pos()))
			}
		default:
			t.Errorf("%s: adminmodels.SysMenu 字面量缺 MenuId/MenuName/Title/MenuType，"+
				"或其值不是可解析的字面量/常量——新播种写法请先登记进 menu_seed_manifest_test.go 的识别口径",
				fset.Position(row.Pos()))
		}
	}
}

// litHasMenuType 报告字面量是否带 MenuType 字段（变量补型写法的判据）。
func litHasMenuType(lit *ast.CompositeLit) bool {
	for _, elt := range lit.Elts {
		if kv, ok := elt.(*ast.KeyValueExpr); ok && identName(kv.Key) == "MenuType" {
			return true
		}
	}
	return false
}

func menuRowFromLiteral(lit *ast.CompositeLit, defaultType string, ints map[string]int, strs map[string]string) (menuOp, int) {
	if len(lit.Elts) == 0 {
		return menuOp{}, menuRowPlaceholder
	}
	fields := map[string]ast.Expr{}
	hasMenuName := false
	for _, elt := range lit.Elts {
		if kv, ok := elt.(*ast.KeyValueExpr); ok {
			fields[identName(kv.Key)] = kv.Value
			if identName(kv.Key) == "MenuName" {
				hasMenuName = true
			}
		}
	}
	if !hasMenuName {
		return menuOp{}, menuRowPlaceholder
	}
	id, ok1 := evalMenuInt(fields["MenuId"], ints)
	name, ok2 := evalMenuStr(fields["MenuName"], strs)
	title, ok3 := evalMenuStr(fields["Title"], strs)
	if !ok1 || !ok2 || !ok3 {
		return menuOp{}, menuRowBad
	}
	var mtype string
	if raw, present := fields["MenuType"]; present {
		s, ok := evalMenuStr(raw, strs)
		if !ok {
			return menuOp{}, menuRowBad
		}
		mtype = s
	} else if defaultType != "" {
		mtype = defaultType // range 循环体补的类型
	} else {
		return menuOp{}, menuRowNoType
	}
	if mtype != "M" && mtype != "C" && mtype != "F" {
		panic(fmt.Sprintf("MenuType %q 不在 M/C/F（%v）", mtype, fields["MenuType"]))
	}
	return menuOp{kind: "upsert", row: menuSeedRow{Id: id, Name: name, Title: title, Type: mtype}}, menuRowOK
}

// ── 表达式求值：字面量、包内常量、常量算术、renames 行的字段 ─────────

func evalMenuInt(expr ast.Expr, consts map[string]int) (int, bool) {
	switch v := expr.(type) {
	case *ast.BasicLit:
		if v.Kind == token.INT {
			if i, err := strconv.Atoi(v.Value); err == nil {
				return i, true
			}
		}
	case *ast.Ident:
		if i, ok := consts[v.Name]; ok {
			return i, true
		}
	case *ast.ParenExpr:
		return evalMenuInt(v.X, consts)
	case *ast.BinaryExpr: // 按钮基址 + 偏移（nasubBroadcastBtnBase + 2）
		if v.Op != token.ADD && v.Op != token.SUB {
			return 0, false
		}
		x, ok1 := evalMenuInt(v.X, consts)
		y, ok2 := evalMenuInt(v.Y, consts)
		if !ok1 || !ok2 {
			return 0, false
		}
		if v.Op == token.ADD {
			return x + y, true
		}
		return x - y, true
	}
	return 0, false
}

func evalMenuStr(expr ast.Expr, consts map[string]string) (string, bool) {
	switch v := expr.(type) {
	case *ast.BasicLit:
		if v.Kind == token.STRING {
			if s, err := strconv.Unquote(v.Value); err == nil {
				return s, true
			}
		}
	case *ast.Ident:
		if s, ok := consts[v.Name]; ok {
			return s, true
		}
	case *ast.ParenExpr:
		return evalMenuStr(v.X, consts)
	}
	return "", false
}

// evalMenuRowStr 解析 renames 循环里的 r.title 这类字段引用。
func evalMenuRowStr(expr ast.Expr, row *menuRenameRow) (string, bool) {
	if sel, ok := expr.(*ast.SelectorExpr); ok && row != nil {
		if s, ok := row.strFields[sel.Sel.Name]; ok {
			return s, true
		}
	}
	return "", false
}

// evalMenuRowInt 解析 renames 循环里的 r.id。
func evalMenuRowInt(expr ast.Expr, row *menuRenameRow) (int, bool) {
	if sel, ok := expr.(*ast.SelectorExpr); ok && row != nil && sel.Sel.Name == "id" {
		return row.id, true
	}
	return 0, false
}

func identName(expr ast.Expr) string {
	if id, ok := expr.(*ast.Ident); ok {
		return id.Name
	}
	return ""
}

// intSliceLiteral 识别 []int{1, 2, 3}（元素必须全是整型字面量/常量算术）。
func intSliceLiteral(lit *ast.CompositeLit) ([]int, bool) {
	arr, ok := lit.Type.(*ast.ArrayType)
	if !ok || identName(arr.Elt) != "int" {
		return nil, false
	}
	var ids []int
	for _, elt := range lit.Elts {
		if i, ok := evalMenuInt(elt, nil); ok {
			ids = append(ids, i)
			continue
		}
		return nil, false
	}
	return ids, true
}

// rangeList 解析 range 的被遍历对象：[]int{…} 字面量或包级 []int 变量。
func rangeList(expr ast.Expr, slices map[string][]int) ([]int, bool) {
	if lit, ok := expr.(*ast.CompositeLit); ok {
		return intSliceLiteral(lit)
	}
	if id, ok := expr.(*ast.Ident); ok {
		if ids, ok := slices[id.Name]; ok {
			return ids, true
		}
	}
	return nil, false
}

// ── SysMenu 类型判断 ─────────────────────────────────────────────────

func isSysMenuType(expr ast.Expr) bool {
	sel, ok := expr.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "SysMenu" && identName(sel.X) == "adminmodels"
}

// ── Exec 原生 SQL → 删除 / 改名操作 ─────────────────────────────────

var (
	menuExecDeleteRe = regexp.MustCompile(`(?i)DELETE\s+FROM\s+sys_menu\b`)
	menuExecInsertRe = regexp.MustCompile(`(?i)INSERT\s+INTO\s+sys_menu\b`)
	menuExecUpdateRe = regexp.MustCompile(`(?i)UPDATE\s+sys_menu\b`)
	menuIdInRe       = regexp.MustCompile(`(?i)menu_id\s+IN\s*\(([^)]*)\)`)
	menuIdEqRe       = regexp.MustCompile(`(?i)menu_id\s*=\s*(\d+)`)
	menuIdPhRe       = regexp.MustCompile(`(?i)menu_id\s*=\s*\?`)
	menuIdInPhRe     = regexp.MustCompile(`(?i)menu_id\s+IN\s*\(\s*\?\s*\)`)
	menuNamePhRe     = regexp.MustCompile(`(?i)menu_name\s*=\s*\?`)
	menuSetClauseRe  = regexp.MustCompile(`(?i)UPDATE\s+sys_menu\s+SET\s+(.+)$`)
	menuTitleWordRe  = regexp.MustCompile(`\btitle\b`)
	menuTitleUpdRe   = regexp.MustCompile(`(?i)UPDATE\s+sys_menu\s+SET\s+title\s*=\s*'((?:[^']|'')*)'\s+WHERE\s+menu_id\s*=\s*(\d+)`)
)

// flattenSQL 还原字符串拼接（"a" + "b" + …）成完整 SQL 文本。
func flattenSQL(expr ast.Expr) (string, bool) {
	switch v := expr.(type) {
	case *ast.BasicLit:
		if v.Kind == token.STRING {
			if s, err := strconv.Unquote(v.Value); err == nil {
				return s, true
			}
		}
	case *ast.BinaryExpr:
		if v.Op == token.ADD {
			left, ok1 := flattenSQL(v.X)
			right, ok2 := flattenSQL(v.Y)
			return left + right, ok1 && ok2
		}
	case *ast.ParenExpr:
		return flattenSQL(v.X)
	}
	return "", false
}

// menuExecOps 处理 Exec 的原生 SQL：菜单删除/改名各归其位；sys_menu 的其他
// 写法响亮报错（宁可不通过，也不能让新词汇静默漏报）；兄弟表（sys_menu_api_
// rule、sys_role_menu）与普通表不动。占位符实参按第 N 个 ? 对应 Args[N]。
func menuExecOps(call *ast.CallExpr, fset *token.FileSet,
	ints map[string]int, strs map[string]string, slices map[string][]int, rangeVars map[string][]int) []menuOp {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Exec" || len(call.Args) == 0 {
		return nil
	}
	sql, ok := flattenSQL(call.Args[0])
	if !ok {
		return nil // 非常量 SQL：不是菜单词汇表的形状
	}
	pos := fset.Position(call.Pos()).String()
	sqlArgs := call.Args[1:]

	if menuExecInsertRe.MatchString(sql) {
		panic(fmt.Sprintf("%s: 出现原生 INSERT INTO sys_menu——菜单播种请走 SysMenu 字面量并登记口径", pos))
	}
	if menuExecUpdateRe.MatchString(sql) {
		if m := menuTitleUpdRe.FindStringSubmatch(sql); m != nil {
			id, _ := strconv.Atoi(m[2])
			return []menuOp{{kind: "rename", ids: []int{id}, title: strings.ReplaceAll(m[1], "''", "'"), where: pos}}
		}
		// 其余 UPDATE：改的是键控无关列（component/paths/…）就放行；
		// SET/WHERE 里出现 menu_name 或 title 一律响亮报错。
		if m := menuSetClauseRe.FindStringSubmatch(sql); m != nil {
			lower := strings.ToLower(m[1])
			if strings.Contains(lower, "menu_name") || menuTitleWordRe.MatchString(lower) {
				panic(fmt.Sprintf("%s: 对 sys_menu 的原生 UPDATE 改到 menu_name/title 不在识别口径内"+
					"（menu_name 不可改；title 更新请登记 title 形态）：%q", pos, sql))
			}
			return nil
		}
		panic(fmt.Sprintf("%s: 对 sys_menu 的原生 UPDATE 没有 SET 子句：%q", pos, sql))
	}
	if !menuExecDeleteRe.MatchString(sql) {
		return nil
	}

	// 删除：内联 id 列表 / 内联单 id / 占位符 + 实参。
	if m := menuIdInRe.FindStringSubmatch(sql); m != nil && !strings.Contains(m[1], "?") {
		var ids []int
		for _, part := range strings.Split(m[1], ",") {
			if i, err := strconv.Atoi(strings.TrimSpace(part)); err == nil {
				ids = append(ids, i)
			}
		}
		if len(ids) > 0 {
			return []menuOp{{kind: "deleteIds", ids: ids, where: pos}}
		}
		panic(fmt.Sprintf("%s: menu_id IN (…) 列表解析不出整型 id：%q", pos, m[1]))
	}
	if m := menuIdEqRe.FindStringSubmatch(sql); m != nil {
		id, _ := strconv.Atoi(m[1])
		return []menuOp{{kind: "deleteIds", ids: []int{id}, where: pos}}
	}
	if (menuIdInPhRe.MatchString(sql) || menuIdPhRe.MatchString(sql)) && len(sqlArgs) == 1 {
		if ids, ok := menuDeleteIdsArg(sqlArgs[0], ints, slices, rangeVars); ok {
			return []menuOp{{kind: "deleteIds", ids: ids, where: pos}}
		}
		panic(fmt.Sprintf("%s: 删除实参 %T 不是可解析的 id（字面量/常量/[]int 变量/range 循环变量）", pos, sqlArgs[0]))
	}
	if menuNamePhRe.MatchString(sql) && len(sqlArgs) == 1 {
		if name, ok := evalMenuStr(sqlArgs[0], strs); ok {
			return []menuOp{{kind: "deleteNames", names: []string{name}, where: pos}}
		}
		panic(fmt.Sprintf("%s: menu_name 删除实参 %T 不是字符串字面量/常量", pos, sqlArgs[0]))
	}
	panic(fmt.Sprintf("%s: 对 sys_menu 的 DELETE 不在识别口径内：%q", pos, sql))
}

// menuDeleteIdsArg 解析占位符删除的实参：整型字面量、常量、[]int 变量、
// range 循环变量（后两者的元素都是 id）。
func menuDeleteIdsArg(expr ast.Expr, ints map[string]int, slices map[string][]int, rangeVars map[string][]int) ([]int, bool) {
	switch v := expr.(type) {
	case *ast.BasicLit:
		if v.Kind == token.INT {
			if i, err := strconv.Atoi(v.Value); err == nil {
				return []int{i}, true
			}
		}
	case *ast.Ident:
		if i, ok := ints[v.Name]; ok {
			return []int{i}, true
		}
		if ids, ok := slices[v.Name]; ok {
			return ids, true
		}
		if ids, ok := rangeVars[v.Name]; ok {
			return ids, true
		}
	case *ast.ParenExpr:
		return menuDeleteIdsArg(v.X, ints, slices, rangeVars)
	}
	return nil, false
}

// ── gorm 链更新：Model(&adminmodels.SysMenu{}).… ────────────────────

// menuGormUpdateOps 处理 Model(SysMenu) 链上的更新：
//   - Update("title", …)：字面量/常量值，或 renames 行的字段引用（按行展开）；
//   - Updates(map{…})：不含 title/menu_name 的键（icon/parent_id/paths…）忽略；
//     含 "title" 的键按 renames 行展开成逐行改名；
//   - menu_name 出现在任何键里：报错（menu_name 不可改，删旧建新）；
//   - 其他无法解析的 title 形态：报错（响亮失败，先登记口径）。
//
// 非 SysMenu 表的 Update/Updates 返回空、false。
func menuGormUpdateOps(call *ast.CallExpr, fset *token.FileSet,
	ints map[string]int, ctx *menuRangeCtx, t *testing.T) []menuOp {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return nil
	}
	switch sel.Sel.Name {
	case "Update", "Updates":
	default:
		return nil
	}
	// 沿调用链找 Model(&adminmodels.SysMenu{})，顺带收 Where。
	onMenu := false
	whereCall := (*ast.CallExpr)(nil)
	cur := call.Fun
	for {
		outer, ok := cur.(*ast.SelectorExpr)
		if !ok {
			break
		}
		ce, ok := outer.X.(*ast.CallExpr)
		if !ok {
			break
		}
		if inner, ok := ce.Fun.(*ast.SelectorExpr); ok {
			switch inner.Sel.Name {
			case "Model":
				if len(ce.Args) == 1 && menuModelArg(ce.Args[0]) {
					onMenu = true
				}
			case "Where":
				whereCall = ce
			}
		}
		cur = ce.Fun
	}
	if !onMenu {
		return nil // 其他表的 Update/Updates，不管
	}
	pos := fset.Position(call.Pos()).String()
	rows := []*menuRenameRow{}
	if ctx != nil {
		for i := range ctx.rows {
			rows = append(rows, &ctx.rows[i])
		}
	}

	// Where("menu_id = ?", <id>)：id 是字面量/常量，或 renames 行的 r.id。
	whereId := func(row *menuRenameRow) (int, bool) {
		if whereCall == nil || len(whereCall.Args) != 2 {
			return 0, false
		}
		cond, ok := flattenSQL(whereCall.Args[0])
		if !ok || !menuIdPhRe.MatchString(cond) {
			return 0, false
		}
		if id, ok := evalMenuInt(whereCall.Args[1], ints); ok {
			return id, true
		}
		return evalMenuRowInt(whereCall.Args[1], row)
	}

	switch sel.Sel.Name {
	case "Update":
		if len(call.Args) != 2 {
			t.Errorf("%s: 对 sys_menu 的 gorm Update 不在识别口径内", pos)
			return nil
		}
		column, ok := evalMenuStr(call.Args[0], nil)
		if !ok {
			t.Errorf("%s: gorm Update 的列名不是字面量", pos)
			return nil
		}
		if column != "title" && column != "menu_name" {
			return nil // icon/paths/parent_id 等键控无关列，忽略
		}
		return menuColumnUpdateOps(column, call.Args[1], whereId, rows, pos, t)

	case "Updates":
		if len(call.Args) != 1 {
			t.Errorf("%s: 对 sys_menu 的 gorm Updates 不在识别口径内（只认 map 形态）", pos)
			return nil
		}
		keys, ok := updatesMapEntries(call.Args[0])
		if !ok {
			t.Errorf("%s: gorm Updates 的实参不是 map[string]interface{}{…} 字面量", pos)
			return nil
		}
		nameExpr, hasName := keys["menu_name"]
		titleExpr, hasTitle := keys["title"]
		if !hasName && !hasTitle {
			return nil // icon/parent_id/paths/… 键控无关，整包忽略
		}
		// 字面量能整体解析就单发；否则必须处于 renames 循环里按行展开。
		if (!hasName || menuLit(nameExpr)) && (!hasTitle || menuLit(titleExpr)) {
			id, ok := whereId(nil)
			if !ok {
				t.Errorf("%s: Updates 的 WHERE id 解析不了", pos)
				return nil
			}
			op := menuOp{kind: "renameName", ids: []int{id}, where: pos}
			if hasName {
				op.name, _ = evalMenuStr(nameExpr, nil)
			}
			if hasTitle {
				op.title, _ = evalMenuStr(titleExpr, nil)
			}
			return []menuOp{op}
		}
		if len(rows) == 0 {
			t.Errorf("%s: Updates 的 menu_name/title 值不是字面量/常量，也不在 renames 循环里——"+
				"新写法请先登记进 menu_seed_manifest_test.go 的识别口径", pos)
			return nil
		}
		var ops []menuOp
		for _, row := range rows {
			op := menuOp{kind: "renameName", ids: []int{}, where: pos}
			if hasName {
				s, ok := evalMenuRowStr(nameExpr, row)
				if !ok {
					t.Errorf("%s: Updates 的 menu_name 值解析不了", pos)
					return nil
				}
				op.name = s
			}
			if hasTitle {
				s, ok := evalMenuRowStr(titleExpr, row)
				if !ok {
					t.Errorf("%s: Updates 的 title 值解析不了", pos)
					return nil
				}
				op.title = s
			}
			id, ok := whereId(row)
			if !ok {
				t.Errorf("%s: Updates 的 WHERE id 解析不了", pos)
				return nil
			}
			op.ids = []int{id}
			ops = append(ops, op)
		}
		return ops
	}
	return nil
}

// menuLit 报告表达式是否可直接按字面量/常量求值（用于选择单发还是按行展开）。
func menuLit(expr ast.Expr) bool {
	_, ok := evalMenuStr(expr, nil)
	return ok
}

// menuColumnUpdateOps 是 gorm 单列 Update("menu_name"|"title", 值) 的公共
// 出口：字面量/常量值单发；renames 行的字段引用按行展开成 renameName/rename。
func menuColumnUpdateOps(column string, valueExpr ast.Expr,
	whereId func(*menuRenameRow) (int, bool), rows []*menuRenameRow, pos string, t *testing.T) []menuOp {
	kind := "rename" // title：menu_name 不动
	if column == "menu_name" {
		kind = "renameName"
	}
	if value, ok := evalMenuStr(valueExpr, nil); ok {
		id, ok := whereId(nil)
		if !ok {
			t.Errorf("%s: Update(%q) 的 WHERE id 解析不了", pos, column)
			return nil
		}
		op := menuOp{kind: kind, ids: []int{id}, where: pos}
		if column == "title" {
			op.title = value
		} else {
			op.name = value
		}
		return []menuOp{op}
	}
	if len(rows) == 0 {
		t.Errorf("%s: Update(%q) 的值不是字面量/常量，也不在 renames 循环里——"+
			"新写法请先登记进 menu_seed_manifest_test.go 的识别口径", pos, column)
		return nil
	}
	var ops []menuOp
	for _, row := range rows {
		value, ok := evalMenuRowStr(valueExpr, row)
		if !ok {
			t.Errorf("%s: Update(%q) 的值解析不了（renames 行缺该字段？）", pos, column)
			return nil
		}
		id, ok := whereId(row)
		if !ok {
			t.Errorf("%s: Update(%q) 的 WHERE id 解析不了", pos, column)
			return nil
		}
		op := menuOp{kind: kind, ids: []int{id}, where: pos}
		if column == "title" {
			op.title = value
		} else {
			op.name = value
		}
		ops = append(ops, op)
	}
	return ops
}

// updatesMapEntries 解析 map[string]interface{}{…} 字面量为 键名 → 值表达式。
func updatesMapEntries(expr ast.Expr) (map[string]ast.Expr, bool) {
	lit, ok := expr.(*ast.CompositeLit)
	if !ok {
		return nil, false
	}
	if mt, ok := lit.Type.(*ast.MapType); !ok || identName(mt.Key) != "string" {
		return nil, false
	}
	entries := map[string]ast.Expr{}
	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			return nil, false
		}
		key, ok := evalMenuStr(kv.Key, nil)
		if !ok {
			return nil, false
		}
		entries[key] = kv.Value
	}
	return entries, true
}

// menuModelArg 报告实参是否是（指向）adminmodels.SysMenu 的组合字面量。
func menuModelArg(expr ast.Expr) bool {
	if u, ok := expr.(*ast.UnaryExpr); ok && u.Op == token.AND {
		expr = u.X
	}
	lit, ok := expr.(*ast.CompositeLit)
	return ok && isSysMenuType(lit.Type)
}
