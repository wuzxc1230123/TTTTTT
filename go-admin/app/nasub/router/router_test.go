package router

import (
	"testing"

	"github.com/gin-gonic/gin"
)

// TestPathShapesRegister checks that the route shapes the module registers do
// not conflict in gin's tree: a static segment next to a parameter at the
// same level (/pools/test beside /pools/:id) panics at registration on older
// routers, and nothing else would say so until the process started.
func TestPathShapesRegister(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	shapes := []struct{ method, path string }{
		// pools（后台）
		{"GET", "/api/v1/nasub/pools"}, {"GET", "/api/v1/nasub/pools/:id"},
		{"POST", "/api/v1/nasub/pools"}, {"PUT", "/api/v1/nasub/pools/:id"},
		{"DELETE", "/api/v1/nasub/pools/:id"}, {"POST", "/api/v1/nasub/pools/test"},
		{"GET", "/api/v1/nasub/pools/:id/sync"}, {"PUT", "/api/v1/nasub/pools/:id/sync"},
		{"POST", "/api/v1/nasub/pools/:id/sync/reset"},
		{"GET", "/api/v1/nasub/pools/:id/conflicts"}, {"POST", "/api/v1/nasub/pools/:id/conflicts/resolve"},
		// channels（共享）
		{"GET", "/api/v1/nasub/channels"}, {"POST", "/api/v1/nasub/channels"},
		{"GET", "/api/v1/nasub/channels/:id"},
		{"POST", "/api/v1/nasub/channels/:id/test"}, {"POST", "/api/v1/nasub/channels/:id/status"},
		{"DELETE", "/api/v1/nasub/channels/:id"},
		{"POST", "/api/v1/nasub/channels/:id/restore"},
		{"POST", "/api/v1/nasub/channels/:id/placements/:pool_id/retry"},
		{"DELETE", "/api/v1/nasub/channels/:id/placements/:pool_id"},
		{"GET", "/api/v1/nasub/channel-types"}, {"GET", "/api/v1/nasub/pool-names"},
		{"GET", "/api/v1/nasub/type-models"}, {"PUT", "/api/v1/nasub/type-models/:channel_type"},
		// request-logs（后台）：主表挂在明细的子路径下，两段都是静态段
		{"GET", "/api/v1/nasub/request-logs"}, {"GET", "/api/v1/nasub/request-logs/supplies"},
		// request-logs（工作台）：只读自己名下，归属由服务端写死
		{"GET", "/api/v1/nasub/portal/request-logs"}, {"GET", "/api/v1/nasub/portal/request-logs/supplies"},
		{"GET", "/api/v1/nasub/ping"},
	}
	for _, s := range shapes {
		r.Handle(s.method, s.path, func(c *gin.Context) {})
	}
}
