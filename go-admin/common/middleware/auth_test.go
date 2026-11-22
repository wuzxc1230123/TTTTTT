package middleware

import (
	"strings"
	"testing"

	"github.com/go-admin-team/go-admin-core/v2/sdk/config"
)

// 弱密钥（默认值/空/过短）在 release 模式必须拒绝启动；dev 模式放行但
// （由调用方记录）告警。强密钥两种模式都放行。
func TestGuardJwtSecret(t *testing.T) {
	strong := strings.Repeat("a", 64)
	weak := []string{"", "go-admin", "short-secret-1234567890123456"}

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
