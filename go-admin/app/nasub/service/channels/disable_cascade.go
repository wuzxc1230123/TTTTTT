package channels

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/audit"
	"go-admin/app/nasub/service/connection"
)

// 停用分组/模板对存量渠道的影响面，与「确认后级联停用」（决策点 D1 的 C
// 方案）。停用本身只挡新上号（匹配摘除、目录收窄、折扣回面价），组下/模板下
// 已在跑的渠道照常承载流量、照常计费——口径可逆（启用即恢复），但操作者
// 未必知道它不动存量。这里把「会牵动多少在跑渠道」摆到台面上
// （DisableImpact，停用弹窗的预览），并在管理员确认后把仍在跑的渠道按 CAP
// 意图先行级联停用（DisableCascade）。不确认 = 维持现状，零破坏；重新启用
// 分组/模板不会自动恢复这些渠道（停用是逐渠道的意图，恢复也逐渠道来）。

// ErrBadDisableScope: the route's kind is neither "group" nor "template", or
// its id is not one.
var ErrBadDisableScope = errors.New("unknown disable scope")

// DisableScope names what a 停用 would reach: a 渠道分组 (every channel whose
// template binds the group) or one template.
type DisableScope struct {
	GroupID    int
	TemplateID int
}

// DisableScopeOf reads the pair the preview/cascade routes carry: kind
// "group" or "template", with its id.
func DisableScopeOf(kind string, id int) (DisableScope, error) {
	if id <= 0 {
		return DisableScope{}, ErrBadDisableScope
	}
	switch kind {
	case "group":
		return DisableScope{GroupID: id}, nil
	case "template":
		return DisableScope{TemplateID: id}, nil
	}
	return DisableScope{}, ErrBadDisableScope
}

// named answers the scope's audit target: its type and id.
func (s DisableScope) named() (string, string) {
	if s.GroupID > 0 {
		return "channel_group", itoa(s.GroupID)
	}
	return "template", itoa(s.TemplateID)
}

// templates answers the templates the scope covers; a group that is not
// there any more answers 404 without confirming more, one nothing binds to
// answers an empty list (a 停用 with nothing to reach).
func (s DisableScope) templates(ctx context.Context, orm *gorm.DB) ([]int, error) {
	if s.TemplateID > 0 {
		var n int64
		if err := orm.WithContext(ctx).Model(&models.Template{}).Where("id = ?", s.TemplateID).Count(&n).Error; err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, errf(http.StatusNotFound, "模板不存在")
		}
		return []int{s.TemplateID}, nil
	}
	var n int64
	if err := orm.WithContext(ctx).Model(&models.ChannelGroup{}).Where("id = ?", s.GroupID).Count(&n).Error; err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, errf(http.StatusNotFound, "分组不存在")
	}
	// 绑定集合是逗号分隔的 id：SQL 层做不了精确包含（7 会 LIKE 中 17/70），
	// 模板行数小，全量读回 Go 侧过滤（与 ChannelGroups.Remove 同一做法）。
	var tpls []models.Template
	if err := orm.WithContext(ctx).Select("id", "group_ids").Find(&tpls).Error; err != nil {
		return nil, err
	}
	var ids []int
	for _, t := range tpls {
		if slices.Contains(GroupIdList(t.GroupIds), s.GroupID) {
			ids = append(ids, t.Id)
		}
	}
	return ids, nil
}

// runningCond is「一条渠道仍在站点上承载流量」的判据（c = 渠道别名）：远端
// 实况是启用（快照优先、意图兜底——remoteStatusExpr），且有投放的站点上
// 还挂着这条渠道。创建失败的、被站点删光的渠道不在跑：级联停用它没有
// 意义，也不该把预览的数字吓人。
var runningCond = `((` + remoteStatusExpr + `) = 1 AND EXISTS (SELECT 1 FROM nasub_channel_placement rp
	WHERE rp.channel_id = c.id AND rp.deleted_at = 0 AND ` + createdCarrying("rp") + `))`

// loginModePools answers the sites that would refuse the stop (seam for the
// tests: a nil box answers none).
var loginModePools = connection.LoginModePoolIDs

// DisableImpact is what a 停用 would reach — the numbers the confirm dialog
// shows before anyone decides to cascade.
type DisableImpact struct {
	Channels int `json:"channels"` // 仍在跑的渠道数：级联停用会动到的
	Pools    int `json:"pools"`    // 它们投放到的站点数
	Supplies int `json:"supplies"` // 涉及的上传批次数
	Owners   int `json:"owners"`   // 涉及的供应商数
	// Managed 是其中所在站点会拒绝停用的渠道数（登录凭据接入的站点：远端
	// 策略不允许自助停用）——级联到那里会被顶回来，渠道进失联页。
	Managed int `json:"managed"`
}

// DisableImpactOf answers what disabling the scope would reach, counting only
// the channels still running (runningCond). Read-only.
func DisableImpactOf(ctx context.Context, orm *gorm.DB, scope DisableScope) (DisableImpact, error) {
	if orm == nil {
		return DisableImpact{}, gorm.ErrInvalidDB
	}
	tpls, err := scope.templates(ctx, orm)
	if err != nil || len(tpls) == 0 {
		return DisableImpact{}, err
	}
	var row struct {
		Channels, Supplies, Owners int64
	}
	if err := orm.WithContext(ctx).Table("nasub_channel c").
		Select("COUNT(*) AS channels, COUNT(DISTINCT c.supply_id) AS supplies, COUNT(DISTINCT c.owner_user_id) AS owners").
		Where("c.deleted_at = 0 AND c.template_id IN ? AND "+runningCond, tpls).
		Scan(&row).Error; err != nil {
		return DisableImpact{}, err
	}
	impact := DisableImpact{Channels: int(row.Channels), Supplies: int(row.Supplies), Owners: int(row.Owners)}
	if row.Channels == 0 {
		return impact, nil
	}
	running := "c.deleted_at = 0 AND c.template_id IN ? AND " + runningCond
	var pools int64
	if err := orm.WithContext(ctx).Table("nasub_channel_placement x").
		Joins("JOIN nasub_channel c ON c.id = x.channel_id AND c.deleted_at = 0").
		Where("x.deleted_at = 0 AND x.state = 'created' AND "+running, tpls).
		Distinct("x.pool_id").Count(&pools).Error; err != nil {
		return DisableImpact{}, err
	}
	impact.Pools = int(pools)
	if login := loginModePools(ctx, orm, runtime.Box()); len(login) > 0 {
		sites := make([]int64, 0, len(login))
		for id := range login {
			sites = append(sites, id)
		}
		slices.Sort(sites)
		var managed int64
		if err := orm.WithContext(ctx).Table("nasub_channel c").
			Where(running+" AND EXISTS (SELECT 1 FROM nasub_channel_placement mp WHERE mp.channel_id = c.id "+
				"AND mp.deleted_at = 0 AND mp.state = 'created' AND mp.pool_id IN ?)", tpls, sites).
			Distinct("c.id").Count(&managed).Error; err != nil {
			return DisableImpact{}, err
		}
		impact.Managed = int(managed)
	}
	return impact, nil
}

// DisableDone is what a cascade did.
type DisableDone struct {
	Channels int `json:"channels"`
	Pools    int `json:"pools"`
	Supplies int `json:"supplies"`
}

// DisableCascade stops every channel of the scope that is still running, the
// CAP way: their want_status and the placements' status_dirty land in one
// commit, and the push worker brings the sites in line (no inline fan-out —
// a group holds far too many channels for one request). The batches are then
// put through the usual rollup: while the snapshots still read 启用 nothing
// flips yet; the minute-level sweep finishes it once the sites have stopped.
// Audit carries the operator, the scope and how much was touched. Channels
// that were already stopped are not touched, and nothing is fast-pathed back
// on when the group/template is enabled again.
func DisableCascade(ctx context.Context, orm *gorm.DB, scope DisableScope, by int, byName string) (DisableDone, error) {
	impact, err := DisableImpactOf(ctx, orm, scope)
	if err != nil {
		return DisableDone{}, err
	}
	done := DisableDone{Channels: impact.Channels, Pools: impact.Pools, Supplies: impact.Supplies}
	if impact.Channels == 0 {
		return done, nil // 没有在跑的渠道：无事可做，也不留一条「停了 0 条」的审计
	}
	tpls, err := scope.templates(ctx, orm)
	if err != nil {
		return DisableDone{}, err
	}
	var ids []int
	if err := orm.WithContext(ctx).Table("nasub_channel c").
		Where("c.deleted_at = 0 AND c.template_id IN ? AND "+runningCond, tpls).
		Order("c.id").Pluck("c.id", &ids).Error; err != nil {
		return DisableDone{}, err
	}
	if err := CommitWantStatuses(ctx, orm, ids, 2); err != nil {
		return DisableDone{}, err
	}
	// 批次主表按子渠道实况校准（best-effort，失败只记日志——分钟级的兜底轮
	// 会再跑同一套派生）。
	var supplies []int
	if err := orm.WithContext(ctx).Model(&models.Channel{}).
		Where("id IN ? AND supply_id > 0", ids).Distinct().Pluck("supply_id", &supplies).Error; err != nil {
		logf("disable cascade: read the batches: %v", err)
		supplies = nil
	}
	for batch := range slices.Chunk(supplies, intentChunk) {
		SyncSupplyStatuses(withoutCancel(ctx), orm, batch)
	}
	target, id := scope.named()
	if err := audit.Write(ctx, orm, audit.Record{ActorID: by, ActorName: byName, Action: "channel.disable_cascade",
		Target: target, TargetID: id, Success: true,
		Detail: audit.Detail{"channels": done.Channels, "pools": done.Pools, "supplies": done.Supplies}}); err != nil {
		logf("disable cascade %s %s: audit: %v", target, id, err)
	}
	return done, nil
}
