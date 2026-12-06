package dto

import (
	"bytes"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin/binding"
	"github.com/gin-gonic/gin"
)

// 临时探针：验证 query 里的 lost 对 SuppliesGetPageReq 的绑定行为。
func TestScratchLostBinding(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, q := range []string{"lost=true", "lost=1", ""} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/api/v1/nasub/supplies?"+q, bytes.NewReader(nil))
		req := SuppliesGetPageReq{}
		err := c.ShouldBindWith(&req, binding.Query)
		t.Logf("q=%q err=%v lost=%v", q, err, req.Lost)
	}
}
