package router

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"
)

// The captcha is registered in the NoCheckRole group and has to stay
// reachable before anyone has logged in. The generator routes that used to
// share this file's engine went with the trimmed codegen module; what that
// removal must not cost is the login flow's captcha.
func TestCaptchaStaysPublic(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	v1 := r.Group("/api/v1")
	sysNoCheckRoleRouter(v1, &jwt.GinJWTMiddleware{})

	found := false
	for _, route := range r.Routes() {
		if route.Path == "/api/v1/captcha" {
			found = true
		}
	}
	if !found {
		t.Fatal("/api/v1/captcha is not registered in the no-auth group")
	}

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/captcha", nil))
	if w.Code == http.StatusUnauthorized || w.Code == http.StatusForbidden ||
		strings.Contains(w.Body.String(), "没有该接口访问权限") {
		t.Errorf("captcha answered %d %s", w.Code, w.Body.String())
	}
}
