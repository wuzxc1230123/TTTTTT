package apis

import (
	"encoding/csv"
	"fmt"
	"go-admin/app/nasub/runtime"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/go-admin-team/go-admin-core/v2/jwtauth/user"
	"github.com/go-admin-team/go-admin-core/v2/sdk/api"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service"
	"go-admin/app/nasub/service/audit"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/dto"
	"go-admin/app/nasub/service/newapi"
	"gorm.io/gorm"
)

type ReadSide struct {
	api.Api
}

// hasScopeAll answers the nasub:logs:scopeAll button permission (B4): the
// menu permission strings of the caller's role, the same source getinfo
// serves the frontend from.
func hasScopeAll(c *gin.Context) bool {
	var n int64
	runtime2Orm().Raw(`SELECT COUNT(*) FROM sys_role_menu rm
		JOIN sys_user u ON u.role_id = rm.role_id
		JOIN sys_menu m ON m.menu_id = rm.menu_id
		WHERE u.user_id = ? AND m.permission = 'nasub:logs:scopeAll'`, user.GetUserId(c)).Scan(&n)
	return n > 0
}

// LogsPage
//
//	@Summary      使用日志（合并各池）
//	@Tags         nasub-logs
//	@Param        start       query int    true  "Unix 秒"
//	@Param        end         query int    true  "Unix 秒"
//	@Param        p           query int    false  "页码（默认 1）"
//	@Param        page_size   query int    false  "页大小（默认 50，最大 200）"
//	@Param        model_name  query string false  "模型（可含 %）"
//	@Param        request_id  query string false  "请求 id"
//	@Param        channel_id  query int    false  "渠道本地 id（可重复）"
//	@Param        user_id     query int    false  "按号商（渠道归属）过滤"
//	@Param        pool_id     query int    false  "仅该号池"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/logs [get]
func (e ReadSide) LogsPage(c *gin.Context) {
	if err := e.MakeContext(c).MakeOrm().Errors; err != nil {
		e.Errors = err
		return
	}
	cl := nasubCaller(c)
	f, err := newapi.ParseFilter(c.Request.URL.Query())
	if err != nil {
		e.Error(400, err, err.Error())
		return
	}
	ms, err := channels.LogScope(c.Request.Context(), runtime2Orm(), cl, hasScopeAll(c), queryInt64(c, "user_id"))
	if err != nil {
		e.Error(500, err, "获取渠道范围失败")
		return
	}
	page, err := channels.Logs(c.Request.Context(), runtime2Orm(), cl, hasScopeAll(c), f, ms, queryInt64(c, "pool_id"))
	if err != nil {
		clientErr(&e.Api, err, "查询日志失败")
		return
	}
	e.OK(page, "ok")
}

// LogsGroups
//
//	@Summary      可选分组列表
//	@Tags         nasub-logs
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/logs/groups [get]
func (e ReadSide) LogsGroups(c *gin.Context) {
	if err := e.MakeContext(c).MakeOrm().Errors; err != nil {
		e.Errors = err
		return
	}
	cl := nasubCaller(c)
	ms, err := channels.LogScope(c.Request.Context(), runtime2Orm(), cl, hasScopeAll(c), 0)
	if err != nil {
		e.Error(500, err, "获取渠道范围失败")
		return
	}
	e.OK(channels.Groups(c.Request.Context(), ms), "ok")
}

// LogsExport
//
//	@Summary      导出日志（CSV）
//	@Tags         nasub-logs
//	@Security    Bearer
//	@Success      200  {file} csv
//	@Router       /api/v1/nasub/logs/export [get]
func (e ReadSide) LogsExport(c *gin.Context) {
	if err := e.MakeContext(c).MakeOrm().Errors; err != nil {
		e.Errors = err
		return
	}
	cl := nasubCaller(c)
	f, err := newapi.ParseFilter(c.Request.URL.Query())
	if err != nil {
		e.Error(400, err, err.Error())
		return
	}
	f.Page, f.PageSize = 1, 200
	ms, err := channels.LogScope(c.Request.Context(), runtime2Orm(), cl, hasScopeAll(c), queryInt64(c, "user_id"))
	if err != nil {
		e.Error(500, err, "获取渠道范围失败")
		return
	}
	w := c.Writer
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="logs-%d.csv"`, time.Now().Unix()))
	w.WriteHeader(http.StatusOK)
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"pool_id", "pool_name", "log_id", "created_at", "type", "channel_id", "channel_name",
		"model", "quota", "quota_usd", "prompt_tokens", "completion_tokens", "use_time", "is_stream", "content",
		"username", "token_name", "ip", "request_id"})
	// csvSafe defuses spreadsheet formulas: a cell starting with =, +, -, @
	// or a tab executes when an admin opens the export in Excel, and several
	// columns (channel names, upstream content) carry user-influenced text.
	csvSafe := func(s string) string {
		if s == "" {
			return s
		}
		switch s[0] {
		case '=', '+', '-', '@', '\t', '\r':
			return "'" + s
		}
		return s
	}
	rows := 0
	err = channels.Export(c.Request.Context(), cl, f, ms, func(l newapi.Log) error {
		rows++
		return cw.Write([]string{strconv.FormatInt(l.PoolID, 10), csvSafe(l.PoolName), strconv.FormatInt(l.ID, 10),
			time.Unix(l.CreatedAt, 0).Format(time.RFC3339), strconv.Itoa(l.Type), strconv.Itoa(l.ChannelID),
			csvSafe(l.ChannelName), csvSafe(l.ModelName), strconv.FormatInt(l.Quota, 10),
			strconv.FormatFloat(l.QuotaUSD, 'f', 6, 64), strconv.FormatInt(l.PromptTokens, 10),
			strconv.FormatInt(l.CompletionTokens, 10), strconv.FormatInt(l.UseTime, 10), strconv.FormatBool(l.IsStream),
			csvSafe(l.Content), csvSafe(l.Username), csvSafe(l.TokenName), l.IP, csvSafe(l.RequestID)})
	})
	cw.Flush()
	_ = audit.Write(c.Request.Context(), runtime2Orm(), audit.Record{ActorID: int(cl.UserID), ActorName: cl.Username,
		Action: "log.export", Target: "logs", TargetID: "", Success: err == nil,
		Detail: audit.Detail{"rows": rows, "error": errMsg(err)}})
}

// OwnSettlements
//
//	@Summary      我的结账（供应商自见）
//	@Tags         nasub-settlements
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/settlements [get]
func (e ReadSide) OwnSettlements(c *gin.Context) {
	s := service.Settlements{}
	var out dto.OwnSettlements
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := s.Own(c.Request.Context(), nasubCaller(c), &out); err != nil {
		e.Error(500, err, "查询结账汇总失败")
		return
	}
	e.OK(out, "ok")
}

// AllSettlements
//
//	@Summary      结账日志（跨供应商，分页）
//	@Description  data_scope=1 见全部；否则仅自己创建账号的流水。账号/昵称模糊 + 时间范围
//	@Tags         nasub-settlements
//	@Param        username   query string  false  "账号模糊匹配"
//	@Param        nick_name  query string  false  "昵称模糊匹配"
//	@Param        start      query int     false  "起始 Unix 秒（含）"
//	@Param        end        query int     false  "截止 Unix 秒（不含）"
//	@Param        pageIndex  query int     false  "页码，从 1 起"
//	@Param        pageSize   query int     false  "每页条数"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/settlements/all [get]
func (e ReadSide) AllSettlements(c *gin.Context) {
	s := service.Suppliers{}
	req := dto.SettlementsAllGetPageReq{}
	list := make([]dto.SettlementAllRow, 0)
	var count int64
	if err := e.MakeContext(c).MakeOrm().Bind(&req, binding.Query).MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	sumUsd, err := s.ListAllSettlements(c.Request.Context(), nasubCaller(c), req, &list, &count)
	if err != nil {
		e.Error(500, err, "获取结账日志失败")
		return
	}
	// sumUsd 为窗口净额合计（全部筛选行，含冲销）：对账页合计条
	e.OK(gin.H{"list": list, "count": count, "pageIndex": req.GetPageIndex(),
		"pageSize": req.GetPageSize(), "sumUsd": sumUsd}, "ok")
}


// AuditLogsPage
//
//	@Summary      审计日志（供应商自见 / 管理员全量过滤）
//	@Tags         nasub-auditlogs
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/auditlogs [get]
func (e ReadSide) AuditLogsPage(c *gin.Context) {
	s := service.AuditLogs{}
	req := dto.AuditQuery{}
	list := make([]models.AuditLog, 0)
	var count int64
	if err := e.MakeContext(c).MakeOrm().Bind(&req, binding.Query).MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := s.List(c.Request.Context(), nasubCaller(c), req, &list, &count); err != nil {
		e.Error(500, err, "查询审计失败")
		return
	}
	e.PageOK(list, int(count), req.Page, req.Limit(), "ok")
}

func queryInt64(c *gin.Context, key string) int64 {
	raw := c.Query(key)
	if raw == "" {
		return 0
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0
	}
	return n
}

var _ = url.Values{}

func errMsg(err error) string {
	if err == nil { return "" }
	return err.Error()
}

func runtime2Orm() *gorm.DB { return runtime.Orm() }
