package middleware

import (
	"github.com/gin-gonic/gin"
	"github.com/go-admin-team/go-admin-core/v2/jwtauth/user"

	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/accountstate"
	"go-admin/app/nasub/service/audit"
)

// activeKey is the gin context slot caching "this caller's account is active"
// for the request, so several guards on one route do not re-run the lookup.
const activeKey = "nasub.account_active"

// ActiveGuard refuses accounts whose sys_user.status is not '2' (the login
// query reads exactly this column, so a disabled account cannot sign in —
// but JWT has no revocation and sliding renewal keeps an already-signed token
// alive indefinitely). Mounted on every route a supplier account can reach:
// a disabled supplier with a live session gets a fixed 403 text and an audit
// row, the same shape SupplierGuard answers with. Admins carry status '2' and
// pass untouched.
//
// The status is read on every request, so a disable takes effect at once.
// When the database cannot answer, the last readable conclusion stands
// (service/accountstate) — a disabled account stays out through a database
// failure — and only an account with no conclusion on record goes through.
func ActiveGuard() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := user.GetUserId(c)
		if id == 0 {
			c.Next() // no identity of ours: JWT and Casbin answer first
			return
		}
		if v, ok := c.Get(activeKey); ok {
			if active, _ := v.(bool); active {
				c.Next()
				return
			}
			refuseInactive(c, id)
			return
		}
		orm := runtime.Orm()
		if orm == nil {
			c.Next()
			return
		}
		var n int64
		if err := orm.WithContext(c.Request.Context()).Raw(
			"SELECT COUNT(*) FROM sys_user WHERE user_id = ? AND status = '2'", id).Scan(&n).Error; err != nil {
			// The database cannot answer. That must not lock every supplier
			// out — but it must not let a disabled account in either: the
			// last readable conclusion stands (the guard remembers each one,
			// and so does the status flip itself). Only an account with no
			// conclusion goes through, exactly as before.
			if active, ok := accountstate.Last(id); ok && !active {
				c.Set(activeKey, false)
				refuseInactive(c, id)
				return
			}
			c.Set(activeKey, true)
			c.Next()
			return
		}
		active := n > 0
		accountstate.Remember(id, active)
		c.Set(activeKey, active)
		if active {
			c.Next()
			return
		}
		refuseInactive(c, id)
	}
}

// refuseInactive answers the fixed text (no existence games — the account is
// authenticated, it is just disabled) and leaves an audit row.
func refuseInactive(c *gin.Context, id int) {
	_ = audit.Write(c.Request.Context(), runtime.Orm(), audit.Record{
		ActorID: id, ActorName: user.GetUserName(c), Action: "user.account_disabled",
		Target: "route", TargetID: c.FullPath(), Success: false,
		Detail: audit.Detail{"http_method": c.Request.Method, "ip": c.ClientIP()},
	})
	c.AbortWithStatusJSON(200, gin.H{"code": 403, "msg": "账号已停用，请联系管理员", "status": "error"})
}
