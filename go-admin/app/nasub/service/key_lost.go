package service

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"go-admin/app/nasub/dbx"
	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/dto"
)

// 失联渠道的对账页（后台「失联渠道」，/nasub/admin/lost-channels）：
// 本地意图与站点现状未收敛的渠道行。老推送收敛管道的同款对账页在
// dc64fed 里随旧架构（批次主表/投放子表）退役，尺子在这里按新表结构
// （nasub_supply_key_channel 行 = 密钥×站点规则）重建：
//
//   - 意图面 = want_status + excluded + 四个生命周期脏标志；
//   - 现状面 = cached_status / remote_deleted 快照（状态回读轮每站翻清单
//     落的，站点侧带外改动 2 分钟内如实体现；本地下发成功即时写快照，
//     不存在「已送达但快照还旧」的假失联窗）；
//   - 推送面 = state 五态 + attempts。
//
// 不判失联的边界（每条都有来历，改前读 tests）：
//   - pending 且 attempts=0 是首推在途或 split 攒批纯等待——正常排队；
//   - cached=0（无快照）兜底到意图（老 remoteStatusExpr 同款）；
//   - want=2 + cached=3 不是失联：new-api 的 3 = 自动禁用，语义是「关」，
//     与意图停用对齐（老 P1 修复的回归保护）；
//   - 摘出行（excluded=1）不判状态类：聚批渠道的站点状态是同伴钥的，
//     与本钥无关；摘出/接回的下发走 status_dirty 归 delivery_pending。
//
// LostSourceExpr 的 CASE 按序短路、一行只归一类：先判推送面（终态失败/
// 重试中），再判删除，再判未送达，最后才是状态分歧——同一行命中多面时
// 以更靠前的来源为准。WHERE 直接放 CASE IS NOT NULL，分类与过滤共用
// 同一段表达式，永不两把尺子。
const LostSourceExpr = `CASE
	WHEN c.state = '` + models.SupplyKeyChannelFailed + `' THEN 'push_failed'
	WHEN c.state IN ('` + models.SupplyKeyChannelPending + `','` + models.SupplyKeyChannelPushing + `')
		AND c.attempts > 0 THEN 'push_retrying'
	WHEN c.remote_deleted = 1 THEN 'remote_deleted'
	WHEN c.state <> '` + models.SupplyKeyChannelRemoved + `'
		AND (c.status_dirty = 1 OR c.keys_dirty = 1 OR c.config_dirty = 1 OR c.want_delete = 1)
		THEN 'delivery_pending'
	WHEN c.state = '` + models.SupplyKeyChannelCreated + `' AND c.excluded = 0
		AND c.want_status = 1 AND c.cached_status IN (2, 3) THEN 'site_disabled'
	WHEN c.state = '` + models.SupplyKeyChannelCreated + `' AND c.excluded = 0
		AND c.want_status = 2 AND c.cached_status = 1 THEN 'still_enabled'
END`

// lostSourceAll 是来源筛选的白名单（六类；空 = 全部）。与 LostSourceExpr
// 的归类字面量一一对应；白名单外静默忽略（与 AdminChannels 的状态过滤
// 同口径）。
var lostSourceAll = []string{"push_failed", "push_retrying", "remote_deleted",
	"delivery_pending", "site_disabled", "still_enabled"}

// AdminLostChannels 失联渠道清单（服务端分页）：活行（未废弃、非 removed）
// 里 LostSourceExpr 归出类的行。可见域在路由层（SupplierGuard 挡供应商），
// 服务层不过滤。查询形态与 AdminChannels 同族（同 joins 同列面 + 来源与
// 快照时间），两个页面读同一批行永远对得上。
func (e *Keys) AdminLostChannels(ctx context.Context, req dto.AdminLostChannelGetReq,
	list *[]dto.AdminLostChannelItem, count *int64) error {
	q := e.Orm.WithContext(ctx).
		Table("nasub_supply_key_channel AS c").
		Joins("JOIN nasub_supply_key AS k ON k.id = c.supply_key_id").
		Joins("JOIN nasub_site AS s ON s.id = c.site_id").
		Where("c.abandoned = 0 AND c.state <> ? AND ("+LostSourceExpr+") IS NOT NULL",
			models.SupplyKeyChannelRemoved)
	if source := strings.TrimSpace(req.Source); slices.Contains(lostSourceAll, source) {
		q = q.Where("("+LostSourceExpr+") = ?", source)
	}
	if name := dbx.EscapeLike(strings.TrimSpace(req.SiteName)); name != "" {
		q = q.Where("s.name LIKE ?", "%"+name+"%")
	}
	if ct := strings.TrimSpace(req.ChannelType); ct != "" {
		q = q.Where("c.channel_type = ?", ct)
	}
	if l := dbx.EscapeLike(strings.TrimSpace(req.Label)); l != "" {
		q = q.Where("k.label LIKE ?", "%"+l+"%")
	}
	if name := dbx.EscapeLike(strings.TrimSpace(req.ChannelName)); name != "" {
		q = q.Where("c.channel_name LIKE ?", "%"+name+"%")
	}
	if owner := dbx.EscapeLike(strings.TrimSpace(req.Owner)); owner != "" {
		q = q.Where("k.owner_user_id IN (SELECT user_id FROM sys_user WHERE username LIKE ?)", "%"+owner+"%")
	}
	if req.Start > 0 {
		q = q.Where("c.updated_at >= ?", time.Unix(req.Start, 0))
	}
	if req.End > 0 {
		q = q.Where("c.updated_at < ?", time.Unix(req.End, 0))
	}
	if err := q.Count(count).Error; err != nil {
		e.Log.Errorf("nasub lost channels count: %s", err)
		return err
	}
	var rows []struct {
		SiteId          int
		Id              int
		SupplyKeyId     int
		SubmitId        string
		Label           string
		OwnerUserId     int
		State           string
		GroupName       string
		Models          string
		Split           int
		NewapiChannelId *int
		ChannelName     string
		Attempts        int
		LastError       string
		UpdatedAt       time.Time
		SiteName        string
		ChannelType     string
		LostSource      string
		WantStatus      int
		StatusDirty     bool
		Excluded        bool
		KeysDirty       bool
		ConfigDirty     bool
		CachedStatus    int
		CachedUsedQuota int64
		CachedUpdatedAt int64
		StateReadStatus string
		RemoteDeleted   bool
	}
	if err := dbx.PageScope(q.Select("c.id, c.supply_key_id, k.submit_id, k.label, k.owner_user_id, "+
		"c.state, c.group_name, c.models, c.split, c.newapi_channel_id, c.channel_name, c.attempts, "+
		"c.last_error, c.updated_at, c.site_id, c.channel_type, "+
		"("+LostSourceExpr+") AS lost_source, "+
		"c.want_status, c.status_dirty, c.excluded, c.keys_dirty, c.config_dirty, "+
		"c.cached_status, c.cached_used_quota, c.cached_updated_at, c.state_read_status, c.remote_deleted, "+
		"s.name AS site_name").
		Order("c.id DESC"), req.GetPageIndex(), req.GetPageSize()).
		Scan(&rows).Error; err != nil {
		e.Log.Errorf("nasub lost channels: %s", err)
		return err
	}
	// 提交人用户名：批内归属人一把查（用户已删给 u<id>，行不空）——与
	// AdminChannels 同一手法
	userIds := make([]int, 0, len(rows))
	seen := make(map[int]bool, len(rows))
	for i := range rows {
		if !seen[rows[i].OwnerUserId] {
			seen[rows[i].OwnerUserId] = true
			userIds = append(userIds, rows[i].OwnerUserId)
		}
	}
	names := make(map[int]string, len(userIds))
	if len(userIds) > 0 {
		var users []struct {
			UserId   int
			Username string
		}
		if err := e.Orm.WithContext(ctx).Table("sys_user").
			Where("user_id IN ?", userIds).Select("user_id, username").
			Scan(&users).Error; err != nil {
			e.Log.Errorf("nasub lost channels owner names: %s", err)
			return err
		}
		for i := range users {
			names[users[i].UserId] = users[i].Username
		}
	}
	out := make([]dto.AdminLostChannelItem, 0, len(rows))
	siteSet := make(map[int64]bool, len(rows))
	chIds := make([]int64, 0, len(rows))
	for i := range rows {
		if rows[i].NewapiChannelId != nil {
			siteSet[int64(rows[i].SiteId)] = true
			chIds = append(chIds, int64(*rows[i].NewapiChannelId))
		}
	}
	siteIds := make([]int64, 0, len(siteSet))
	for id := range siteSet {
		siteIds = append(siteIds, id)
	}
	usedOf := e.channelUsedOf(ctx, siteIds, chIds)
	for i := range rows {
		name := names[rows[i].OwnerUserId]
		if name == "" {
			name = fmt.Sprintf("u%d", rows[i].OwnerUserId)
		}
		var used float64
		if rows[i].NewapiChannelId != nil {
			used = usedOf[int64(rows[i].SiteId)][int64(*rows[i].NewapiChannelId)]
		}
		out = append(out, dto.AdminLostChannelItem{
			AdminSupplyKeyChannelItem: dto.AdminSupplyKeyChannelItem{
				SupplyKeyChannelItem: dto.SupplyKeyChannelItem{
					Id: rows[i].Id, SupplyKeyId: rows[i].SupplyKeyId,
					SiteId: rows[i].SiteId, SiteName: rows[i].SiteName, State: rows[i].State,
					GroupName: rows[i].GroupName, Models: frozenModelsCount(rows[i].Models),
					ModelNames: frozenModelNames(rows[i].Models),
					Split:      rows[i].Split, NewapiChannelId: rows[i].NewapiChannelId,
					ChannelName: rows[i].ChannelName, Attempts: rows[i].Attempts,
					LastError: rows[i].LastError, UpdatedAt: rows[i].UpdatedAt.Unix(),
					WantStatus: rows[i].WantStatus, StatusDirty: rows[i].StatusDirty,
					Excluded: rows[i].Excluded, KeysDirty: rows[i].KeysDirty,
					ConfigDirty:  rows[i].ConfigDirty,
					CachedStatus: rows[i].CachedStatus, CachedUsedQuota: rows[i].CachedUsedQuota,
					StateReadStatus: rows[i].StateReadStatus,
					UsedUsd:         used,
					RemoteDeleted:   rows[i].RemoteDeleted,
				},
				SubmitId: rows[i].SubmitId, Label: rows[i].Label, OwnerName: name,
			},
			ChannelType:     rows[i].ChannelType,
			LostSource:      rows[i].LostSource,
			CachedUpdatedAt: rows[i].CachedUpdatedAt,
		})
	}
	*list = out
	return nil
}
