package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/dbx"
	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/dto"
)

// 渠道预警台账（nasub_key_anomaly）的写读两械。检测点（keys_push 的
// markRemoteDeleted / recordChannelSnapshot / recordStateReadFailure 与恢复
// 扫描）把「不能对」的事按指纹 upsert 成一行；恢复扫描复评开放行，条件消失
// 置 resolved_at 销警。台账是旁路观测：写失败只记日志，绝不影响推送/回读
// 主链路——调用方对这里的错误一律 best-effort。
//
// 与失联页（LostSourceExpr，live 对账）同源互补：①②③ 是失联页 ③⑤⑥ 类在
// 检测点的台账化；④⑤ 是失联页 ①②④ 类的「持续超时」升级版。quota_drop 不
// 设档——新系统金额权威=日志明细（追加式落库），站点自报 used_quota 不作口径
// 且不被所有 new-api 版本维护，判「消耗变少」只有误报；渠道被带外重建由
// remote_deleted 覆盖。models_mismatch 留二期——当前回读行无 models 字段。

// 超时阈值（拍板常量，不做页面可配）：推送 due 超时 / 变更未送达超时 /
// 回读连续失败（对齐回读阶梯的 problem 档）。扫描节拍 = 推送 sweep 分频。
const (
	AnomalyStuckPushAfter     = 30 * time.Minute
	AnomalyStuckDeliveryAfter = time.Hour
	AnomalyReadErrorAfter     = 15 * time.Minute
	AnomalySweepEvery         = 5 * time.Minute
	AnomalyEveryTicks         = int(AnomalySweepEvery / SweepEvery)
	// AnomalyAmbiguousAfter 建渠道歧义的台账阈值：冻结名行按 1h 封顶退避
	// 无限重试（歧义创建可按名找回的设计意图），重试次数到重试封顶（8 次
	// ——无批次名行在此转终态失败，只有冻结名行继续）仍找不回时落
	// push_ambiguous，此后每轮复现涨次数——让人工去站点搜推送名裁决。
	AnomalyAmbiguousAfter = models.SupplyKeyChannelAttemptMax
)

// anomalyFingerprint 是去重键（kind|row|shape 哈希）：行级问题用渠道行
// id 定位，站点级（site_read_error）用 rowId=0 + site 形态——一站点一行，
// 不按行刷台账。
func anomalyFingerprint(kind string, parts ...string) string {
	h := sha256.Sum256([]byte(kind + "|" + strings.Join(parts, "|")))
	return hex.EncodeToString(h[:])[:32]
}

// anomalySiteFingerprint 是站点级预警的形态段（同一站点的回读异常并一行）。
func anomalySiteFingerprint(siteId int) string { return fmt.Sprintf("site:%d", siteId) }

// anomalySnapshot 是写台账要的定位快照——检测点手里有渠道行，站点名/标签/
// 归属人名在这里补齐（写入频率 = 问题实例级别，两次小查询不构成负担）。
type anomalySnapshot struct {
	Row       models.SupplyKeyChannel
	NewapiId  *int
	ExtraKind string // 附加形态段（空 = 只按行）；站点级预警用它挂 site
}

// fileKeyAnomaly 把一个检测命中写成台账行（upsert 指纹）：同指纹开放行只涨
// 次数与最近时间（detail 刷新成最新现场）；已销警行复现 = 重开（保留首次
// 时间，历史连续）；新指纹建行。快照列在首次发现定格——重开与复现不改快照
// （问题在哪里的答案要稳定）。返回 (是否新行, 错误)。
func fileKeyAnomaly(ctx context.Context, orm *gorm.DB, kind string, snap anomalySnapshot, detail map[string]interface{}) (bool, error) {
	if orm == nil {
		return false, nil
	}
	row := snap.Row
	// 快照列补齐：站点名按行上的站点查；行级问题再补标签与归属人名（用户
	// 已删给空串，读侧退 ———快照列允许空）
	siteName, label, ownerName := "", "", ""
	ownerUserId := 0
	var newapiId *int
	if row.SiteId > 0 {
		if err := orm.WithContext(ctx).Table("nasub_site").
			Where("id = ?", row.SiteId).Select("name").Scan(&siteName).Error; err != nil {
			return false, err
		}
	}
	if row.Id > 0 {
		var keyRow struct {
			Label       string
			OwnerUserId int
		}
		if err := orm.WithContext(ctx).Table("nasub_supply_key").
			Where("id = ?", row.SupplyKeyId).Select("label, owner_user_id").Scan(&keyRow).Error; err != nil {
			return false, err
		}
		label = keyRow.Label
		ownerUserId = keyRow.OwnerUserId
		if ownerUserId > 0 {
			_ = orm.WithContext(ctx).Table("sys_user").
				Where("user_id = ?", ownerUserId).Select("username").Scan(&ownerName)
		}
		newapiId = row.NewapiChannelId
	}
	fpParts := []string{fmt.Sprintf("row:%d", row.Id)}
	if snap.ExtraKind != "" {
		fpParts = []string{snap.ExtraKind}
	}
	raw, err := json.Marshal(detail)
	if err != nil {
		raw = []byte("{}")
	}
	fp := anomalyFingerprint(kind, fpParts...)
	now := time.Now().Unix()
	var existing models.KeyAnomaly
	err = orm.WithContext(ctx).Where("fingerprint = ?", fp).First(&existing).Error
	switch {
	case err == nil:
		updates := map[string]interface{}{
			"occurrences": existing.Occurrences + 1, "last_seen_at": now, "detail": string(raw),
		}
		if existing.ResolvedAt != 0 { // 已销警行复现 = 重开，快照列不动
			updates["resolved_at"] = 0
		}
		return false, orm.WithContext(ctx).Model(&models.KeyAnomaly{}).
			Where("id = ?", existing.Id).Updates(updates).Error
	case !strings.Contains(strings.ToLower(err.Error()), "record not found"):
		return false, err
	}
	created := models.KeyAnomaly{
		Kind: kind, Fingerprint: fp,
		RowId: row.Id, SupplyKeyId: row.SupplyKeyId, SiteId: row.SiteId,
		SiteName: siteName, ChannelName: row.ChannelName, Label: label,
		ChannelType: row.ChannelType, OwnerUserId: ownerUserId, OwnerName: ownerName,
		NewapiChannelId: newapiId,
		Detail:          string(raw),
		Occurrences:     1, FirstSeenAt: now, LastSeenAt: now,
	}
	if err := orm.WithContext(ctx).Create(&created).Error; err != nil {
		if !strings.Contains(strings.ToLower(err.Error()), "unique") && !strings.Contains(strings.ToLower(err.Error()), "duplicate") {
			return false, err
		}
		// 并发同指纹：退化为涨次数（首个写入者刚建行）
		return false, orm.WithContext(ctx).Model(&models.KeyAnomaly{}).
			Where("fingerprint = ?", fp).
			Updates(map[string]interface{}{"occurrences": gorm.Expr("occurrences + 1"), "last_seen_at": now}).Error
	}
	return true, nil
}

// resolveKeyAnomaliesForRow 销掉一行渠道在某档位（或全档）的开放预警：
// 条件在检测点被观察到消失时调用。只动 resolved_at=0 的行。
func resolveKeyAnomaliesForRow(ctx context.Context, orm *gorm.DB, rowId int, kinds ...string) error {
	if orm == nil || rowId <= 0 {
		return nil
	}
	q := orm.WithContext(ctx).Model(&models.KeyAnomaly{}).
		Where("row_id = ? AND resolved_at = 0", rowId)
	if len(kinds) > 0 {
		q = q.Where("kind IN ?", kinds)
	}
	return q.Update("resolved_at", time.Now().Unix()).Error
}

// resolveKeyAnomaliesForSite 销掉一个站点的站点级开放预警（回读恢复时调用）。
func resolveKeyAnomaliesForSite(ctx context.Context, orm *gorm.DB, siteId int, kind string) error {
	if orm == nil || siteId <= 0 {
		return nil
	}
	return orm.WithContext(ctx).Model(&models.KeyAnomaly{}).
		Where("kind = ? AND site_id = ? AND row_id = 0 AND resolved_at = 0", kind, siteId).
		Update("resolved_at", time.Now().Unix()).Error
}

// SweepAnomalies 预警恢复扫描（推送 sweep 分频轮，AnomalyEveryTicks 一次）：
// 两段——(1) 超时类候选扫描并落台账（推送未收口 / 变更未送达 / 回读异常，
// 全部是索引可达的单查询，带 due 超时条件所以只在真卡住时出行）；(2) 开放
// 行复评销警（行级六档全扫：条件消失 / 行已撤下收口即平息）。幂等，逐段
// best-effort，失败等下一轮。
func (e *KeyPush) SweepAnomalies(ctx context.Context) {
	now := e.now()
	e.sweepAnomalyStuck(ctx, now)
	e.resolveAnomalyOpenRows(ctx, now)
}

// sweepAnomalyStuck 扫三类超时候选并落台账。判定面（改前读测试）：
//   - push_stuck：failed 终态行（等人工），或重试行 due 超过推送阈值仍未
//     被收口（next_attempt_at 已过期 30min 还在 pending/pushing = 分组认领
//     一直没走通——攒批等待行 attempts=0 不在判定面）；
//   - delivery_stuck：created 行任一脏标志挂着且 update_next_at 已过期超过
//     送达阈值（update_next_at=0 是还没排程，30s 内就会被对账轮捡走，不算）；
//   - site_read_error：回读连续错误起点超过 problem 阈值（与回读阶梯的
//     problem 档同尺），按站点落行（rowId=0）。
func (e *KeyPush) sweepAnomalyStuck(ctx context.Context, now int64) {
	var stuck []models.SupplyKeyChannel
	if err := e.Orm.WithContext(ctx).
		Where("abandoned = 0 AND (state = ? OR (state IN (?, ?) AND attempts > 0 AND next_attempt_at > 0 AND next_attempt_at <= ?))",
			models.SupplyKeyChannelFailed, models.SupplyKeyChannelPending, models.SupplyKeyChannelPushing,
			now-int64(AnomalyStuckPushAfter/time.Second)).
		Limit(200).Find(&stuck).Error; err != nil {
		e.errorf("nasub anomaly stuck scan: %s", err)
		return
	}
	for i := range stuck {
		if _, err := fileKeyAnomaly(ctx, e.Orm, models.KeyAnomalyPushStuck,
			anomalySnapshot{Row: stuck[i]}, anomalyRowDetail(stuck[i])); err != nil {
			e.errorf("nasub anomaly file push_stuck row=%d: %s", stuck[i].Id, err)
		}
	}

	var stale []models.SupplyKeyChannel
	if err := e.Orm.WithContext(ctx).
		Where("state = ? AND abandoned = 0 AND remote_deleted = 0 AND "+
			"(status_dirty = 1 OR keys_dirty = 1 OR config_dirty = 1 OR want_delete = 1) "+
			"AND update_next_at > 0 AND update_next_at <= ?",
			models.SupplyKeyChannelCreated, now-int64(AnomalyStuckDeliveryAfter/time.Second)).
		Limit(200).Find(&stale).Error; err != nil {
		e.errorf("nasub anomaly delivery scan: %s", err)
		return
	}
	for i := range stale {
		if _, err := fileKeyAnomaly(ctx, e.Orm, models.KeyAnomalyDeliveryStuck,
			anomalySnapshot{Row: stale[i]}, anomalyRowDetail(stale[i])); err != nil {
			e.errorf("nasub anomaly file delivery_stuck row=%d: %s", stale[i].Id, err)
		}
	}

	var errSites []struct {
		SiteId              int
		StateReadErrorSince int64
	}
	if err := e.Orm.WithContext(ctx).Model(&models.SupplyKeyChannel{}).
		Select("site_id, MIN(state_read_error_since) AS state_read_error_since").
		Where("state = ? AND abandoned = 0 AND remote_deleted = 0 AND state_read_error_since > 0 AND state_read_error_since <= ?",
			models.SupplyKeyChannelCreated, now-int64(AnomalyReadErrorAfter/time.Second)).
		Group("site_id").Limit(100).Scan(&errSites).Error; err != nil {
		e.errorf("nasub anomaly read error scan: %s", err)
		return
	}
	for i := range errSites {
		row := models.SupplyKeyChannel{SiteId: errSites[i].SiteId, StateReadErrorSince: errSites[i].StateReadErrorSince}
		if _, err := fileKeyAnomaly(ctx, e.Orm, models.KeyAnomalySiteReadError,
			anomalySnapshot{Row: row, ExtraKind: anomalySiteFingerprint(errSites[i].SiteId)},
			map[string]interface{}{"since": errSites[i].StateReadErrorSince}); err != nil {
			e.errorf("nasub anomaly file site_read_error site=%d: %s", errSites[i].SiteId, err)
		}
	}
}

// resolveAnomalyOpenRows 复评开放行销警：行级档位逐类判「条件还在不在、行
// 还活不活跃」，条件消失或行已撤下收口（removed/abandoned——问题随渠道退场
// 失去意义）即置 resolved_at。站点级回读异常在行级扫描外单独判（快照恢复
// 时也有内联销警，这里是兜底）。开放行是问题实例级别的少量行，逐行复评
// 不构成负担。
func (e *KeyPush) resolveAnomalyOpenRows(ctx context.Context, now int64) {
	var open []models.KeyAnomaly
	if err := e.Orm.WithContext(ctx).
		Where("resolved_at = 0 AND kind IN ?", []string{
			models.KeyAnomalyPushStuck, models.KeyAnomalyDeliveryStuck, models.KeyAnomalyPushAmbiguous,
			models.KeyAnomalyRemoteDeleted, models.KeyAnomalyAutoDisabled, models.KeyAnomalyStillEnabled,
		}).Find(&open).Error; err != nil {
		e.errorf("nasub anomaly open scan: %s", err)
		return
	}
	for i := range open {
		a := open[i]
		if a.RowId <= 0 { // 站点级行在下面单独判
			continue
		}
		var row models.SupplyKeyChannel
		err := e.Orm.WithContext(ctx).Where("id = ?", a.RowId).First(&row).Error
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			// 渠道行没了（硬删）：问题无处附着，平息留档
			_ = resolveKeyAnomaliesForRow(ctx, e.Orm, a.RowId, a.Kind)
			continue
		case err != nil:
			e.errorf("nasub anomaly recheck row=%d: %s", a.RowId, err)
			continue
		}
		if row.Abandoned || row.State == models.SupplyKeyChannelRemoved {
			_ = resolveKeyAnomaliesForRow(ctx, e.Orm, a.RowId, a.Kind)
			continue
		}
		if anomalyStillOpen(a.Kind, row) {
			continue
		}
		_ = resolveKeyAnomaliesForRow(ctx, e.Orm, a.RowId, a.Kind)
	}

	// 站点级回读异常兜底销警：站点任一建成行错误起点清零即视为恢复
	var sites []int
	if err := e.Orm.WithContext(ctx).Model(&models.KeyAnomaly{}).
		Where("kind = ? AND resolved_at = 0", models.KeyAnomalySiteReadError).
		Distinct("site_id").Scan(&sites).Error; err != nil {
		return
	}
	for _, siteId := range sites {
		var n int64
		if err := e.Orm.WithContext(ctx).Model(&models.SupplyKeyChannel{}).
			Where("site_id = ? AND state = ? AND abandoned = 0 AND (state_read_error_since = 0 OR state_read_error_since > ?)",
				siteId, models.SupplyKeyChannelCreated, now-int64(AnomalyReadErrorAfter/time.Second)).
			Count(&n).Error; err != nil {
			continue
		}
		if n > 0 {
			_ = resolveKeyAnomaliesForSite(ctx, e.Orm, siteId, models.KeyAnomalySiteReadError)
		}
	}
}

// anomalyStillOpen 判一个行级档位的条件当前是否还成立（复评销警的尺子，
// 与各检测点的触发条件一一镜像——改触发条件必须同步改这里）。
func anomalyStillOpen(kind string, row models.SupplyKeyChannel) bool {
	switch kind {
	case models.KeyAnomalyPushStuck:
		if row.State == models.SupplyKeyChannelFailed {
			return true
		}
		return row.State == models.SupplyKeyChannelPending || row.State == models.SupplyKeyChannelPushing
	case models.KeyAnomalyPushAmbiguous:
		// 与 push_stuck 同尺：行收口（created 找回 / failed 终态 / removed
		// 撤下）即问题结束；还在 pending/pushing 退避重试就仍然开放。
		if row.State == models.SupplyKeyChannelFailed {
			return true
		}
		return row.State == models.SupplyKeyChannelPending || row.State == models.SupplyKeyChannelPushing
	case models.KeyAnomalyDeliveryStuck:
		return row.StatusDirty || row.KeysDirty || row.ConfigDirty || row.WantDelete
	case models.KeyAnomalyRemoteDeleted:
		return row.RemoteDeleted
	case models.KeyAnomalyAutoDisabled:
		return row.WantStatus == 1 && row.CachedStatus == models.SiteChannelStatusAuto
	case models.KeyAnomalyStillEnabled:
		return row.WantStatus == 2 && row.CachedStatus == models.SiteChannelStatusEnabled && !row.Excluded
	}
	return false
}

// anomalyRowDetail 组行级台账的现场证据（stable key，前端直接读）。
func anomalyRowDetail(row models.SupplyKeyChannel) map[string]interface{} {
	return map[string]interface{}{
		"state": row.State, "wantStatus": row.WantStatus, "cachedStatus": row.CachedStatus,
		"attempts": row.Attempts, "lastError": row.LastError,
		"statusDirty": row.StatusDirty, "keysDirty": row.KeysDirty,
		"configDirty": row.ConfigDirty, "wantDelete": row.WantDelete,
	}
}

// ---- 读侧：后台「渠道预警」清单 ----

// AdminAnomalies 预警台账清单（服务端分页）：快照列已自含定位信息，不过
// join（渠道改名/删除后行仍可读正是快照列的意义）。status 三态 open/
// resolved/all，缺省 open（页面默认只看活跃）；category 展开成 kind IN
// （模型层封闭映射），kind 精确；owner/label/channelName 走快照列模糊；
// start/end 落在 last_seen_at（运营读序）。可见域在路由层（SupplierGuard）。
func (e *Keys) AdminAnomalies(ctx context.Context, req dto.AdminKeyAnomalyGetReq,
	list *[]dto.AdminKeyAnomalyItem, count *int64) error {
	q := e.Orm.WithContext(ctx).Model(&models.KeyAnomaly{})
	switch strings.TrimSpace(req.Status) {
	case "resolved":
		q = q.Where("resolved_at > 0")
	case "all":
		// 不加条件
	default: // open（缺省）：活跃优先
		q = q.Where("resolved_at = 0")
	}
	if ct := strings.TrimSpace(req.Category); ct != "" {
		kinds := anomalyKindsOfCategory(ct)
		if len(kinds) == 0 { // 未知类别展开为空集——调用方按空集短路
			*list = []dto.AdminKeyAnomalyItem{}
			*count = 0
			return nil
		}
		q = q.Where("kind IN ?", kinds)
	}
	if k := strings.TrimSpace(req.Kind); k != "" {
		q = q.Where("kind = ?", k)
	}
	if name := dbx.EscapeLike(strings.TrimSpace(req.Owner)); name != "" {
		q = q.Where("owner_name LIKE ?", "%"+name+"%")
	}
	if l := dbx.EscapeLike(strings.TrimSpace(req.Label)); l != "" {
		q = q.Where("label LIKE ?", "%"+l+"%")
	}
	if name := dbx.EscapeLike(strings.TrimSpace(req.ChannelName)); name != "" {
		q = q.Where("channel_name LIKE ?", "%"+name+"%")
	}
	if req.Start > 0 {
		q = q.Where("last_seen_at >= ?", req.Start)
	}
	if req.End > 0 {
		q = q.Where("last_seen_at < ?", req.End)
	}
	if err := q.Count(count).Error; err != nil {
		e.Log.Errorf("nasub anomalies count: %s", err)
		return err
	}
	var rows []models.KeyAnomaly
	if err := dbx.PageScope(q.Order("last_seen_at DESC"), req.GetPageIndex(), req.GetPageSize()).
		Find(&rows).Error; err != nil {
		e.Log.Errorf("nasub anomalies: %s", err)
		return err
	}
	out := make([]dto.AdminKeyAnomalyItem, 0, len(rows))
	for i := range rows {
		out = append(out, dto.AdminKeyAnomalyItem{
			Id: rows[i].Id, Kind: rows[i].Kind,
			Category: models.KeyAnomalyKindCategory[rows[i].Kind],
			RowId:    rows[i].RowId, SupplyKeyId: rows[i].SupplyKeyId,
			SiteId: rows[i].SiteId, SiteName: rows[i].SiteName,
			ChannelName: rows[i].ChannelName, Label: rows[i].Label,
			ChannelType: rows[i].ChannelType, OwnerName: rows[i].OwnerName,
			NewapiChannelId: rows[i].NewapiChannelId,
			Detail:          rows[i].Detail,
			Occurrences:     rows[i].Occurrences,
			FirstSeenAt:     rows[i].FirstSeenAt, LastSeenAt: rows[i].LastSeenAt,
			ResolvedAt: rows[i].ResolvedAt, Resolved: rows[i].ResolvedAt > 0,
		})
	}
	*list = out
	return nil
}

// anomalyKindsOfCategory 把类别展开成 kind 集合（WHERE kind IN）；未知类别
// 展开为空。与模型层封闭映射同源。
func anomalyKindsOfCategory(category string) []string {
	var kinds []string
	for kind, cat := range models.KeyAnomalyKindCategory {
		if cat == category {
			kinds = append(kinds, kind)
		}
	}
	slices.Sort(kinds)
	return kinds
}
