package version

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

// TestEveryMigrationAddColumnFieldResolves guards the fresh-empty-database
// migration chain against a failure class that has killed it three times:
// a migration calling Migrator().AddColumn (or RenameColumn) on a runtime
// model field the model no longer has. Live databases have the version row
// recorded and skip the migration; a fresh database creates the table from
// the current schema, so the HasColumn guard passes, AddColumn resolves the
// field against the CURRENT model, fails with "failed to look up field with
// name: X", and the chain dies on every cold start (Template.SettleRate was
// the third; Template.TestModel and the Pool.LoginSession guard were the
// first two). The fix each time is a legacy snapshot struct
// (legacyChannelSettleRate, legacyTemplateSettleRate) - this test makes the
// class fail CI instead of a cold deploy.
//
// HasColumn and DropColumn are deliberately not checked: they fall back to
// information_schema lookups by DB column name and behave correctly when the
// field is gone from the model, provided the caller passes the DB name.
func TestEveryMigrationAddColumnFieldResolves(t *testing.T) {
	root := repoRoot(t)
	const module = "go-admin"

	// Migration dirs that can hold AddColumn calls: version/ plus the
	// version-local/ overlay (empty today, kept for when it is not).
	var migrationDirs []string
	for _, d := range []string{"cmd/migrate/migration/version", "cmd/migrate/migration/version-local"} {
		if _, err := os.Stat(filepath.Join(root, d)); err == nil {
			migrationDirs = append(migrationDirs, d)
		}
	}

	// struct name -> set of names LookUpField resolves on it: the Go field
	// name and the gorm column (explicit tag or the default snake case).
	type modelIndex map[string]map[string]bool
	index := map[string]modelIndex{}
	modelIndexFor := func(relDir string) modelIndex {
		if m, ok := index[relDir]; ok {
			return m
		}
		m := modelIndex{}
		entries, err := os.ReadDir(filepath.Join(root, relDir))
		if err != nil {
			index[relDir] = m
			return m
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
				continue
			}
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, filepath.Join(root, relDir, e.Name()), nil, 0)
			if err != nil {
				continue
			}
			ast.Inspect(f, func(n ast.Node) bool {
				ts, ok := n.(*ast.TypeSpec)
				if !ok {
					return true
				}
				st, ok := ts.Type.(*ast.StructType)
				if !ok {
					return true
				}
				names := m[ts.Name.Name]
				if names == nil {
					names = map[string]bool{}
					m[ts.Name.Name] = names
				}
				for _, field := range st.Fields.List {
					if len(field.Names) == 0 {
						continue // embedded, not a named column
					}
					names[field.Names[0].Name] = true
					// LookUpField matches the Go name and the DB column: the
					// explicit column: tag if present, else default snake case.
					if col := gormColumnTag(field); col != "" {
						names[col] = true
					} else {
						names[toSnake(field.Names[0].Name)] = true
					}
				}
				return true
			})
		}
		index[relDir] = m
		return m
	}

	checks := 0
	// Calls are resolved per-file: the import alias map is a property of the
	// file, and a same-package struct resolves against the declaring dir.
	for _, dir := range migrationDirs {
		migrations := modelIndexFor(dir) // same-package structs (legacy snapshots)
		for _, path := range goFilesIn(t, filepath.Join(root, dir)) {
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				t.Fatalf("parse %s: %v", path, err)
			}
			aliases := map[string]string{} // local package name -> import path
			for _, imp := range f.Imports {
				ipath, err := strconv.Unquote(imp.Path.Value)
				if err != nil {
					continue
				}
				local := ipath[strings.LastIndex(ipath, "/")+1:]
				if imp.Name != nil {
					local = imp.Name.Name
				}
				aliases[local] = ipath
			}

			ast.Inspect(f, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				// RenameColumn is checked the same way: its old/new names are
				// field names, covered by the fieldArgs loop below.
				if sel.Sel.Name != "AddColumn" && sel.Sel.Name != "RenameColumn" {
					return true
				}
				// args[0] must be &pkg.Type{} / &Type{}; anything else we
				// cannot resolve statically and simply skip.
				unary, ok := call.Args[0].(*ast.UnaryExpr)
				if !ok || unary.Op != token.AND {
					return true
				}
				lit, ok := unary.X.(*ast.CompositeLit)
				if !ok {
					return true
				}
				pos := fset.Position(call.Pos())

				var relPkg, typeName string
				switch ty := lit.Type.(type) {
				case *ast.SelectorExpr:
					id, ok := ty.X.(*ast.Ident)
					if !ok {
						return true
					}
					relPkg = strings.TrimPrefix(aliases[id.Name], module)
					typeName = ty.Sel.Name
				case *ast.Ident:
					typeName = ty.Name // same package (legacy snapshots)
				default:
					return true
				}

				var names map[string]bool
				if relPkg != "" {
					names = modelIndexFor(relPkg)[typeName]
				} else {
					names = migrations[typeName]
				}
				if names == nil {
					t.Errorf("%s:%d: %s(&%s{}) references a struct that no longer exists anywhere this test can see",
						path, pos.Line, sel.Sel.Name, typeName)
					return true
				}

				// AddColumn(value, field); RenameColumn(value, old, new).
				for _, arg := range call.Args[1:] {
					str, ok := arg.(*ast.BasicLit)
					if !ok || str.Kind != token.STRING {
						continue // non-literal name, cannot verify statically
					}
					field, err := strconv.Unquote(str.Value)
					if err != nil {
						continue
					}
					checks++
					if !names[field] {
						t.Errorf("%s:%d: %s(&%s{}, %q): field %q no longer exists on the current model -\n"+
							"    a fresh empty database passes the HasColumn guard and then the chain dies with\n"+
							"    \"failed to look up field with name: %s\"; snapshot the legacy column in a local\n"+
							"    struct instead (see legacyChannelSettleRate / legacyTemplateSettleRate)",
							path, pos.Line, sel.Sel.Name, typeName, field, field, field)
					}
				}
				return true
			})
		}
	}

	// Floor guard: if the walker stops finding calls it is broken, not clean.
	if checks < 5 {
		t.Fatalf("found only %d AddColumn/RenameColumn field checks; the scan is broken, not the code", checks)
	}
}

func goFilesIn(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".go") && !strings.HasSuffix(e.Name(), "_test.go") {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	return out
}

// gormColumnTag returns the column: value of a field's gorm struct tag, if any.
func gormColumnTag(field *ast.Field) string {
	if field.Tag == nil {
		return ""
	}
	tag := reflect.StructTag(field.Tag.Value).Get("gorm")
	for _, part := range strings.Split(tag, ";") {
		if strings.HasPrefix(part, "column:") {
			return strings.TrimPrefix(part, "column:")
		}
	}
	return ""
}

// toSnake mirrors gorm's default column naming closely enough for the names
// migrations pass in: runs of capitals stay one unit (UserID -> user_id).
func toSnake(name string) string {
	var b strings.Builder
	runes := []rune(name)
	for i, r := range runes {
		if unicode.IsUpper(r) {
			prevLower := i > 0 && !unicode.IsUpper(runes[i-1])
			nextLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])
			if i > 0 && (prevLower || nextLower) {
				b.WriteByte('_')
			}
			b.WriteRune(unicode.ToLower(r))
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}
