// registry.go 是平台描述符注册表：每个平台一份描述符（凭据槽 schema、
// 能力声明、adapter 构造器），service 层按 platform 键查表组装 client。
// 新增平台 = 实现平台包的 SiteAPI + 注册一份描述符，service 面零改动。
package platform

import "sync"

// CredentialSlot 是一枚凭据槽的 schema（前端表单形态与后端投影共用）：
// Key 是密封凭据 JSON 里的字段名（现约定 token/username/password 三种，
// 复用现有密封格式零迁移）；Secret 标记密码类字段（展示时打码）。
type CredentialSlot struct {
	Key      string `json:"key"`
	Required bool   `json:"required"`
	Secret   bool   `json:"secret"`
}

// PlatformHooks carries the process-side plumbing a builder may need:
// login-session platforms wire hooks.SessionStore into their client so the
// session survives restarts via the refresh chain.
type PlatformHooks struct {
	SessionStore SessionStore
}

// PlatformDescriptor 是一份平台描述符：站点管理页的平台形态（凭据槽）、
// 探针能力声明与 adapter 构造器的合集。
type PlatformDescriptor struct {
	// Key 是平台稳定键，与 models 层的平台常量同值（newapi_token /
	// newapi_login / 未来 flowlink…）。
	Key string `json:"key"`
	// Slots 是凭据槽 schema：站点表单按它渲染，service 按它从密封凭据投影
	// 出 Build 的入参。
	Slots []CredentialSlot `json:"slots"`
	// Capabilities 声明本平台探针定义了哪些能力组（探针组稳定键），顺序
	// 即组徽章展示顺序。
	Capabilities []string `json:"capabilities"`
	// SessionStore 声明本平台是否使用登录会话持久化（newapi_login=true）：
	// true 时 service 组装 client 会把 hooks.SessionStore 传给 Build。
	SessionStore bool `json:"session_store"`
	// Build 用解封后的凭据（按 Slots 投影）组装该平台的 SiteAPI。login
	// 类平台在此把 hooks.SessionStore 接进 client（会话跨重启续链）。
	Build func(baseURL string, creds map[string]string, hooks PlatformHooks) (SiteAPI, error)
}

var (
	registryMu sync.Mutex
	registry   = map[string]PlatformDescriptor{}
)

// Register 登记一份平台描述符；同 Key 重复注册覆盖（测试可重置场景）。
func Register(d PlatformDescriptor) {
	registryMu.Lock()
	defer registryMu.Unlock()
	registry[d.Key] = d
}

// Descriptor 查一份平台描述符；ok=false = 未注册的平台键。
func Descriptor(platform string) (PlatformDescriptor, bool) {
	registryMu.Lock()
	defer registryMu.Unlock()
	d, ok := registry[platform]
	return d, ok
}

// Platforms 列出全部已注册平台键（注册序不保证；展示侧排序）。
func Platforms() []string {
	registryMu.Lock()
	defer registryMu.Unlock()
	out := make([]string, 0, len(registry))
	for k := range registry {
		out = append(out, k)
	}
	return out
}
