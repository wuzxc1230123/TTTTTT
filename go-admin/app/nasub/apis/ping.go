package apis

import (
	"github.com/gin-gonic/gin"

	"github.com/go-admin-team/go-admin-core/v2/sdk/api"
)

type Ping struct {
	api.Api
}

// Ping
//
//	@Summary      nasub 存活探针
//	@Description  免鉴权。orm 字段报告 NoCheckRole 组经 WithContextDb 能否解析到默认库（设计文档 §4.3 C2 验证项）
//	@Tags         nasub-ping
//	@Success      200  {object} gin.H
//	@Router       /api/v1/nasub/ping [get]
func (e Ping) Ping(c *gin.Context) {
	// 探针本身不读库；MakeOrm 只为观测 C2：取不到库时 Errors 置位，但探针
	// 依旧答 pong，把 orm:false 带回去给验证的人看。
	e.MakeContext(c).MakeOrm()
	e.OK(gin.H{"pong": true, "orm": e.Errors == nil}, "pong")
}
