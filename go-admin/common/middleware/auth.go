package middleware

import (
	"fmt"
	"os"
	"time"

	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"
	log "github.com/go-admin-team/go-admin-core/v2/logger"
	"github.com/go-admin-team/go-admin-core/v2/sdk/config"
	"go-admin/common/middleware/handler"
)

// authMiddleware is the single JWT middleware instance the whole process
// shares. InitMiddleware builds it once, before any module registers its
// routes; GetAuthMiddleware is how a module gets it back instead of calling
// AuthInit itself and building another, functionally-equivalent-but-distinct
// instance.
var authMiddleware *jwt.GinJWTMiddleware

// AuthInit jwt验证new
func AuthInit() (*jwt.GinJWTMiddleware, error) {
	timeout := time.Hour
	if config.ApplicationConfig.Mode == "dev" {
		timeout = time.Duration(876010) * time.Hour
	} else {
		if config.JwtConfig.Timeout != 0 {
			timeout = time.Duration(config.JwtConfig.Timeout) * time.Second
		}
	}
	secret := jwtSecret()
	if err := guardJwtSecret(secret); err != nil {
		return nil, err
	}
	return jwt.New(&jwt.GinJWTMiddleware{
		Realm:           "test zone",
		Key:             []byte(secret),
		Timeout:         timeout,
		MaxRefresh:      time.Hour,
		PayloadFunc:     handler.PayloadFunc,
		IdentityHandler: handler.IdentityHandler,
		Authenticator:   handler.Authenticator,
		Authorizator:    handler.Authorizator,
		Unauthorized:    handler.Unauthorized,
		// Token arrives by header only: a query-string token lands in access
		// logs and proxy logs, and the cookie channel duplicates the header
		// one — both removed (the SPA sends Authorization on every call).
		TokenLookup:   "header: Authorization",
		TokenHeadName: "Bearer",
		TimeFunc:      time.Now,
	})

}

// GetAuthMiddleware returns the shared JWT middleware instance InitMiddleware
// built at startup. Application modules (app/admin, app/jobs, app/other,
// app/demo) call this instead of AuthInit so their router chains - which
// still need the instance itself for authMiddleware.MiddlewareFunc() and
// authMiddleware.LoginHandler, not just the bound closure registered under
// sdk.Runtime's JwtTokenCheck key - end up using the same instance the host
// registered, rather than one each.
//
// It fails loudly instead of returning nil: an InitRouter that runs before
// InitMiddleware has a real startup-ordering bug, not a case to paper over
// with a nil *jwt.GinJWTMiddleware that would panic much further down the
// call chain with a far less useful stack trace.
func GetAuthMiddleware() *jwt.GinJWTMiddleware {
	if authMiddleware == nil {
		log.Fatal("JWT middleware not initialized; InitMiddleware must run before any module's InitRouter")
	}
	return authMiddleware
}

// JwtSecretEnv overrides settings.jwt.secret, so a deployment can keep the
// signing key out of the configuration file entirely - the same arrangement
// the nasub master key has (config.MasterKeyEnv).
const JwtSecretEnv = "NASUB_JWT_SECRET"

// jwtSecret answers the signing key: NASUB_JWT_SECRET wins over settings.
func jwtSecret() string {
	if v := os.Getenv(JwtSecretEnv); v != "" {
		return v
	}
	return config.JwtConfig.Secret
}

// guardJwtSecret refuses to serve on a JWT secret anyone can guess: the
// upstream template's default ("go-admin") or anything under 32 bytes lets a
// caller mint admin tokens. Dev mode gets a loud warning and continues (the
// template's dev flow depends on it); every other mode fails the boot.
func guardJwtSecret(secret string) error {
	weak := secret == "" || secret == "go-admin" || len(secret) < 32
	if !weak {
		return nil
	}
	if config.ApplicationConfig.Mode == "dev" {
		log.Errorf("JWT 密钥为默认值或过短（%d 字节）：%q — 开发模式继续运行，生产部署必须更换（openssl rand -hex 32）", len(secret), secret)
		return nil
	}
	return fmt.Errorf("JWT 密钥为默认值或过短（%d 字节），拒绝启动：请设置环境变量 %s 或在 settings.yml 配置 >=32 字节随机密钥（openssl rand -hex 32）", len(secret), JwtSecretEnv)
}
