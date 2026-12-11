package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"go-admin/app/nasub/dbx"
	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/dto"
)

// admin_logs.go —— 「请求日志」平铺明细的服务面，两个入口共用一份核心：
//
//   - 后台「请求日志」（配置与运维目录，AdminLogs）：跨提交跨站点
//     全库读，运维检索面；
//   - 工作台「请求日志」（渠道目录，PortalLogs）：家族口径——供应商
//     （Level 1）= 自己 + 名下子供应商（sys_user.create_by 链），子供应
//     商 = 仅自己。可见面由服务端写死（ownerScope），portal 侧不接受任
//     何归属参数。
//
// 与密钥管理页「按提交收窄」的请求日志互为补充——那把日志挂在提交明细
// 弹窗里，这里是平铺的检索面：标签模糊、模型名精确、时间范围必填。
//
// 形态刻意与清单页不同：不 COUNT、不给总数——数大范围的行数正是日志表
// 不该跑的查询（明细表只插不改、保留期外整段删），续页走游标键集
// （created_at/log_id/site_id 三键倒序，元组严格小于游标行），第一页从
// 范围顶端（最新）起。多取一行判断 next，行集仍只回 limit 条。
//
// 归属随行：行上带批次（标签 + 主表行 id）与提交人（用户名，用户已删给
// u<id>）——清单里每一行都要能指回它属于谁。
func (e *Keys) AdminLogs(ctx context.Context, req dto.AdminLogGetReq, out *dto.AdminLogPage) error {
	var owners []int
	if req.FamilyOwner > 0 {
		owners = e.ownerScope(ctx, req.FamilyOwner)
	}
	if err := e.logsPage(ctx, owners, req, out); err != nil {
		return err
	}
	return e.markLogSubSuppliers(ctx, out)
}

// PortalLogs 工作台「请求日志」：家族可见集（ownerScope——供应商带名下
// 子供应商，子供应商仅自己；范围恒非空，不会放空成「不加过滤」）。
func (e *Keys) PortalLogs(ctx context.Context, callerId int, req dto.AdminLogGetReq, out *dto.AdminLogPage) error {
	if err := e.logsPage(ctx, e.ownerScope(ctx, callerId), req, out); err != nil {
		return err
	}
	return e.markLogSubSuppliers(ctx, out)
}

// OwnPortalLogs 本人日志：归属只取登录身份，忽略客户端传入的归属参数。
func (e *Keys) OwnPortalLogs(ctx context.Context, callerId int, req dto.AdminLogGetReq, out *dto.AdminLogPage) error {
	if callerId <= 0 {
		return verrf("无权访问")
	}
	req.Owner = callerId
	req.FamilyOwner = 0
	req.Supplier = ""
	return e.logsPage(ctx, []int{callerId}, req, out)
}

func (e *Keys) markLogSubSuppliers(ctx context.Context, out *dto.AdminLogPage) error {
	ids := []int{}
	for _, row := range out.List {
		ids = append(ids, row.OwnerUserId)
	}
	if len(ids) == 0 {
		return nil
	}
	var profiles []models.PortalProfile
	if err := e.Orm.WithContext(ctx).Where("user_id IN ?", ids).Find(&profiles).Error; err != nil {
		return err
	}
	subs := map[int]bool{}
	for _, profile := range profiles {
		subs[profile.UserId] = profile.Level == models.LevelSub
	}
	for i := range out.List {
		out.List[i].OwnerIsSubSupplier = subs[out.List[i].OwnerUserId]
	}
	return nil
}

// logsPage 明细查询主体（owners = nil 表示不过滤归属：后台全库口径）。
func (e *Keys) logsPage(ctx context.Context, owners []int, req dto.AdminLogGetReq, out *dto.AdminLogPage) error {
	if req.Start <= 0 || req.End <= req.Start {
		return verrf("时间范围不合法")
	}
	if req.End-req.Start > models.KeyLogRetentionSec {
		return verrf("时间范围最多 %d 天", models.KeyLogRetentionSec/86400)
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 200 {
		limit = 200
	}

	q := e.Orm.WithContext(ctx).
		Table("nasub_key_request_log AS l").
		Joins("JOIN nasub_site AS s ON s.id = l.site_id").
		Joins("LEFT JOIN nasub_supply_key AS k ON k.id = l.supply_key_id").
		Joins("LEFT JOIN nasub_supply_key_channel AS ch ON ch.id = l.channel_row_id AND ch.supply_key_id = l.supply_key_id AND ch.site_id = l.site_id").
		Joins("LEFT JOIN nasub_channel_types AS ct ON ct.value = k.channel_type").
		Where("l.created_at >= ? AND l.created_at < ?", req.Start, req.End)
	if owners != nil {
		q = q.Where("l.owner_user_id IN ?", owners)
	}
	if name := strings.TrimSpace(req.Supplier); name != "" {
		q = q.Where("l.owner_user_id IN (SELECT user_id FROM sys_user WHERE username LIKE ?"+dbx.LikeEscape(e.Orm)+")", "%"+dbx.EscapeLike(name)+"%")
	}
	if category := strings.TrimSpace(req.ChannelType); category != "" {
		pattern := "%" + dbx.EscapeLike(category) + "%"
		q = q.Where("(k.channel_type LIKE ?"+dbx.LikeEscape(e.Orm)+" OR ct.name LIKE ?"+dbx.LikeEscape(e.Orm)+")", pattern, pattern)
	}
	if name := dbx.EscapeLike(strings.TrimSpace(req.ChannelName)); name != "" {
		q = q.Where("ch.channel_name LIKE ?"+dbx.LikeEscape(e.Orm), "%"+name+"%")
	}
	if name := dbx.EscapeLike(strings.TrimSpace(req.SiteName)); name != "" {
		q = q.Where("s.name LIKE ?"+dbx.LikeEscape(e.Orm), "%"+name+"%")
	}
	if req.Owner > 0 {
		// 提交人收窄：与可见域 AND（工作台面 = 家族内挑一个；后台面 =
		// 全库挑一个）
		q = q.Where("l.owner_user_id = ?", req.Owner)
	}
	if l := dbx.EscapeLike(strings.TrimSpace(req.Label)); l != "" {
		q = q.Where("k.label LIKE ?", "%"+l+"%")
	}
	if mn := strings.TrimSpace(req.ModelName); mn != "" {
		q = q.Where("l.model_name = ?", mn)
	}
	if req.CursorAt > 0 {
		// 键集续页：排序键元组严格小于游标行（与 ORDER BY 三键倒序一一对应）
		q = q.Where("(l.created_at, l.log_id, l.site_id) < (?, ?, ?)",
			req.CursorAt, req.CursorLogId, req.CursorSiteId)
	}

	// 多取一行：第 limit+1 行存在才有下一页
	var rows []struct {
		PushModels       string
		ChannelType      string
		ChannelTypeName  string
		ChannelName      string
		SiteId           int64
		CreatedAt        int64
		LogId            int64
		SupplyKeyId      int
		SupplyLabel      *string
		OwnerUserId      int
		ModelName        string
		PromptTokens     int64
		CompletionTokens int64
		Quota            int64
		UseTime          int64
		SiteName         string
		QuotaPerUnit     float64
	}
	if err := q.Select("COALESCE(ch.models, '[]') AS push_models, COALESCE(k.channel_type, '') AS channel_type, COALESCE(ct.name, '') AS channel_type_name, COALESCE(ch.channel_name, '') AS channel_name, l.site_id, l.created_at, l.log_id, l.supply_key_id, k.label AS supply_label, " +
		"l.owner_user_id, l.model_name, l.prompt_tokens, l.completion_tokens, l.quota, l.use_time, " +
		"s.name AS site_name, s.quota_per_unit").
		Order("l.created_at DESC, l.log_id DESC, l.site_id DESC").
		Limit(limit + 1).
		Scan(&rows).Error; err != nil {
		e.Log.Errorf("nasub admin logs: %s", err)
		return err
	}

	next := (*dto.AdminLogCursor)(nil)
	if len(rows) > limit {
		last := rows[limit-1]
		next = &dto.AdminLogCursor{CreatedAt: last.CreatedAt, LogId: last.LogId, SiteId: last.SiteId}
		rows = rows[:limit]
	}

	// 提交人用户名：页内归属人一把查（用户已删给 u<id>，行不空）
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
			e.Log.Errorf("nasub admin logs owner names: %s", err)
			return err
		}
		for i := range users {
			names[users[i].UserId] = users[i].Username
		}
	}

	list := make([]dto.AdminLogItem, 0, len(rows))
	for i := range rows {
		name := names[rows[i].OwnerUserId]
		if name == "" {
			name = fmt.Sprintf("u%d", rows[i].OwnerUserId)
		}
		// 站点换算单位：未取过的按 new-api 默认 500000 兜底（与按提交的
		// 请求日志同口径）
		unit := rows[i].QuotaPerUnit
		if unit <= 0 {
			unit = 500000
		}
		pushModels := []string{}
		if err := json.Unmarshal([]byte(rows[i].PushModels), &pushModels); err != nil {
			pushModels = []string{}
		}
		list = append(list, dto.AdminLogItem{
			PushModels:  pushModels,
			ChannelType: rows[i].ChannelType, ChannelTypeName: rows[i].ChannelTypeName,
			ChannelName: rows[i].ChannelName,
			SiteId: rows[i].SiteId, SiteName: rows[i].SiteName,
			LogId:       rows[i].LogId,
			SupplyKeyId: rows[i].SupplyKeyId, SupplyLabel: derefStr(rows[i].SupplyLabel),
			OwnerUserId: rows[i].OwnerUserId, OwnerName: name,
			ModelName:    rows[i].ModelName,
			PromptTokens: rows[i].PromptTokens, CompletionTokens: rows[i].CompletionTokens,
			Quota: rows[i].Quota, QuotaUsd: float64(rows[i].Quota) / unit,
			UseTime: rows[i].UseTime, CreatedAt: rows[i].CreatedAt,
		})
	}
	*out = dto.AdminLogPage{List: list, Next: next}
	return nil
}

// derefStr 解引用可空字符串（LEFT JOIN 的标签列：密钥行不在了给空）。
func derefStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
