package middleware

import (
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// NoCache is a middleware function that appends headers
// to prevent the client from caching the HTTP response.
//
// /static 下的上传文件例外(sys_router.go 的 staticHandler 自己下发缓存头):
// 文件名是 UUID、内容写定后不变,no-store 只会逼浏览器把同一张头像反复
// 拉一遍,还压掉了 c.File 本可免费给的 Last-Modified/304。
func NoCache(c *gin.Context) {
	if strings.HasPrefix(c.Request.URL.Path, "/static/") {
		c.Next()
		return
	}
	c.Header("Cache-Control", "no-cache, no-store, max-age=0, must-revalidate")
	c.Header("Expires", "Thu, 01 Jan 1970 00:00:00 GMT")
	c.Header("Last-Modified", time.Now().UTC().Format(http.TimeFormat))
	c.Next()
}

// Options is a middleware function that appends headers
// for options requests and aborts then exits the middleware
// chain and ends the request.
//
// CORS headers are open on purpose: the dev UI (vite, no proxy — see
// .env.development) calls the API from another origin, and the JWT travels
// in the Authorization header, not a cookie, so a wildcard Allow-Origin
// exposes no credentialed request.
func Options(c *gin.Context) {
	if c.Request.Method != "OPTIONS" {
		c.Next()
	} else {
		c.Header("Access-Control-Allow-Origin", "*")
		c.Header("Access-Control-Allow-Methods", "GET,POST,PUT,PATCH,DELETE,OPTIONS")
		c.Header("Access-Control-Allow-Headers", "authorization, origin, content-type, accept")
		c.Header("Allow", "HEAD,GET,POST,PUT,PATCH,DELETE,OPTIONS")
		c.Header("Content-Type", "application/json")
		c.AbortWithStatus(200)
	}
}

// Secure is a middleware function that appends security
// and resource access headers.
func Secure(c *gin.Context) {
	c.Header("X-Frame-Options", "DENY")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("X-XSS-Protection", "1; mode=block")
	c.Header("Access-Control-Allow-Origin", "*")
	c.Header("Referrer-Policy", "same-origin")
	// New-Token (sliding_token.go) is invisible to the SPA's JS without this
	// when it talks to the API cross-origin — the dev setup does exactly that
	// (vite :9527 → :8000, no proxy). Production is same-origin behind nginx,
	// where the header is harmless redundancy. X-Nasub-Error-Code 同理：nasub
	// 的业务错误码（service/errcode.go 注册表反查）供前端按码翻译错误文案。
	c.Header("Access-Control-Expose-Headers", "New-Token, X-Nasub-Error-Code")
	if c.Request.TLS != nil {
		c.Header("Strict-Transport-Security", "max-age=31536000")
	}

	// Also consider adding Content-Security-Policy headers
	// c.Header("Content-Security-Policy", "script-src 'self' https://cdnjs.cloudflare.com")
}
