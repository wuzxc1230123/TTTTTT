package channels

// 上游域名特批通道（方案决策点 D5）。
//
// 供应商粘贴的 Azure / AWS Claude 代理上游地址默认只放行官方域
// （azureEndpointHosts / awsClaudeProxyBaseHostRe）；管理员的特批名单把
// 「官方域」的边界按 host 精确扩一格——企业自建的网关、私有中转这类正当
// 形态。名单只放宽白名单这一层，粘贴校验的其余部分原样生效：走私语法
// （锚点/查询/账号/端口/反斜杠）仍在 upstreamURL 拒绝，内网/回环仍在
// ForbiddenProxyHost 拒绝——特批不是旁路，是把「官方域」这一条换成一个
// 可审计的、逐 host 的例外。每一次授予与撤销都写审计（channel.upstream_grant
// / channel.upstream_revoke）。

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/audit"
)

// UpstreamGrantSet answers the approved hosts, lowercase and bare. An unread
// table (the migration has not run) reads as an empty set — the official
// domains remain, nothing opens up by accident. orm nil (tests) ditto.
func UpstreamGrantSet(ctx context.Context, orm *gorm.DB) map[string]struct{} {
	out := map[string]struct{}{}
	if orm == nil {
		return out
	}
	var rows []models.UpstreamGrant
	if err := orm.WithContext(ctx).Find(&rows).Error; err != nil {
		logf("upstream grants: %v", err)
		return out
	}
	for _, r := range rows {
		out[strings.ToLower(strings.TrimSpace(r.Host))] = struct{}{}
	}
	return out
}

// ListUpstreamGrants answers the live grants by host. The deleted rows are
// the audit's business, not this list's.
func ListUpstreamGrants(ctx context.Context, orm *gorm.DB) []models.UpstreamGrant {
	out := []models.UpstreamGrant{}
	if orm == nil {
		return out
	}
	if err := orm.WithContext(ctx).Order("host").Find(&out).Error; err != nil {
		logf("upstream grants list: %v", err)
		return []models.UpstreamGrant{}
	}
	return out
}

// normalizeGrantHost is the one shape a grant accepts: a bare, lowercase,
// DNS-shaped host — no scheme, port, path, space, or wildcard. The paste
// path never carries a port anyway (upstreamURL refuses one), so a grant
// with a port could never match anything except by looking trustworthy.
func normalizeGrantHost(raw string) (string, error) {
	h := strings.ToLower(strings.TrimSpace(raw))
	h = strings.TrimSuffix(h, ".")
	if h == "" {
		return "", fmt.Errorf("host 不能为空")
	}
	if strings.ContainsAny(h, " \t/\\?#@:") {
		return "", fmt.Errorf("host 只能是裸域名（不带协议、端口、路径）")
	}
	if strings.Contains(h, "*") {
		return "", fmt.Errorf("host 不支持通配符，请逐个登记确切域名")
	}
	u, err := url.Parse("https://" + h)
	if err != nil || u.Hostname() != h || u.Path != "" {
		return "", fmt.Errorf("不是合法的域名形态")
	}
	if why, bad := ForbiddenProxyHost(h); bad {
		return "", fmt.Errorf("内网/回环地址不可特批（%s）", why)
	}
	if !strings.Contains(h, ".") {
		return "", fmt.Errorf("必须是带后缀的域名（如 gw.example.com）")
	}
	return h, nil
}

// GrantUpstreamHost registers one approved host. Granting the same host
// twice is one row (the newest note wins) — the list is a set, the audit
// keeps both grants.
func GrantUpstreamHost(ctx context.Context, orm *gorm.DB, raw, note string, by int, byName string) (models.UpstreamGrant, error) {
	if orm == nil {
		return models.UpstreamGrant{}, fmt.Errorf("数据库不可用")
	}
	host, err := normalizeGrantHost(raw)
	if err != nil {
		return models.UpstreamGrant{}, errf(400, "%v", err)
	}
	var row models.UpstreamGrant
	// Unscoped：软删过的同 host 行也找得到——重新登记是「救回」，不是另起
	// 一行；名单是集合，行的履历（谁授的、几时撤的）留在审计里。
	err = orm.WithContext(ctx).Unscoped().Where("host = ?", host).First(&row).Error
	if err == nil {
		// 已在册（含软删行撞同 host）：更新事由、把软删的救回来。
		row.Note = note
		row.DeletedAt = 0
		// 裸 UPDATE：gorm 会把零值的 DeletedAt 写成 NULL，而读侧自动条件是
		// deleted_at = 0——救回的行必须真的回到 0。
		if err := orm.WithContext(ctx).Exec(`UPDATE nasub_upstream_grant SET note = ?, deleted_at = 0, update_by = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, note, by, row.Id).Error; err != nil {
			return models.UpstreamGrant{}, err
		}
		writeGrantAudit(ctx, orm, "channel.upstream_grant", by, byName, host, note)
		return row, nil
	}
	if err != gorm.ErrRecordNotFound {
		return models.UpstreamGrant{}, err
	}
	row = models.UpstreamGrant{Host: host, Note: note}
	row.CreateBy = by
	if err := orm.WithContext(ctx).Create(&row).Error; err != nil {
		return models.UpstreamGrant{}, err
	}
	writeGrantAudit(ctx, orm, "channel.upstream_grant", by, byName, host, note)
	return row, nil
}

// RevokeUpstreamHost soft-deletes one grant: the host stops widening the
// whitelist immediately (the set reads live rows only), the row stays for
// the audit trail. Revoking an unknown id is a 404-shaped error.
func RevokeUpstreamHost(ctx context.Context, orm *gorm.DB, id int, by int, byName string) error {
	if orm == nil {
		return fmt.Errorf("数据库不可用")
	}
	var row models.UpstreamGrant
	if err := orm.WithContext(ctx).First(&row, "id = ?", id).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return errf(404, "特批记录不存在")
		}
		return err
	}
	if err := orm.WithContext(ctx).Delete(&row).Error; err != nil {
		return err
	}
	writeGrantAudit(ctx, orm, "channel.upstream_revoke", by, byName, row.Host, row.Note)
	return nil
}

func writeGrantAudit(ctx context.Context, orm *gorm.DB, action string, by int, byName, host, note string) {
	detail := audit.Detail{"host": host}
	if note != "" {
		detail["note"] = note
	}
	if err := audit.Write(ctx, orm, audit.Record{ActorID: by, ActorName: byName, Action: action,
		Target: "upstream_grant", TargetID: host, Success: true, Detail: detail}); err != nil {
		logf("audit %s: %v", action, err)
	}
}
