package channels

import (
	"testing"

	"go-admin/app/nasub/runtime"
)

// runtime 启动时核对主密钥，要解模板代理的密文，却不能 import 本包（本包
// 反过来用 runtime）：它那里留了一份同样的 AAD 字段名，两处必须相等——不等
// 时，核对会把每一条模板代理都当成「解不开」。
func TestProxyFieldMatchesTheRuntimeProbe(t *testing.T) {
	if ProxyField != runtime.TemplateProxyField {
		t.Fatalf("ProxyField = %q, runtime probes template proxies with %q", ProxyField, runtime.TemplateProxyField)
	}
}
