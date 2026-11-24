package middleware

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-team/go-admin-core/v2/sdk/config"
)

// defaultDemoMsg is what a refused request is told when nothing is configured.
//
// It is the string this middleware used to carry hard-coded, kept verbatim so
// that a deployment which never set application.demomsg is answered exactly as
// it was before.
const defaultDemoMsg = "谢谢您的参与，但为了大家更好的体验，所以本次提交就算了吧！\U0001F600\U0001F600\U0001F600"

// demoAllows reports whether demo mode lets a request through: reads and
// preflights serve, everything else is refused. The generator's GET routes
// that used to write are gone with the module, so the method is the whole of
// the judgement again.
func demoAllows(method, uri string) bool {
	return method == http.MethodGet ||
		method == http.MethodOptions ||
		uri == "/api/v1/login" ||
		uri == "/api/v1/logout"
}

// demoMessage is the answer a refused request gets.
//
// application.demomsg has been in the configuration all along and nothing read
// it: the message was hard-coded here, and the demo host's configured string
// happened to be identical, so the setting looked like it worked. An empty
// value falls back rather than answering with nothing.
func demoMessage() string {
	if msg := config.ApplicationConfig.DemoMsg; msg != "" {
		return msg
	}
	return defaultDemoMsg
}

// DemoEvn refuses anything that would change state while mode is demo.
func DemoEvn() gin.HandlerFunc {
	return func(c *gin.Context) {
		if config.ApplicationConfig.Mode != "demo" {
			c.Next()
			return
		}
		if demoAllows(c.Request.Method, c.Request.RequestURI) {
			c.Next()
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"code": 500,
			"msg":  demoMessage(),
		})
		c.Abort()
	}
}
