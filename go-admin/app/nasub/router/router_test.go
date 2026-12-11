package router

import (
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"
)

// The nasub routers are mounted on a scratch engine the way the process mounts
// them, so these tests read the real route table instead of a hand-kept copy
// of its shapes. The JWT middleware is a stand-in that only knows how to
// refuse: how it authenticates is the framework's business, what matters here
// is that it runs first on every route that is meant to sit behind a login.

// anonymousRoutes take no token on purpose. nasub 目前只有播报，没有匿名
// 路由——凡是能不带 token 应答的路由都是没挂链的。
var anonymousRoutes = []string{}

func refusingAuth() *jwt.GinJWTMiddleware {
	return &jwt.GinJWTMiddleware{
		TokenLookup:           "header: Authorization",
		HTTPStatusMessageFunc: func(error, *gin.Context) string { return "no token" },
		Unauthorized: func(c *gin.Context, code int, message string) {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"code": code, "message": message})
		},
	}
}

func mountRouters(t *testing.T) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	noCheckRoleRouter(r)
	checkRoleRouter(r, refusingAuth())
	return r
}

func mountedRoutes(r *gin.Engine) []string {
	out := make([]string, 0, len(r.Routes()))
	for _, ri := range r.Routes() {
		out = append(out, ri.Method+" "+ri.Path)
	}
	sort.Strings(out)
	return out
}

var pathParam = regexp.MustCompile(`:[A-Za-z_]+`)

// TestMountedRoutesAreTheKnownOnes pins the table. A route nobody added here
// on purpose is a route nobody reviewed: adding one means adding its sys_api
// seed and its role grants in the same change, and this is where that gets
// noticed. Mounting for real also keeps the original check — gin panics on a
// tree conflict (a static segment beside a parameter at the same level).
func TestMountedRoutesAreTheKnownOnes(t *testing.T) {
	got := mountedRoutes(mountRouters(t))
	want := []string{
		"DELETE /api/v1/nasub/broadcasts/:id",
		"GET /api/v1/nasub/admin/anomalies",
		"GET /api/v1/nasub/admin/channels",
		"GET /api/v1/nasub/admin/keys",
		"GET /api/v1/nasub/admin/keys/:submitId/channels",
		"GET /api/v1/nasub/admin/keys/:submitId/logs",
		"GET /api/v1/nasub/admin/keys/channel-test/status",
		"GET /api/v1/nasub/admin/logs",
		"GET /api/v1/nasub/admin/lost-channels",
		"GET /api/v1/nasub/board",
		"GET /api/v1/nasub/broadcasts",
		"GET /api/v1/nasub/broadcasts/active",
		"GET /api/v1/nasub/channel-type-options",
		"GET /api/v1/nasub/channel-types",
		"GET /api/v1/nasub/discount-groups",
		"GET /api/v1/nasub/discount-groups/:id/details",
		"GET /api/v1/nasub/keys",
		"GET /api/v1/nasub/keys/:submitId/channels",
		"GET /api/v1/nasub/keys/:submitId/logs",
		"GET /api/v1/nasub/keys/channel-test/status",
		"GET /api/v1/nasub/model-configs",
		"GET /api/v1/nasub/portal/family",
		"GET /api/v1/nasub/portal/logs",
		"GET /api/v1/nasub/portal/logs/mine",
		"GET /api/v1/nasub/portal/settlements",
		"GET /api/v1/nasub/portal/settlements/:id/items",
		"GET /api/v1/nasub/portal/settlements/:id/usages",
		"GET /api/v1/nasub/portal/sub-suppliers",
		"GET /api/v1/nasub/settlements",
		"GET /api/v1/nasub/settlements/:id/items",
		"GET /api/v1/nasub/settlements/:id/usages",
		"GET /api/v1/nasub/settlements/orders",
		"GET /api/v1/nasub/settlements/orders/:id",
		"GET /api/v1/nasub/sites",
		"GET /api/v1/nasub/sites/:id/groups",
		"GET /api/v1/nasub/sites/:id/models",
		"GET /api/v1/nasub/sites/:id/push-rules",
		"GET /api/v1/nasub/sites/:id/test/status",
		"GET /api/v1/nasub/sub-suppliers",
		"GET /api/v1/nasub/suppliers",
		"GET /api/v1/nasub/suppliers/:id/settlements",
		"GET /api/v1/nasub/upload-options",
		"POST /api/v1/nasub/admin/channels/status",
		"POST /api/v1/nasub/admin/keys/channel-test",
		"POST /api/v1/nasub/admin/keys/channel-test/start",
		"POST /api/v1/nasub/admin/keys/status",
		"POST /api/v1/nasub/broadcasts",
		"POST /api/v1/nasub/broadcasts/:id/status",
		"POST /api/v1/nasub/channel-types",
		"POST /api/v1/nasub/channel-types/:id/status",
		"POST /api/v1/nasub/discount-groups",
		"POST /api/v1/nasub/discount-groups/:id/status",
		"POST /api/v1/nasub/keys",
		"POST /api/v1/nasub/keys/channel-test",
		"POST /api/v1/nasub/keys/channel-test/start",
		"POST /api/v1/nasub/keys/status",
		"POST /api/v1/nasub/model-configs",
		"POST /api/v1/nasub/model-configs/status",
		"POST /api/v1/nasub/portal/sub-suppliers",
		"POST /api/v1/nasub/portal/sub-suppliers/:id/status",
		"POST /api/v1/nasub/settlements/recompute",
		"POST /api/v1/nasub/settlements/settle",
		"POST /api/v1/nasub/sites",
		"POST /api/v1/nasub/sites/:id/log-backfill",
		"POST /api/v1/nasub/sites/:id/push-rules",
		"POST /api/v1/nasub/sites/:id/push-rules/status",
		"POST /api/v1/nasub/sites/:id/status",
		"POST /api/v1/nasub/sites/:id/test",
		"POST /api/v1/nasub/sub-suppliers/:id/status",
		"POST /api/v1/nasub/suppliers",
		"POST /api/v1/nasub/suppliers/:id/status",

		"PUT /api/v1/nasub/broadcasts/:id",
		"PUT /api/v1/nasub/channel-types/:id",
		"PUT /api/v1/nasub/discount-groups/:id",
		"PUT /api/v1/nasub/discount-groups/:id/details",
		"PUT /api/v1/nasub/keys/content",
		"PUT /api/v1/nasub/portal/sub-suppliers/:id",
		"PUT /api/v1/nasub/settlements/orders/:id",
		"PUT /api/v1/nasub/sites/:id",
		"PUT /api/v1/nasub/sites/:id/push-rules/:rid",
		"PUT /api/v1/nasub/sub-suppliers/:id",
		"PUT /api/v1/nasub/suppliers/:id",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("mounted routes changed:\n got %s\nwant %s", strings.Join(got, "\n     "), strings.Join(want, "\n     "))
	}
}

// TestEveryPrivateRouteRefusesATokenlessRequest walks the mounted table with
// no Authorization header: a route that answers anything but 401 is reachable
// without the login, whatever its router file intended.
func TestEveryPrivateRouteRefusesATokenlessRequest(t *testing.T) {
	r := mountRouters(t)
	anonymous := map[string]bool{}
	for _, k := range anonymousRoutes {
		anonymous[k] = true
	}
	sawAnonymous := map[string]bool{}
	for _, ri := range r.Routes() {
		key := ri.Method + " " + ri.Path
		if anonymous[key] {
			sawAnonymous[key] = true
			continue
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(ri.Method, pathParam.ReplaceAllString(ri.Path, "1"), nil))
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s answered %d without a token, want 401", key, w.Code)
		}
	}
	for _, k := range anonymousRoutes {
		if !sawAnonymous[k] {
			t.Errorf("%s is listed as anonymous but is not mounted — drop it from the list", k)
		}
	}
}

// notSeenInSeedText are mounted private routes the text check below cannot
// vouch for, each with its reason. An entry here is a statement somebody makes
// on purpose — that is the point of the list.
var notSeenInSeedText = map[string]string{}

// TestEveryPrivateRouteIsRegisteredAsAnApi: a route without a sys_api row
// cannot be granted to any role (the role page lists sys_api), so it works for
// the exempt admin account alone. The check is textual — the path has to occur
// in a migration — which is why paths built from constants are excused above
// rather than resolved.
func TestEveryPrivateRouteIsRegisteredAsAnApi(t *testing.T) {
	// app/nasub/router → go-admin
	dir := filepath.Join("..", "..", "..", "cmd", "migrate", "migration", "version")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var corpus strings.Builder
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		corpus.Write(b)
	}
	anonymous := map[string]bool{}
	for _, k := range anonymousRoutes {
		anonymous[k] = true
	}
	mounted := map[string]bool{}
	for _, key := range mountedRoutes(mountRouters(t)) {
		mounted[key] = true
		if anonymous[key] || notSeenInSeedText[key] != "" {
			continue
		}
		if !strings.Contains(corpus.String(), strings.SplitN(key, " ", 2)[1]) {
			t.Errorf("%s is mounted but no migration registers it as a sys_api — add the seed (and the role grants it needs) in the same change", key)
		}
	}
	for key := range notSeenInSeedText {
		if !mounted[key] {
			t.Errorf("%s is excused but no longer mounted — drop the excuse", key)
		}
	}
}

func sentinel(c *gin.Context) {}

func handlerNames(chain gin.HandlersChain) []string {
	out := make([]string, 0, len(chain))
	for _, h := range chain {
		out = append(out, runtime.FuncForPC(reflect.ValueOf(h).Pointer()).Name())
	}
	return out
}

// TestNewGroupRunsTheSharedLinksFirst is the other half of the guarantee
// above: the helper puts the JWT and the role check ahead of the group's own
// guards, in that order, whatever guards a file passes.
func TestNewGroupRunsTheSharedLinksFirst(t *testing.T) {
	gin.SetMode(gin.TestMode)
	g := newGroup(gin.New().Group("/api/v1"), refusingAuth(), "/nasub/x", sentinel)
	got := handlerNames(g.Handlers)
	want := []string{"GinJWTMiddleware).MiddlewareFunc", "middleware.AuthCheckRole", "router.sentinel"}
	if len(got) != len(want) {
		t.Fatalf("chain = %v, want %d links", got, len(want))
	}
	for i := range want {
		if !strings.Contains(got[i], want[i]) {
			t.Errorf("link %d = %s, want it to be %s", i, got[i], want[i])
		}
	}
}

// mayOpenAGroup names the functions allowed to call .Group on a router group:
// the helper, the two functions that build the /api/v1 group, and the routers
// of the anonymous routes. A new router file that spells out its own chain —
// or forgets it — has to come off this list.
var mayOpenAGroup = map[string]bool{
	"newGroup":          true,
	"noCheckRoleRouter": true,
	"checkRoleRouter":   true,
}

// TestOnlyTheHelperOpensAGroup reads the package's own source: every .Group
// call has to sit in a function on mayOpenAGroup. That is what makes "every
// role-checked group goes through newGroup" a checked fact rather than a
// convention.
func TestOnlyTheHelperOpensAGroup(t *testing.T) {
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, ".", func(fi os.FileInfo) bool { return !strings.HasSuffix(fi.Name(), "_test.go") }, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(pkgs) != 1 {
		t.Fatalf("parsed %d packages in the router directory, want 1", len(pkgs))
	}
	saw := map[string]bool{}
	for _, pkg := range pkgs {
		for name, f := range pkg.Files {
			for _, decl := range f.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					call, ok := n.(*ast.CallExpr)
					if !ok {
						return true
					}
					sel, ok := call.Fun.(*ast.SelectorExpr)
					if !ok || sel.Sel.Name != "Group" {
						return true
					}
					if !mayOpenAGroup[fn.Name.Name] {
						t.Errorf("%s: %s opens a router group itself; route it through newGroup", name, fn.Name.Name)
					}
					saw[fn.Name.Name] = true
					return true
				})
			}
		}
	}
	if !saw["newGroup"] {
		t.Error("newGroup no longer opens a group — the helper changed, revisit this test")
	}
}
