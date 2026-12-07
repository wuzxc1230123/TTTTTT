package models

import (
	"go-admin/common/models"
)

// ProxyPoolItem 是代理池里的一条出口代理（「供货管理 · 代理池」页）：协议
// 与出口代理机制 newapi.WithProxy 同规则——http/https/socks5/socks5h（传输
// 层原生拨这四种）。字段按 URL 拆开存——Scheme/Host 落库去重与展示，凭据
// （Username/Password）只在服务端拼回完整 URL 供心跳探测，响应一律不回显
// （hasAuth 只标记有无）。心跳（worker/proxy_pool.go）按 ProxyEvery 定期
// 探测并维护状态：
//   - Status：0 未检测（刚入库）/ 1 可用 / 2 不可用；
//   - LatencyMs/LastError：最近一次探测的延迟与失败原因；
//   - FailCount：连续失败次数（成功即清零）。
type ProxyPoolItem struct {
	models.Model
	Label    string `gorm:"size:64"`  // 备注（可选）
	Scheme   string `gorm:"size:8"`   // http / https / socks5 / socks5h
	Host     string `gorm:"size:255"` // host:port（入库去重键）
	Username string `gorm:"size:128"` // 凭据（可选；不回显）
	Password string `gorm:"size:255"` // 凭据（可选；不回显）
	// ---- 心跳维护（worker 写，页面只读）----
	Status      int    `gorm:"default:0"` // 0 未检测 / 1 可用 / 2 不可用（连续两次探测失败才判，一次失败只计 FailCount）
	LatencyMs   int    // 最近一次探测往返毫秒
	FailCount   int    // 连续失败次数（成功即清零）
	LastCheckAt int64  // unix 秒；0 = 从未检测
	LastError   string `gorm:"size:255"` // 最近失败原因（截断）
	// AssignedCount 是分到这台代理的渠道数：提交留空代理时按「最少分配优先」
	// 挑池子并 +1（挑选与 +1 同事务、候选行加锁，channels.assignPoolProxy）
	// ——轮转均匀性的保证。计数跟着渠道走：命中的渠道没建出来/没落库就
	// 还回（releasePoolProxy）；编辑把出口换离这台代理则交回、换到另一台
	// 由它接手（movePoolProxyCount）；死代理的引用迁到替补时同样迁移
	// （service.ReplaceProxyRefs）。软删的渠道仍在站点上（停用待恢复），不减。
	AssignedCount int64
	models.ControlBy
	models.ModelTime
}

func (*ProxyPoolItem) TableName() string    { return "nasub_proxy_pool" }
func (e *ProxyPoolItem) GetId() interface{} { return e.Id }

// URL 拼回完整代理地址（探测拨号/审计回显共用；凭据留在服务端，别打进日志）。
func (e *ProxyPoolItem) URL() string {
	if e.Username == "" && e.Password == "" {
		return e.Scheme + "://" + e.Host
	}
	u := e.Scheme + "://" + e.Username
	if e.Password != "" {
		u += ":" + e.Password
	}
	return u + "@" + e.Host
}
