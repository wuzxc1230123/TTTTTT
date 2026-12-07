// Package middleware holds the module's own gin middlewares: the hard
// boundary between the supplier workspace and the backend, and the audit
// trail of sensitive actions.
package middleware

import (
	"github.com/gin-gonic/gin"
	"github.com/go-admin-team/go-admin-core/v2/jwtauth/user"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/audit"
)

// supplierKey is the gin context slot carrying "this caller has a supplier
// profile" once anyone has looked — apis.nasubCaller reads it back instead of
// running the same indexed COUNT a second time per request.
const supplierKey = "nasub.supplier"

// SupplierGuard is the backend's hard boundary (design doc D12/v1.4): a
// caller with a supplier profile is refused on every backend management API,
// whatever their role or Casbin grants happen to say — the judgement is the
// profile row, not a role name. The two outer layers (menu filtering, Casbin)
// are configuration; this one is not, which is why it exists: a
// misconfiguration must not hand a supplier the pools or the users.
func SupplierGuard() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := user.GetUserId(c)
		if id == 0 {
			c.Next() // no identity of ours: JWT and Casbin answer first
			return
		}
		supplier, err := IsSupplier(c, id)
		if err != nil {
			c.AbortWithStatusJSON(200, gin.H{"code": 500, "msg": "数据库连接获取失败", "status": "error"})
			return
		}
		if !supplier {
			c.Next()
			return
		}
		// The refusal is audited with the route asked for; the caller learns
		// only the fixed text (user.backend_forbidden, design doc §4.8).
		_ = audit.Write(c.Request.Context(), runtime.Orm(), audit.Record{
			ActorID: id, ActorName: user.GetUserName(c), Action: "user.backend_forbidden",
			Target: "route", TargetID: c.FullPath(), Success: false,
			Detail: audit.Detail{"http_method": c.Request.Method, "ip": c.ClientIP()},
		})
		c.AbortWithStatusJSON(200, gin.H{"code": 403, "msg": "供应商账号仅可使用供应商工作台", "status": "error"})
	}
}

// WorkbenchGuard is SupplierGuard's other face, for the routes the workbench
// and the backend share (the channel routes): an account wearing a workspace
// role must carry the supplier profile that goes with it — the role is
// configuration, the profile is the fact. UnmakeSupplier clears the role with
// the profile, but a token signed before that keeps carrying the role key for
// the rest of its life (JWT claims are copied verbatim on sliding renewal): it
// still passes Casbin's onboarding allowlist, while resolveOwner reads a
// profile-less account as an admin's own key — so the channels it onboards are
// never billed. The refusal is audited with the route asked for; the caller
// learns only the fixed text.
func WorkbenchGuard() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := user.GetUserId(c)
		if id == 0 || !models.IsWorkbenchRole(user.GetRoleName(c)) {
			c.Next() // not a workspace account: JWT and Casbin answer first
			return
		}
		supplier, err := IsSupplier(c, id)
		if err != nil {
			c.AbortWithStatusJSON(200, gin.H{"code": 500, "msg": "数据库连接获取失败", "status": "error"})
			return
		}
		if supplier {
			c.Next()
			return
		}
		if orm := runtime.Orm(); orm != nil {
			_ = audit.Write(c.Request.Context(), orm, audit.Record{
				ActorID: id, ActorName: user.GetUserName(c), Action: "user.workspace_without_profile",
				Target: "route", TargetID: c.FullPath(), Success: false,
				Detail: audit.Detail{"http_method": c.Request.Method, "ip": c.ClientIP()},
			})
		}
		c.AbortWithStatusJSON(200, gin.H{"code": 403, "msg": "该账号的供应商身份未生效或已取消，请联系管理员", "status": "error"})
	}
}

// IsSupplier answers whether the user has a supplier profile, caching the
// one COUNT on the gin context for the rest of the request.
func IsSupplier(c *gin.Context, id int) (bool, error) {
	if v, ok := c.Get(supplierKey); ok {
		return v.(bool), nil
	}
	var n int64
	if err := runtime.Orm().Model(&models.PortalProfile{}).Where("user_id = ?", id).Count(&n).Error; err != nil {
		return false, err
	}
	supplier := n > 0
	c.Set(supplierKey, supplier)
	return supplier, nil
}
