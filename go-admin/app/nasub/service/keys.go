package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"gorm.io/gorm"

	"go-admin/app/nasub/dbx"
	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/dto"
	"go-admin/app/nasub/service/syncinfra"
)

// keys.go —— 上传密钥（供应商工作台「上传密钥」页）。一次提交 = 一个标签
// + N 把密钥；推送面在提交那一刻展开：每把密钥 × 每条「启用站点 × 启用
// 规则 × 有可推模型」一行渠道任务（nasub_supply_key_channel），落库即排队，
// 推送由 keys_push 的 worker 异步完成——本服务只管受理与回执。
//
// 启用的三方过滤都在这里收口：站点 enabled、规则 enabled、模型 = 分类目录
// 启用名单剔除规则明细里停用的行（不在明细 = 面值推送，EffectiveRate 同一
// 口径）。分组与分流不来自上传人——分组是规则的上游分组，分流是规则的聚
// 批阈值，上传人只给标签（可空，自动生成）与密钥。

// nameAlphabet 是推送名随机段的字母表：去掉 i/l/o/0/1 的易混字符，32 个。
const nameAlphabet = "abcdefghjkmnpqrstuvwxyz23456789"

// Keys 上传密钥（工作台路由组，WorkbenchGuard 在路由层挡无档案账号）。
type Keys struct {
	service.Service
}

// UploadOptions 上号选项：上传页的分类候选——只有「启用站点 × 启用规则 ×
// 有可推模型 × 有类型码」的分类（供应商在这里只能看到接得了单的分类，
// 不是管理目录），groups/models 是命中并集（分组胶囊与模型范围的候选源，
// 只能从启用站点启用的渠道里选的口径由这份数据本身保证）。逻辑复用
// ChannelTypes.UploadList，这里只是把它从管理面搬到工作台面并收窄成
// 上传页需要的形状。
func (e *Keys) UploadOptions(ctx context.Context, list *[]dto.SupplyKeyUploadOption) error {
	ct := ChannelTypes{Service: e.Service}
	views := make([]dto.ChannelTypeView, 0)
	if err := ct.UploadList(ctx, &views); err != nil {
		return err
	}
	out := make([]dto.SupplyKeyUploadOption, 0, len(views))
	for _, v := range views {
		out = append(out, dto.SupplyKeyUploadOption{
			Value: v.Value, Name: v.Name, TypeCode: v.TypeCode,
			Groups: v.Groups, Models: v.Models,
		})
	}
	*list = out
	return nil
}

// Create 受理一次上传：校验分类（启用 + 有类型码）→ 解析密钥 → 匹配启用
// 站点规则 → 单事务落密钥主表与渠道子表 → 提交后尽力投递推送 kick。回执
// 只说「排了哪些任务」，渠道在各站点陆续建成是 worker 的事。
func (e *Keys) Create(ctx context.Context, callerId int, req dto.SupplyKeyCreateReq) (*dto.SupplyKeyCreateResult, error) {
	// ---- 1. 分类：启用目录 + 类型码 ----
	var ct models.ChannelType
	if err := e.Orm.WithContext(ctx).Where("value = ?", strings.TrimSpace(req.ChannelType)).
		First(&ct).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, verrf("渠道分类不存在或已停用")
		}
		e.Log.Errorf("nasub supply key catalog: %s", err)
		return nil, err
	}
	if !ct.Enabled {
		return nil, verrf("渠道分类不存在或已停用")
	}
	if ct.TypeCode <= 0 {
		return nil, verrf("该分类未配置类型码，无法推送，请联系管理员补全")
	}

	// ---- 2. 标签：留空自动生成（PushName 口径）----
	label, err := validSubmitLabel(req.Label)
	if err != nil {
		return nil, err
	}

	// ---- 3. 密钥解析 ----
	keys, err := parseSubmitKeys(req.Mode, req.Key)
	if err != nil {
		return nil, err
	}

	// ---- 4. 幂等：同 SubmitId 已受理过 = 回放，不重复建行 ----
	submitId := strings.TrimSpace(req.RequestID)
	if len(submitId) > 64 {
		return nil, verrf("幂等键过长（最多 64 个字符）")
	}
	if submitId == "" {
		// 没带幂等键的提交也必须有行键（(submit_id, line_no) 唯一索引的
		// 一半）——服务端补一个随机键，等效于放弃回放保护。
		submitId = "svr-" + randHex(12)
	}
	if res, ok, err := e.replay(ctx, submitId); err != nil {
		return nil, err
	} else if ok {
		return res, nil
	}

	// ---- 5. 匹配：启用站点 × 启用规则 × 可推模型 ----
	matches, skipped, err := e.matchRules(ctx, ct.Value, len(keys))
	if err != nil {
		return nil, err
	}

	if req.Rpm < 0 || req.Rpm > models.SupplyKeyRpmMax || utf8.RuneCountInString(req.Condition) > models.SupplyKeyConditionMax || utf8.RuneCountInString(req.Remark) > models.SupplyKeyRemarkMax {
		return nil, verrf("高级选项超出允许范围")
	}
	allowed := map[string]bool{}
	for _, m := range matches {
		var names []string
		_ = json.Unmarshal([]byte(m.modelsJSON), &names)
		for _, name := range names {
			allowed[name] = true
		}
	}
	selected := map[string]bool{}
	for _, name := range req.Models {
		if !allowed[name] {
			return nil, verrf("所选模型不可用")
		}
		selected[name] = true
	}
	filtered := make([]matchRuleMatch, 0, len(matches))
	for _, m := range matches {
		if req.Group != "" {
			found := false
			for _, group := range strings.Split(m.group, ",") {
				if strings.TrimSpace(group) == req.Group {
					found = true
				}
			}
			if !found {
				continue
			}
			m.group = req.Group
		}
		if len(selected) > 0 {
			var names []string
			_ = json.Unmarshal([]byte(m.modelsJSON), &names)
			keep := []string{}
			for _, name := range names {
				if selected[name] {
					keep = append(keep, name)
				}
			}
			if len(keep) == 0 {
				continue
			}
			raw, _ := json.Marshal(keep)
			m.modelsJSON = string(raw)
			m.modelCount = len(keep)
		}
		filtered = append(filtered, m)
	}
	matches = filtered
	if len(matches) == 0 {
		// 一条命中的都没有：不落库——本设计在上传那一刻物化推送面，没有
		// 子表行的密钥永远不会被推（之后启用规则不追溯存量），受理它只会
		// 造死行。拒绝并把原因带回给提交人。
		if len(skipped) == 0 {
			return nil, verrf("没有启用的站点规则可推送该分类")
		}
		reasons := make([]string, 0, len(skipped))
		for i := range skipped {
			reasons = append(reasons, skipped[i].SiteName+"："+skipped[i].Reason)
		}
		return nil, verrf("没有站点接单：%s", strings.Join(reasons, "；"))
	}

	// ---- 6. 落库：主表一把一行，子表每命中规则一行 ----
	box, err := requireMasterBox()
	if err != nil {
		return nil, err
	}
	tag := PushName(label)
	err = e.Orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		byKey := make(map[string]*models.SupplyKey, len(keys))
		for i, key := range keys {
			row := &models.SupplyKey{
				OwnerUserId: callerId, Label: tag, ChannelType: ct.Value,
				Condition: strings.TrimSpace(req.Condition), Remark: strings.TrimSpace(req.Remark), Rpm: req.Rpm,
				KeySealed: box.Seal("supply_key", []byte(key)),
				SubmitId:  submitId, LineNo: i, Status: models.SupplyKeyStatusOn,
			}
			row.CreateBy = callerId
			if err := tx.Create(row).Error; err != nil {
				return err
			}
			byKey[key] = row
		}
		for _, m := range matches {
			for _, key := range keys {
				sub := &models.SupplyKeyChannel{
					SupplyKeyId: byKey[key].Id, SiteId: m.siteId, RuleId: m.ruleId,
					ChannelType: ct.Value, GroupName: m.group, Models: m.modelsJSON,
					Split: m.split, State: models.SupplyKeyChannelPending, Rpm: req.Rpm,
					ChannelName:   PushName(label),
					Remark:        fmt.Sprintf("portal:u%d:%s", callerId, randHex(8)),
					NextAttemptAt: time.Now().Unix(),
				}
				if err := tx.Create(sub).Error; err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		// 并发重发撞了唯一索引：再查一次，命中即按回放口径答复——重复提交
		// 不是错误，是网络抖动后的重试。
		if res, ok, rerr := e.replay(ctx, submitId); rerr == nil && ok {
			return res, nil
		}
		e.Log.Errorf("nasub supply key create: %s", err)
		return nil, err
	}

	// ---- 7. 提交后：尽力投递推送 kick（sweep 是兜底，投递失败只慢不丢）----
	if q := runtime.Queue(); q != nil {
		for _, m := range matches {
			if err := q.EnqueueKeyPush(ctx, syncinfra.KeyPushPayload{SiteId: m.siteId, RuleId: m.ruleId}); err != nil {
				e.Log.Warnf("nasub supply key kick site=%d rule=%d: %s", m.siteId, m.ruleId, err)
			}
		}
	}

	tasks := len(matches) * len(keys)
	out := &dto.SupplyKeyCreateResult{
		Label: tag, KeyCount: len(keys), Tasks: tasks,
		Matches: make([]dto.SupplyKeyMatch, 0, len(matches)),
		Skipped: skipped,
	}
	for _, m := range matches {
		out.Matches = append(out.Matches, dto.SupplyKeyMatch{
			SiteId: m.siteId, SiteName: m.siteName, Group: m.group,
			Split: m.split, Models: m.modelCount, Keys: len(keys),
		})
	}
	return out, nil
}

// ---- 查询：只查自己的提交（owner_user_id = 调用者），密钥明文永不回显 ----

// List 我提交的密钥清单（服务端分页，按 submit_id 聚合）：一行一次提交
// ——标签、分类、密钥数与渠道任务的推进计数（待推/已建成/失败现查现算，
// 不落冗余列）。label 模糊、分类精确过滤；最新提交排最前。
func (e *Keys) List(ctx context.Context, callerId int, req dto.SupplyKeyGetPageReq,
	list *[]dto.SupplyKeyItem, count *int64) error {
	return e.listSubmits(ctx, e.ownerScope(ctx, callerId), req.Pagination, req.Label, req.ChannelType, req.Owner, list, count)
}

// AdminList 后台「密钥管理」清单：全部供应商的提交（归属人随行——用户
// 名在 listSubmits 里统一回填），label 模糊、分类精确、提交人用户名模糊
// 过滤。可见域在路由层（SupplierGuard 挡供应商，admin 专用），服务层不
// 再做可见域过滤。
func (e *Keys) AdminList(ctx context.Context, req dto.AdminSupplyKeyGetPageReq,
	list *[]dto.AdminSupplyKeyItem, count *int64) error {
	var ownerIds []int
	if owner := strings.TrimSpace(req.Owner); owner != "" {
		if err := e.Orm.WithContext(ctx).Table("sys_user").
			Where("username LIKE ? AND deleted_at = 0", "%"+dbx.EscapeLike(owner)+"%").
			Pluck("user_id", &ownerIds).Error; err != nil {
			e.Log.Errorf("nasub admin keys owners: %s", err)
			return err
		}
		if len(ownerIds) == 0 {
			*list = []dto.AdminSupplyKeyItem{}
			*count = 0
			return nil
		}
	}
	base := make([]dto.SupplyKeyItem, 0)
	if err := e.listSubmits(ctx, ownerIds, req.Pagination, req.Label, req.ChannelType, 0, &base, count); err != nil {
		return err
	}
	out := make([]dto.AdminSupplyKeyItem, 0, len(base))
	for i := range base {
		out = append(out, dto.AdminSupplyKeyItem{SupplyKeyItem: base[i]})
	}
	*list = out
	return nil
}

// listSubmits 清单核心：按提交聚合的分页行 + 现查的推进计数/用量/状态聚
// 合。ownerIds nil = 后台全量（路由层 SupplierGuard 挡供应商）；非 nil =
// 工作台可见域。owner > 0 在可见域内按提交人收窄（工作台「密钥管理」的
// 提交人筛选项）。归属人 id/用户名随行（MIN(owner_user_id)：一次提交单
// 一归属）。
func (e *Keys) listSubmits(ctx context.Context, ownerIds []int, page dto.Pagination,
	label, channelType string, owner int, list *[]dto.SupplyKeyItem, count *int64) error {
	cond := func(q *gorm.DB) *gorm.DB {
		if ownerIds != nil {
			q = q.Where("owner_user_id IN ?", ownerIds)
		}
		if owner > 0 {
			q = q.Where("owner_user_id = ?", owner)
		}
		if ct := strings.TrimSpace(channelType); ct != "" {
			q = q.Where("channel_type = ?", ct)
		}
		if l := dbx.EscapeLike(strings.TrimSpace(label)); l != "" {
			q = q.Where("label LIKE ?", "%"+l+"%")
		}
		return q
	}
	// 提交总数：DISTINCT submit_id——同一提交的 N 把密钥在表里就是 N 行
	if err := cond(e.Orm.WithContext(ctx).Model(&models.SupplyKey{})).
		Distinct("submit_id").Count(count).Error; err != nil {
		e.Log.Errorf("nasub supply key list count: %s", err)
		return err
	}

	var rows []struct {
		SubmitId    string
		Label       string
		ChannelType string
		OwnerUserId int
		KeyCount    int
	}
	q := cond(e.Orm.WithContext(ctx).Model(&models.SupplyKey{})).
		Select("submit_id, label, channel_type, MIN(owner_user_id) AS owner_user_id, COUNT(*) AS key_count").
		Group("submit_id, label, channel_type").
		Order("MIN(id) DESC")
	if err := dbx.PageScope(q, page.GetPageIndex(), page.GetPageSize()).Scan(&rows).Error; err != nil {
		e.Log.Errorf("nasub supply key list: %s", err)
		return err
	}

	out := make([]dto.SupplyKeyItem, 0, len(rows))
	if len(rows) > 0 {
		submitIds := make([]string, 0, len(rows))
		for i := range rows {
			submitIds = append(submitIds, rows[i].SubmitId)
		}
		// 提交时间：按 id 序取每个提交的首行 created_at（MIN(datetime) 的
		// 返回形态随驱动漂移，直接取列最稳）
		var keyRows []struct {
			SubmitId  string
			CreatedAt time.Time
		}
		if err := e.Orm.WithContext(ctx).Model(&models.SupplyKey{}).
			Where("submit_id IN ?", submitIds).Order("id ASC").
			Scan(&keyRows).Error; err != nil {
			e.Log.Errorf("nasub supply key list times: %s", err)
			return err
		}
		firstAt := make(map[string]time.Time, len(rows))
		keyIdsBySubmit := make(map[string][]int, len(rows))
		statusBySubmit := make(map[string]int, len(rows))
		updatedBySubmit := make(map[string]int64, len(rows))
		for i := range keyRows {
			if _, ok := firstAt[keyRows[i].SubmitId]; !ok {
				firstAt[keyRows[i].SubmitId] = keyRows[i].CreatedAt
			}
		}
		// 状态/换钥时间/行 id：主表行整批取（清单的 lifecycle 面）
		var metaRows []models.SupplyKey
		if err := e.Orm.WithContext(ctx).Where("submit_id IN ?", submitIds).
			Order("id ASC").Find(&metaRows).Error; err != nil {
			e.Log.Errorf("nasub supply key list meta: %s", err)
			return err
		}
		for i := range metaRows {
			keyIdsBySubmit[metaRows[i].SubmitId] = append(keyIdsBySubmit[metaRows[i].SubmitId], metaRows[i].Id)
			// 状态聚合保守口径：一行停用整批算停用——前端按提交整批下发启停，
			// 混合批次只可能来自历史局部失败；显示停用不撒谎，开关一开即整批启用
			if _, ok := statusBySubmit[metaRows[i].SubmitId]; !ok {
				statusBySubmit[metaRows[i].SubmitId] = models.SupplyKeyStatusOn
			}
			if metaRows[i].Status == models.SupplyKeyStatusOff {
				statusBySubmit[metaRows[i].SubmitId] = models.SupplyKeyStatusOff
			}
			if u := metaRows[i].KeyUpdatedAt; u > updatedBySubmit[metaRows[i].SubmitId] {
				updatedBySubmit[metaRows[i].SubmitId] = u
			}
		}
		// 推进计数：子表按 (提交, 状态) 一把抓——不逐行 N+1
		var counts []struct {
			SubmitId string
			State    string
			N        int
		}
		if err := e.Orm.WithContext(ctx).
			Table("nasub_supply_key_channel AS c").
			Joins("JOIN nasub_supply_key AS k ON k.id = c.supply_key_id").
			Select("k.submit_id AS submit_id, c.state AS state, COUNT(*) AS n").
			Where("k.submit_id IN ?", submitIds).
			Group("k.submit_id, c.state").Scan(&counts).Error; err != nil {
			e.Log.Errorf("nasub supply key list counts: %s", err)
			return err
		}
		type tally struct{ tasks, pending, pushed, failed int }
		tallies := make(map[string]*tally, len(rows))
		for i := range counts {
			t, ok := tallies[counts[i].SubmitId]
			if !ok {
				t = &tally{}
				tallies[counts[i].SubmitId] = t
			}
			t.tasks += counts[i].N
			switch counts[i].State {
			case models.SupplyKeyChannelPending, models.SupplyKeyChannelPushing:
				t.pending += counts[i].N
			case models.SupplyKeyChannelCreated:
				t.pushed += counts[i].N
			case models.SupplyKeyChannelFailed:
				t.failed += counts[i].N
			}
		}
		// 用量聚合：同步抄回的消费日志按提交汇总（数据源 = key_request_log）
		var sums []struct {
			SubmitId   string
			Logs       int64
			Prompt     int64
			Completion int64
			Quota      int64
		}
		if err := e.Orm.WithContext(ctx).
			Table("nasub_key_request_log AS l").
			Joins("JOIN nasub_supply_key AS k ON k.id = l.supply_key_id").
			Select("k.submit_id AS submit_id, COUNT(*) AS logs, "+
				"COALESCE(SUM(l.prompt_tokens),0) AS prompt, "+
				"COALESCE(SUM(l.completion_tokens),0) AS completion, "+
				"COALESCE(SUM(l.quota),0) AS quota").
			Where("k.submit_id IN ?", submitIds).
			Group("k.submit_id").Scan(&sums).Error; err != nil {
			e.Log.Errorf("nasub supply key list sums: %s", err)
			return err
		}
		type usage struct{ logs, prompt, completion, quota int64 }
		usages := make(map[string]*usage, len(rows))
		for i := range sums {
			usages[sums[i].SubmitId] = &usage{
				logs: sums[i].Logs, prompt: sums[i].Prompt,
				completion: sums[i].Completion, quota: sums[i].Quota,
			}
		}
		// 渠道消耗汇总（日志口径，与结算账单同源）：名下请求日志按站点聚合
		// 折美元合计——日志同步每 60 秒一轮；聚批渠道的用量在日志里按渠道
		// 归属，天然不按行重复累计（快照口径的 channels.used_quota 站点侧
		// 不一定维护，已弃用）
		var siteSums []struct {
			SubmitId string
			SiteId   int64
			Quota    int64
		}
		if err := e.Orm.WithContext(ctx).
			Table("nasub_key_request_log AS l").
			Joins("JOIN nasub_supply_key AS k ON k.id = l.supply_key_id").
			Select("k.submit_id AS submit_id, l.site_id, SUM(l.quota) AS quota").
			Where("k.submit_id IN ?", submitIds).
			Group("k.submit_id, l.site_id").Scan(&siteSums).Error; err != nil {
			e.Log.Errorf("nasub supply key list channel sums: %s", err)
			return err
		}
		units := e.siteUnits(ctx)
		chanUsed := make(map[string]float64, len(rows))
		for i := range siteSums {
			chanUsed[siteSums[i].SubmitId] += usedUsd(siteSums[i].Quota, units[siteSums[i].SiteId])
		}
		// 提交人用户名：批内归属人一把查（用户已删给 u<id>，行不空）——
		// 后台「密钥管理」与工作台「密钥管理」两面的行都要带
		userIds := make([]int, 0, len(rows))
		seenOwner := make(map[int]bool, len(rows))
		for i := range rows {
			if !seenOwner[rows[i].OwnerUserId] {
				seenOwner[rows[i].OwnerUserId] = true
				userIds = append(userIds, rows[i].OwnerUserId)
			}
		}
		ownerNames := make(map[int]string, len(userIds))
		if len(userIds) > 0 {
			var users []struct {
				UserId   int
				Username string
			}
			if err := e.Orm.WithContext(ctx).Table("sys_user").
				Where("user_id IN ?", userIds).Select("user_id, username").
				Scan(&users).Error; err != nil {
				e.Log.Errorf("nasub supply key list owner names: %s", err)
				return err
			}
			for i := range users {
				ownerNames[users[i].UserId] = users[i].Username
			}
		}
		for i := range rows {
			ownerName := ownerNames[rows[i].OwnerUserId]
			if ownerName == "" {
				ownerName = fmt.Sprintf("u%d", rows[i].OwnerUserId)
			}
			item := dto.SupplyKeyItem{
				SubmitId: rows[i].SubmitId, Label: rows[i].Label,
				ChannelType: rows[i].ChannelType, KeyCount: rows[i].KeyCount,
				Status:      statusBySubmit[rows[i].SubmitId],
				KeyIds:      keyIdsBySubmit[rows[i].SubmitId],
				OwnerUserId: rows[i].OwnerUserId, OwnerName: ownerName,
			}
			if at := firstAt[rows[i].SubmitId]; !at.IsZero() {
				item.CreatedAt = at.Unix()
			}
			if u := updatedBySubmit[rows[i].SubmitId]; u > 0 {
				item.KeyUpdatedAt = u
			}
			if t := tallies[rows[i].SubmitId]; t != nil {
				item.Tasks, item.Pending, item.Pushed, item.Failed = t.tasks, t.pending, t.pushed, t.failed
			}
			if u := usages[rows[i].SubmitId]; u != nil {
				item.LogCount = u.logs
				item.UsedPromptTokens, item.UsedCompletionTokens, item.UsedQuota = u.prompt, u.completion, u.quota
			}
			item.ChannelUsedUsd = chanUsed[rows[i].SubmitId]
			out = append(out, item)
		}
	}
	*list = out
	return nil
}

// KeyChannels 一次提交的渠道子表明细（服务端分页）：站点名实时 join，
// state 过滤（pending/pushing/created/failed；空 = 全部）。提交须属于
// 调用者——越权与不存在同一口径 404 式拒绝。
func (e *Keys) KeyChannels(ctx context.Context, callerId int, req dto.SupplyKeyChannelGetReq,
	list *[]dto.SupplyKeyChannelItem, count *int64) error {
	scope := e.ownerScope(ctx, callerId)
	var owned int64
	if err := e.Orm.WithContext(ctx).Model(&models.SupplyKey{}).
		Where("submit_id = ? AND owner_user_id IN ?", req.SubmitId, scope).
		Count(&owned).Error; err != nil {
		e.Log.Errorf("nasub key channels owner: %s", err)
		return err
	}
	if owned == 0 {
		return verrf("提交不存在")
	}
	return e.keyChannelsCore(ctx, req, list, count)
}

// AdminKeyChannels 后台「密钥管理」的渠道明细：同核心，无可见域过滤
// （路由层 SupplierGuard 挡供应商）。提交不存在同一口径拒绝。
func (e *Keys) AdminKeyChannels(ctx context.Context, req dto.SupplyKeyChannelGetReq,
	list *[]dto.SupplyKeyChannelItem, count *int64) error {
	var owned int64
	if err := e.Orm.WithContext(ctx).Model(&models.SupplyKey{}).
		Where("submit_id = ?", req.SubmitId).Count(&owned).Error; err != nil {
		e.Log.Errorf("nasub admin key channels owner: %s", err)
		return err
	}
	if owned == 0 {
		return verrf("提交不存在")
	}
	return e.keyChannelsCore(ctx, req, list, count)
}

// keyChannelsCore 渠道明细查询主体（可见域由调用方把关）。
func (e *Keys) keyChannelsCore(ctx context.Context, req dto.SupplyKeyChannelGetReq,
	list *[]dto.SupplyKeyChannelItem, count *int64) error {
	q := e.Orm.WithContext(ctx).
		Table("nasub_supply_key_channel AS c").
		Joins("JOIN nasub_supply_key AS k ON k.id = c.supply_key_id").
		Joins("JOIN nasub_site AS s ON s.id = c.site_id").
		Where("k.submit_id = ?", req.SubmitId)
	switch strings.TrimSpace(req.State) {
	case models.SupplyKeyChannelPending, models.SupplyKeyChannelPushing,
		models.SupplyKeyChannelCreated, models.SupplyKeyChannelFailed, models.SupplyKeyChannelRemoved:
		q = q.Where("c.state = ?", strings.TrimSpace(req.State))
	}
	if err := q.Count(count).Error; err != nil {
		e.Log.Errorf("nasub key channels count: %s", err)
		return err
	}
	var rows []struct {
		SiteId          int
		Id              int
		SupplyKeyId     int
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
		WantStatus      int
		StatusDirty     bool
		Excluded        bool
		KeysDirty       bool
		ConfigDirty     bool
		CachedStatus    int
		CachedUsedQuota int64
		RemoteDeleted   bool
	}
	if err := dbx.PageScope(q.Select("c.id, c.supply_key_id, c.state, c.group_name, c.models, "+
		"c.split, c.newapi_channel_id, c.channel_name, c.attempts, c.last_error, c.updated_at, c.site_id, "+
		"c.want_status, c.status_dirty, c.excluded, c.keys_dirty, c.config_dirty, "+
		"c.cached_status, c.cached_used_quota, c.remote_deleted, s.name AS site_name").
		Order("c.id ASC"), req.GetPageIndex(), req.GetPageSize()).
		Scan(&rows).Error; err != nil {
		e.Log.Errorf("nasub key channels: %s", err)
		return err
	}
	out := make([]dto.SupplyKeyChannelItem, 0, len(rows))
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
		var used float64
		if rows[i].NewapiChannelId != nil {
			used = usedOf[int64(rows[i].SiteId)][int64(*rows[i].NewapiChannelId)]
		}
		out = append(out, dto.SupplyKeyChannelItem{
			Id: rows[i].Id, SupplyKeyId: rows[i].SupplyKeyId,
			SiteId: rows[i].SiteId, SiteName: rows[i].SiteName, State: rows[i].State,
			GroupName: rows[i].GroupName, Models: frozenModelsCount(rows[i].Models),
			Split: rows[i].Split, NewapiChannelId: rows[i].NewapiChannelId,
			ChannelName: rows[i].ChannelName, Attempts: rows[i].Attempts,
			LastError: rows[i].LastError, UpdatedAt: rows[i].UpdatedAt.Unix(),
			WantStatus: rows[i].WantStatus, StatusDirty: rows[i].StatusDirty,
			Excluded: rows[i].Excluded, KeysDirty: rows[i].KeysDirty,
			ConfigDirty:  rows[i].ConfigDirty,
			CachedStatus: rows[i].CachedStatus, CachedUsedQuota: rows[i].CachedUsedQuota,
			UsedUsd:       used,
			RemoteDeleted: rows[i].RemoteDeleted,
		})
	}
	*list = out
	return nil
}

// AdminChannels 后台「渠道管理」的全局渠道清单：跨提交跨站点看所有渠道
// 行，每行带所属提交（submitId/label/ownerName）指回密钥管理页。可见域
// 在路由层（SupplierGuard 挡供应商），服务层不再过滤。
func (e *Keys) AdminChannels(ctx context.Context, req dto.AdminSupplyKeyChannelGetReq,
	list *[]dto.AdminSupplyKeyChannelItem, count *int64) error {
	q := e.Orm.WithContext(ctx).
		Table("nasub_supply_key_channel AS c").
		Joins("JOIN nasub_supply_key AS k ON k.id = c.supply_key_id").
		Joins("JOIN nasub_site AS s ON s.id = c.site_id")
	switch strings.TrimSpace(req.State) {
	case models.SupplyKeyChannelPending, models.SupplyKeyChannelPushing,
		models.SupplyKeyChannelCreated, models.SupplyKeyChannelFailed, models.SupplyKeyChannelRemoved:
		q = q.Where("c.state = ?", strings.TrimSpace(req.State))
	}
	if req.SiteId > 0 {
		q = q.Where("c.site_id = ?", req.SiteId)
	}
	if ct := strings.TrimSpace(req.ChannelType); ct != "" {
		q = q.Where("c.channel_type = ?", ct)
	}
	if l := dbx.EscapeLike(strings.TrimSpace(req.Label)); l != "" {
		q = q.Where("k.label LIKE ?", "%"+l+"%")
	}
	if err := q.Count(count).Error; err != nil {
		e.Log.Errorf("nasub admin channels count: %s", err)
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
		WantStatus      int
		StatusDirty     bool
		Excluded        bool
		KeysDirty       bool
		ConfigDirty     bool
		CachedStatus    int
		CachedUsedQuota int64
		RemoteDeleted   bool
	}
	if err := dbx.PageScope(q.Select("c.id, c.supply_key_id, k.submit_id, k.label, k.owner_user_id, "+
		"c.state, c.group_name, c.models, c.split, c.newapi_channel_id, c.channel_name, c.attempts, "+
		"c.last_error, c.updated_at, c.site_id, c.want_status, c.status_dirty, c.excluded, "+
		"c.keys_dirty, c.config_dirty, c.cached_status, c.cached_used_quota, c.remote_deleted, "+
		"s.name AS site_name").
		Order("c.id DESC"), req.GetPageIndex(), req.GetPageSize()).
		Scan(&rows).Error; err != nil {
		e.Log.Errorf("nasub admin channels: %s", err)
		return err
	}
	// 提交人用户名：批内归属人一把查（用户已删给 u<id>，行不空）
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
			e.Log.Errorf("nasub admin channels owner names: %s", err)
			return err
		}
		for i := range users {
			names[users[i].UserId] = users[i].Username
		}
	}
	out := make([]dto.AdminSupplyKeyChannelItem, 0, len(rows))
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
		out = append(out, dto.AdminSupplyKeyChannelItem{
			SupplyKeyChannelItem: dto.SupplyKeyChannelItem{
				Id: rows[i].Id, SupplyKeyId: rows[i].SupplyKeyId,
				SiteId: rows[i].SiteId, SiteName: rows[i].SiteName, State: rows[i].State,
				GroupName: rows[i].GroupName, Models: frozenModelsCount(rows[i].Models),
				Split: rows[i].Split, NewapiChannelId: rows[i].NewapiChannelId,
				ChannelName: rows[i].ChannelName, Attempts: rows[i].Attempts,
				LastError: rows[i].LastError, UpdatedAt: rows[i].UpdatedAt.Unix(),
				WantStatus: rows[i].WantStatus, StatusDirty: rows[i].StatusDirty,
				Excluded: rows[i].Excluded, KeysDirty: rows[i].KeysDirty,
				ConfigDirty:  rows[i].ConfigDirty,
				CachedStatus: rows[i].CachedStatus, CachedUsedQuota: rows[i].CachedUsedQuota,
				UsedUsd:       used,
				RemoteDeleted: rows[i].RemoteDeleted,
			},
			SubmitId: rows[i].SubmitId, Label: rows[i].Label, OwnerName: name,
		})
	}
	*list = out
	return nil
}

// channelUsedOf 渠道消耗查表（日志口径）：(站点, 渠道) → 该站点渠道的
// 请求日志配额合计折美元——日志同步每 60 秒一轮且与结算账单同源，消耗列
// 因此永远对得上账单（站点自报的 channels.used_quota 不被所有 new-api
// 版本维护，不作口径）。一把抓涉及的站点号与渠道号（跨方言写不出元组
// IN），多聚合几组无关 (站点, 渠道) 的行无伤——行数是渠道数级别，Go 里
// 按对配回。
func (e *Keys) channelUsedOf(ctx context.Context, siteIds, chIds []int64) map[int64]map[int64]float64 {
	out := map[int64]map[int64]float64{}
	if len(siteIds) == 0 || len(chIds) == 0 {
		return out
	}
	var rows []struct {
		SiteId          int64
		NewapiChannelId int64
		Quota           int64
	}
	if err := e.Orm.WithContext(ctx).Model(&models.KeyRequestLog{}).
		Select("site_id, newapi_channel_id, SUM(quota) AS quota").
		Where("site_id IN ? AND newapi_channel_id IN ?", siteIds, chIds).
		Group("site_id, newapi_channel_id").Scan(&rows).Error; err != nil {
		e.Log.Errorf("nasub channel used: %s", err)
		return out
	}
	units := e.siteUnits(ctx)
	for i := range rows {
		s := rows[i].SiteId
		if out[s] == nil {
			out[s] = map[int64]float64{}
		}
		out[s][rows[i].NewapiChannelId] = usedUsd(rows[i].Quota, units[s])
	}
	return out
}

// frozenModelsCount 冻结名单是 JSON 字符串数组，取元素个数；损坏当 0
// ——展示列不该让坏数据炸掉。
func frozenModelsCount(raw string) int {
	var names []string
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &names)
	}
	return len(names)
}

// siteUnits 站点换算单位查表（site_id → 每美元配额数）：quota_per_unit
// 未取过或 ≤0 按 new-api 默认 500000 兜底——与请求日志页同口径；查表失
// 败回空表，折算按默认兜底，消耗列不至于让清单整个挂掉。
func (e *Keys) siteUnits(ctx context.Context) map[int64]float64 {
	var sites []models.Site
	if err := e.Orm.WithContext(ctx).Find(&sites).Error; err != nil {
		e.Log.Errorf("nasub site units: %s", err)
		return map[int64]float64{}
	}
	units := make(map[int64]float64, len(sites))
	for i := range sites {
		u := sites[i].QuotaPerUnit
		if u <= 0 {
			u = 500000
		}
		units[int64(sites[i].Id)] = u
	}
	return units
}

// usedUsd 站点原始配额整数折美元：单位 ≤0（查表缺行）按默认 500000 兜底。
func usedUsd(quota int64, unit float64) float64 {
	if unit <= 0 {
		unit = 500000
	}
	return float64(quota) / unit
}

// KeyLogs 一次提交的请求日志（服务端分页，最新在前）：同步 worker 抄回的
// 有归属消费日志——每把密钥（经渠道）在各站点上的用量明细。提交须属于
// 调用者；可选模型名精确过滤。聚批渠道的用量整批记在批次首行。
func (e *Keys) KeyLogs(ctx context.Context, callerId int, req dto.SupplyKeyLogGetReq,
	list *[]dto.SupplyKeyLogItem, count *int64) error {
	scope := e.ownerScope(ctx, callerId)
	var owned int64
	if err := e.Orm.WithContext(ctx).Model(&models.SupplyKey{}).
		Where("submit_id = ? AND owner_user_id IN ?", req.SubmitId, scope).
		Count(&owned).Error; err != nil {
		e.Log.Errorf("nasub key logs owner: %s", err)
		return err
	}
	if owned == 0 {
		return verrf("提交不存在")
	}
	return e.keyLogsCore(ctx, req, list, count)
}

// AdminKeyLogs 后台「密钥管理」的请求日志：同核心，无可见域过滤。
func (e *Keys) AdminKeyLogs(ctx context.Context, req dto.SupplyKeyLogGetReq,
	list *[]dto.SupplyKeyLogItem, count *int64) error {
	var owned int64
	if err := e.Orm.WithContext(ctx).Model(&models.SupplyKey{}).
		Where("submit_id = ?", req.SubmitId).Count(&owned).Error; err != nil {
		e.Log.Errorf("nasub admin key logs owner: %s", err)
		return err
	}
	if owned == 0 {
		return verrf("提交不存在")
	}
	return e.keyLogsCore(ctx, req, list, count)
}

// keyLogsCore 日志查询主体（可见域由调用方把关）。
func (e *Keys) keyLogsCore(ctx context.Context, req dto.SupplyKeyLogGetReq,
	list *[]dto.SupplyKeyLogItem, count *int64) error {
	q := e.Orm.WithContext(ctx).
		Table("nasub_key_request_log AS l").
		Joins("JOIN nasub_site AS s ON s.id = l.site_id").
		Where("l.supply_key_id IN (?)", e.Orm.Model(&models.SupplyKey{}).
			Select("id").Where("submit_id = ?", req.SubmitId))
	if mn := strings.TrimSpace(req.ModelName); mn != "" {
		q = q.Where("l.model_name = ?", mn)
	}
	if req.SiteId > 0 {
		q = q.Where("l.site_id = ?", req.SiteId)
	}
	if err := q.Count(count).Error; err != nil {
		e.Log.Errorf("nasub key logs count: %s", err)
		return err
	}
	var rows []struct {
		SiteId           int
		CreatedAt        int64
		ModelName        string
		PromptTokens     int64
		CompletionTokens int64
		Quota            int64
		UseTime          int64
		SiteName         string
	}
	if err := dbx.PageScope(q.Select("l.created_at, l.model_name, l.prompt_tokens, "+
		"l.completion_tokens, l.quota, l.use_time, s.name AS site_name").
		Order("l.created_at DESC, l.log_id DESC"), req.GetPageIndex(), req.GetPageSize()).
		Scan(&rows).Error; err != nil {
		e.Log.Errorf("nasub key logs: %s", err)
		return err
	}
	// 站点换算单位：quota_per_unit 未取过的按 new-api 默认 500000 兜底
	var siteRows []models.Site
	if err := e.Orm.WithContext(ctx).Find(&siteRows).Error; err != nil {
		// 行里只有站点名：按名反查单位（站点名唯一索引保证一对一）——查
		// 不到就回退默认，但取站点清单的 DB 错误必须上抛，不然 count 已
		// 出而列表为空，页面呈现「有 N 条却什么都没有」的假象
		e.Log.Errorf("nasub key logs sites: %s", err)
		return err
	}
	unitOf := func(siteName string) float64 {
		for i := range siteRows {
			if siteRows[i].Name == siteName {
				u := siteRows[i].QuotaPerUnit
				if u <= 0 {
					return 500000
				}
				return u
			}
		}
		return 500000
	}
	out := make([]dto.SupplyKeyLogItem, 0, len(rows))
	for i := range rows {
		u := unitOf(rows[i].SiteName)
		out = append(out, dto.SupplyKeyLogItem{
			SiteName: rows[i].SiteName, ModelName: rows[i].ModelName,
			PromptTokens: rows[i].PromptTokens, CompletionTokens: rows[i].CompletionTokens,
			Quota: rows[i].Quota, UseTime: rows[i].UseTime, CreatedAt: rows[i].CreatedAt,
			QuotaUsd: float64(rows[i].Quota) / u,
		})
	}
	*list = out
	return nil
}

// matchRuleMatch 是一条命中规则的展开面：子表行按它成批生成。
type matchRuleMatch struct {
	siteId, ruleId, split, modelCount int
	siteName, group, modelsJSON       string
}

// matchRules 载入该分类的全部规则行（含停用——回执要说明为什么没接单），
// 逐条判「启用站点 × 启用规则 × 可推模型」：可推模型 = 分类目录启用名单
// 剔除规则明细里停用的行（不在明细 = 面值推送）。停用站点不计入任何一边
// （它从来不在推送目标里，回执不提）。
func (e *Keys) matchRules(ctx context.Context, channelType string, keyCount int) (
	[]matchRuleMatch, []dto.SupplyKeySkip, error) {
	var rules []models.SitePushRule
	if err := e.Orm.WithContext(ctx).Where("channel_type = ?", channelType).
		Order("id ASC").Find(&rules).Error; err != nil {
		e.Log.Errorf("nasub supply key rules: %s", err)
		return nil, nil, err
	}
	if len(rules) == 0 {
		return nil, nil, nil
	}
	siteIds := make([]int, 0, len(rules))
	for i := range rules {
		siteIds = append(siteIds, rules[i].SiteId)
	}
	var sites []models.Site
	if err := e.Orm.WithContext(ctx).Where("id IN ?", siteIds).Find(&sites).Error; err != nil {
		e.Log.Errorf("nasub supply key sites: %s", err)
		return nil, nil, err
	}
	siteName := make(map[int]string, len(sites))
	siteEnabled := make(map[int]bool, len(sites))
	for i := range sites {
		siteName[sites[i].Id] = sites[i].Name
		siteEnabled[sites[i].Id] = sites[i].Enabled
	}

	// 目录启用名单：本分类的可选模型面（顺序稳定：id ASC）。
	var dirModels []string
	if err := e.Orm.WithContext(ctx).Model(&models.ModelConfig{}).
		Where("channel_type = ? AND enabled = ?", channelType, true).
		Order("id ASC").Pluck("model", &dirModels).Error; err != nil {
		e.Log.Errorf("nasub supply key models: %s", err)
		return nil, nil, err
	}

	matches := make([]matchRuleMatch, 0, len(rules))
	skipped := make([]dto.SupplyKeySkip, 0)
	for i := range rules {
		rule := rules[i]
		if !siteEnabled[rule.SiteId] {
			continue // 停用站点：不在目标清单，回执不提
		}
		name := siteName[rule.SiteId]
		if !rule.Enabled {
			skipped = append(skipped, dto.SupplyKeySkip{SiteId: rule.SiteId, SiteName: name, Reason: "推送规则未启用"})
			continue
		}
		// 可推模型：目录名单里，规则明细没有它（面值推送）或明细行启用的。
		blocked := make(map[string]bool)
		for _, line := range parseRuleModels(rule.Models) {
			if !line.Enabled {
				blocked[line.Model] = true
			}
		}
		push := make([]string, 0, len(dirModels))
		for _, m := range dirModels {
			if !blocked[m] {
				push = append(push, m)
			}
		}
		if len(push) == 0 {
			skipped = append(skipped, dto.SupplyKeySkip{SiteId: rule.SiteId, SiteName: name, Reason: "该分类无可推模型（模型明细为空）"})
			continue
		}
		raw, err := json.Marshal(push)
		if err != nil {
			return nil, nil, err
		}
		split := rule.Split
		if split < models.SiteRuleSplitMin || split > models.SiteRuleSplitMax {
			split = models.SiteRuleSplitMin // 存量脏值兜底：按一把一推
		}
		matches = append(matches, matchRuleMatch{
			siteId: rule.SiteId, ruleId: rule.Id, split: split,
			siteName: name, group: rule.GroupName, modelsJSON: string(raw),
			modelCount: len(push),
		})
	}
	return matches, skipped, nil
}

// replay 查同 SubmitId 的既有提交：命中即按回放口径答复（replayed=true，
// 计划面板按现存子表现状重排），调用方不再落任何行。
func (e *Keys) replay(ctx context.Context, submitId string) (*dto.SupplyKeyCreateResult, bool, error) {
	var rows []models.SupplyKey
	if err := e.Orm.WithContext(ctx).Where("submit_id = ?", submitId).
		Order("line_no ASC").Find(&rows).Error; err != nil {
		e.Log.Errorf("nasub supply key replay: %s", err)
		return nil, false, err
	}
	if len(rows) == 0 {
		return nil, false, nil
	}
	keyIds := make([]int, 0, len(rows))
	for i := range rows {
		keyIds = append(keyIds, rows[i].Id)
	}
	var subs []models.SupplyKeyChannel
	if err := e.Orm.WithContext(ctx).Where("supply_key_id IN ?", keyIds).
		Order("id ASC").Find(&subs).Error; err != nil {
		e.Log.Errorf("nasub supply key replay subs: %s", err)
		return nil, false, err
	}
	var siteIds []int
	bySiteRule := make(map[[2]int]*dto.SupplyKeyMatch)
	keysPerRule := make(map[[2]int]int)
	for i := range subs {
		sr := [2]int{subs[i].SiteId, subs[i].RuleId}
		if _, ok := bySiteRule[sr]; !ok {
			siteIds = append(siteIds, subs[i].SiteId)
			bySiteRule[sr] = &dto.SupplyKeyMatch{SiteId: subs[i].SiteId, Group: subs[i].GroupName, Split: subs[i].Split}
		}
		keysPerRule[sr]++
	}
	var sites []models.Site
	if len(siteIds) > 0 {
		if err := e.Orm.WithContext(ctx).Where("id IN ?", siteIds).Find(&sites).Error; err != nil {
			e.Log.Errorf("nasub supply key replay sites: %s", err)
			return nil, false, err
		}
	}
	names := make(map[int]string, len(sites))
	for i := range sites {
		names[sites[i].Id] = sites[i].Name
	}
	out := &dto.SupplyKeyCreateResult{
		Label: rows[0].Label, Replayed: true, KeyCount: len(rows), Tasks: len(subs),
		Matches: make([]dto.SupplyKeyMatch, 0, len(bySiteRule)), Skipped: []dto.SupplyKeySkip{},
	}
	for sr, m := range bySiteRule {
		m.SiteName = names[sr[0]]
		m.Keys = keysPerRule[sr]
		out.Matches = append(out.Matches, *m)
	}
	return out, true, nil
}

// validSubmitLabel 校验提交标签：可空（自动生成）；非空 1-40 字符、无控制
// 字符——生成的推送名 ≤63 字符，落 new-api 的 128 与本列 64 之内。
func validSubmitLabel(label string) (string, error) {
	label = strings.TrimSpace(label)
	if label == "" {
		return "", nil
	}
	n := utf8.RuneCountInString(label)
	if n > models.SupplyKeyLabelMax || !utf8.ValidString(label) || strings.ContainsFunc(label, unicode.IsControl) {
		return "", verrf("标签须为 1–40 个字符且不含控制字符（留空则自动生成）")
	}
	return label, nil
}

// parseSubmitKeys 解析密钥文本：single 整段一把（多行仅当 JSON 凭据——
// Vertex 的服务账号缩进不是多把）；batch 逐行拆、去空行、保序去重。
func parseSubmitKeys(mode, raw string) ([]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, verrf("请粘贴密钥")
	}
	if len(raw) > models.SupplyKeyMaxBytes {
		return nil, verrf("密钥文本过大（上限 64KB）")
	}
	switch mode {
	case models.SupplyKeyModeSingle:
		if strings.Contains(raw, "\n") && !strings.HasPrefix(raw, "{") && !strings.HasPrefix(raw, "[") {
			return nil, verrf("单个上传只能填一个密钥（多把密钥请用批量上传，多行 JSON 凭据除外）")
		}
		return []string{raw}, nil
	case models.SupplyKeyModeBatch:
		var keys []string
		seen := make(map[string]bool)
		for line := range strings.Lines(raw) {
			if line = strings.TrimSpace(line); line != "" && !seen[line] {
				seen[line] = true
				keys = append(keys, line)
			}
		}
		if len(keys) == 0 {
			return nil, verrf("请粘贴密钥")
		}
		if len(keys) > models.SupplyKeyMaxLines {
			return nil, verrf("一次最多上传 50 把密钥")
		}
		return keys, nil
	}
	return nil, verrf("mode 只能为 single 或 batch")
}

// PushName 生成推送名「标签-YYYYMMDD-HHMMSS-rand6」；标签留空即纯「日期-
// 时间-rand6」，不挂前导连接符。随机段是站点侧按名找回的唯一锚
// （CreateChannel 的 id-less 兜底），每次调用独立取随机——同一提交的每把
// 密钥每个站点各有自己的推送名；6 位随机把同秒撞名压到十亿分之一量级
// （找回按包含匹配，撞名会张冠李戴）。
func PushName(label string) string {
	now := time.Now()
	suffix := make([]byte, 6)
	for i := range suffix {
		n, _ := rand.Int(rand.Reader, big.NewInt(int64(len(nameAlphabet))))
		suffix[i] = nameAlphabet[n.Int64()]
	}
	name := now.Format("20060102-150405") + "-" + string(suffix)
	if label != "" {
		name = label + "-" + name
	}
	return name
}

// randHex 取 n 字节的十六进制随机串（幂等键补充、站点侧备注 nonce）。
func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
