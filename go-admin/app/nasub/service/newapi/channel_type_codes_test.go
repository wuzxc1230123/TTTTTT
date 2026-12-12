package newapi

import (
	"errors"
	"testing"
)

// 渠道分类 → newapi 类型号映射：已知分类逐个核对（值即 new-api 主线渠道类
// 型，1831 种子口径），未收录分类确认拒绝（不重试不找回），空分类同样拒绝。
func TestResolveTypeCode(t *testing.T) {
	want := map[string]int{
		"anthropic": 14, "openai": 1, "ai_studio": 24, "awsb": 33,
		"azure": 3, "azure_claude": 3, "vertexai": 41, "vertexai_claude": 41,
		"openrouter": 20, "openrouter_claude": 20, "openrouter_gemini": 20,
	}
	for value, code := range want {
		got, err := resolveTypeCode(value)
		if err != nil {
			t.Fatalf("%s: %v", value, err)
		}
		if got != code {
			t.Fatalf("%s: code = %d, want %d", value, got, code)
		}
	}
	for _, value := range []string{"", "moonshot", "awsb_proxy"} {
		_, err := resolveTypeCode(value)
		var rej *Rejected
		if !errors.As(err, &rej) {
			t.Fatalf("%q: err = %v, want *Rejected", value, err)
		}
	}
}
