package apis

import (
	"github.com/gin-gonic/gin"
	"github.com/go-admin-team/go-admin-core/v2/sdk/api"

	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/audit"
)

// AuditLogs 操作日志查询（后台专用，路由上另有 SupplierGuard 硬边界）：
// nasub_audit_log 的读侧——供货管理与供应商工作台的每一次写操作（服务层
// 埋点 + middleware.Audit 兜底）都在这张表里，本接口负责把它查出来。
type AuditLogs struct {
	api.Api
}

// GetPage
//
//	@Summary      操作日志（分页）
//	@Description  谁在什么时候对哪条数据做了什么操作；时间倒序，筛选全可选
//	@Tags         nasub-auditlogs
//	@Param        actor_name  query  string  false  "操作人（模糊）"
//	@Param        action      query  string  false  "动作（精确，如 channel.create）"
//	@Param        target      query  string  false  "目标类型（精确，如 channel）"
//	@Param        target_id   query  string  false  "目标 id"
//	@Param        success     query  string  false  "1 成功 / 0 失败"
//	@Param        start       query  int     false  "起始时间（unix 秒）"
//	@Param        end         query  int     false  "截止时间（unix 秒）"
//	@Param        pageIndex   query  int     false  "页码，从 1 起"
//	@Param        pageSize    query  int     false  "每页条数"
//	@Security    Bearer
//	@Success     200  {object} response.Response
//	@Router       /api/v1/nasub/auditlogs [get]
func (e AuditLogs) GetPage(c *gin.Context) {
	err := e.MakeContext(c).Errors
	if err != nil {
		e.Errors = err
		return
	}
	q := audit.PageQueryFromForm(c.Query)
	rows, count, err := audit.Page(runtime.Orm(), q)
	if err != nil {
		e.Error(500, err, "获取操作日志失败")
		return
	}
	e.PageOK(rows, int(count), q.PageIndex, q.PageSize, "ok")
}
