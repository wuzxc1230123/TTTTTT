package router

import (
	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"

	"go-admin/common/middleware"
)

// newGroup opens a role-checked nasub router group: the JWT first, then the
// role check, then this group's own guards in the order given. Every nasub
// route that sits behind a login starts here — the two shared links used to be
// spelled out in each router file, and a guard missing from one of seventeen
// copies stays invisible until the identity it was meant to stop calls the
// route. A file now names only what makes its group different:
//
//	nasubmw.SupplierGuard()   后台组：供应商一律 403
//	nasubmw.ActiveGuard()     工作台组：停用账号一律拒绝
//	nasubmw.WorkbenchGuard()  工作台组：没有工作台身份的账号一律拒绝
//	nasubmw.Audit()           会写的组：非 GET 请求审计留痕
//
// TestOnlyTheHelperOpensAGroup keeps the direct v1.Group calls to the two
// anonymous groups (ping, pool dialects).
func newGroup(v1 *gin.RouterGroup, auth *jwt.GinJWTMiddleware, path string, guards ...gin.HandlerFunc) *gin.RouterGroup {
	g := v1.Group(path)
	g.Use(auth.MiddlewareFunc(), middleware.AuthCheckRole())
	g.Use(guards...)
	return g
}
