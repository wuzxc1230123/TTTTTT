package middleware

import (
	"strings"
	"testing"

	"github.com/go-admin-team/go-admin-core/v2/sdk/config"
)

// 弱密钥（默认值/仓库占位值/空/过短）在 release 模式必须拒绝启动；dev
// 模式放行但（由调用方记录）告警。强密钥两种模式都放行。
func TestGuardJwtSecret(t *testing.T) {
	strong := strings.Repeat("a", 64)
	weak := []string{"", "go-admin", deployJwtPlaceholder, "short-secret-1234567890123456"}

	old := config.ApplicationConfig.Mode
	defer func() { config.ApplicationConfig.Mode = old }()

	config.ApplicationConfig.Mode = "release"
	for _, s := range weak {
		if err := guardJwtSecret(s); err == nil {
			t.Fatalf("release 模式弱密钥必须拒绝: %q", s)
		}
	}
	if err := guardJwtSecret(strong); err != nil {
		t.Fatalf("release 模式强密钥应放行: %v", err)
	}

	config.ApplicationConfig.Mode = "dev"
	for _, s := range weak {
		if err := guardJwtSecret(s); err != nil {
			t.Fatalf("dev 模式弱密钥放行（告警即可）: %q -> %v", s, err)
		}
	}
}

// 环境变量覆盖 settings：NASUB_JWT_SECRET 存在时优先，退出后回落。
func TestJwtSecretEnvOverride(t *testing.T) {
	old := config.JwtConfig.Secret
	defer func() { config.JwtConfig.Secret = old }()
	config.JwtConfig.Secret = "from-settings-0123456789abcdef0123456789abcdef"

	t.Setenv(JwtSecretEnv, "from-env-0123456789abcdef0123456789abcdef")
	if got := jwtSecret(); got != "from-env-0123456789abcdef0123456789abcdef" {
		t.Fatalf("env 应覆盖 settings，得到 %q", got)
	}

	t.Setenv(JwtSecretEnv, "")
	if got := jwtSecret(); got != config.JwtConfig.Secret {
		t.Fatalf("空 env 应回落 settings，得到 %q", got)
	}
}
