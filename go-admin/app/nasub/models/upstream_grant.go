package models

import (
	"go-admin/common/models"
)

// UpstreamGrant is one admin-approved upstream host (方案决策点 D5): a host a
// supplier's Azure/AWS-Claude-proxy paste may point at besides the official
// domains. The host is stored lowercase, bare (no scheme, port, path) — the
// paste-time checks (upstreamURL 的走私语法拒绝、ForbiddenProxyHost 的内网/
// 回环拒绝) still apply in full; the grant only widens the "official domains"
// whitelist by exactly this host. Removal is a soft delete: the audit trail
// and the row's history stay.
type UpstreamGrant struct {
	models.Model
	// Host 是特批的站点上游 host（小写、无协议/端口/路径）。不放唯一索引：
	// 软删行会与活行在同一索引里打架（ModelTime 的 DeletedAt 设计注记），
	// 去重由服务层把关——两条同名行读侧是一回事。
	Host string `gorm:"size:255;index"`
	// Note 是特批的事由（给后来翻审计的人看的「为什么」）。
	Note string `gorm:"size:255"`
	models.ControlBy
	models.ModelTime
}

func (*UpstreamGrant) TableName() string { return "nasub_upstream_grant" }
