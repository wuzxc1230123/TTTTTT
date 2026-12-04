package apis

import (
	"github.com/gin-gonic/gin"
	"github.com/go-admin-team/go-admin-core/v2/jwtauth/user"
	"github.com/go-admin-team/go-admin-core/v2/sdk/api"

	"go-admin/app/nasub/middleware"
	"go-admin/app/nasub/runtime"
)

type Security struct {
	api.Api
}

// Proof
//
//	@Summary      敏感操作身份验证（签发 proof 会话令牌）
//	@Description  校验当前密码后返回 X-NaSub-Proof 令牌（会话窗口内同 purpose 可复用，窗口时长见返回的 expires_in）
//	@Tags         nasub-security
//	@Accept       json
//	@Param        body  body  object  true  "{\"purpose\":\"pool.save\",\"password\":\"..\"}"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/security/proof [post]
func (e Security) Proof(c *gin.Context) {
	var req struct {
		Purpose  string `json:"purpose"`
		Password string `json:"password"`
	}
	if err := e.MakeContext(c).MakeOrm().Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	switch req.Purpose {
	case "pool.save", "template.save", "channel.save", "channelgroups.save",
		"factor.bind", "factor.unbind", "backup.regen", "settlement.save", "typemodels.save", "rate.review":
	default:
		e.Error(400, nil, "未知的 purpose")
		return
	}
	token, err := middleware.IssueProof(c.Request.Context(), user.GetUserId(c), req.Password, req.Purpose)
	if err != nil {
		e.Error(403, err, "验证失败，请稍后再试")
		return
	}
	e.OK(gin.H{"proof": token, "expires_in": int(runtime.Tune().ProofTTL.Seconds())}, "ok")
}
