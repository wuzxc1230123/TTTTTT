package service

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/dto"
	"go-admin/app/nasub/service/newapi"
)

// key_lifecycle.go —— 密钥的生命周期操作（建站之后）：停用/启用、换钥、
// 撤下、配置重推、渠道测试。全部走同一条对账链：本地先落「意图 + 脏标
// 记」（WantStatus/KeysDirty/ConfigDirty/WantDelete），KeyPush 的对账轮把
// 它们下发站点——下发失败留在脏标记上按轮重试，**本地意图永不丢**，这
// 是数据不丢失的承诺在生命周期上的落点。
//
// 可见范围：供应商（Level 1）看并管理自己 + 自己创建的子供应商的密钥
// （sys_user.create_by 链），子供应商只见自己——家族内管理，边界仍是
// sys_user 的父子链。

// ownerScope 调用者的可见/可管理范围：自己 +（供应商身份时）自己创建的
// 账号。工作台账号必有档案（WorkbenchGuard），Level 决定是否带家族。
// Pluck 失败降级为「只有自己」但必须记日志：DB 抖动期间家族提交会从管理
// 面**静默**消失，运营以为丢数据而重复上传（真实的数据重复入口）——留
// 痕让人分得清「没提交过」与「查不到」。
func (e *Keys) ownerScope(ctx context.Context, callerId int) []int {
	ids := []int{callerId}
	var level int
	if err := e.Orm.WithContext(ctx).Model(&models.PortalProfile{}).
		Where("user_id = ?", callerId).Pluck("level", &level).Error; err != nil {
		e.Log.Errorf("nasub owner scope level of %d: %s", callerId, err)
		return ids
	}
	if level != models.LevelSupplier {
		return ids
	}
	var childIds []int
	if err := e.Orm.WithContext(ctx).Table("sys_user").
		Where("create_by = ? AND deleted_at = 0", callerId).
		Pluck("user_id", &childIds).Error; err != nil {
		e.Log.Errorf("nasub owner scope children of %d: %s", callerId, err)
		return ids
	}
	return append(ids, childIds...)
}

// Family 调用者的家族成员（自己排首位，其后名下子供应商）：「请求日志」
// 页的提交人筛选项由它供给——子供应商的家族只有自己一人，页面按此隐藏
// 筛选项。与 ownerScope 同一条父子链，只是带名字。
func (e *Keys) Family(ctx context.Context, callerId int) ([]dto.FamilyMember, error) {
	scope := e.ownerScope(ctx, callerId)
	levels := make(map[int]int, len(scope))
	var profiles []models.PortalProfile
	if err := e.Orm.WithContext(ctx).Where("user_id IN ?", scope).Find(&profiles).Error; err != nil {
		e.Log.Errorf("nasub family profiles: %s", err)
		return nil, err
	}
	for i := range profiles {
		levels[profiles[i].UserId] = profiles[i].Level
	}
	var rows []struct {
		UserId   int
		Username string
	}
	if err := e.Orm.WithContext(ctx).Table("sys_user").
		Where("user_id IN ?", scope).Select("user_id, username").
		Scan(&rows).Error; err != nil {
		e.Log.Errorf("nasub family users: %s", err)
		return nil, err
	}
	// 自己（scope[0]）排首位，其余按 user_id 序稳定排列
	names := make(map[int]string, len(rows))
	for i := range rows {
		names[rows[i].UserId] = rows[i].Username
	}
	out := make([]dto.FamilyMember, 0, len(scope))
	out = append(out, dto.FamilyMember{UserId: callerId, Username: names[callerId], Level: levels[callerId]})
	rest := make([]int, 0, len(scope)-1)
	rest = append(rest, scope[1:]...)
	sort.Ints(rest)
	for _, id := range rest {
		out = append(out, dto.FamilyMember{UserId: id, Username: names[id], Level: levels[id]})
	}
	return out, nil
}

// ownKey 定位一把家族内的密钥：不存在/越权同一口径「密钥不存在」。
func (e *Keys) ownKey(ctx context.Context, callerId, keyId int) (*models.SupplyKey, error) {
	scope := e.ownerScope(ctx, callerId)
	var row models.SupplyKey
	if err := e.Orm.WithContext(ctx).
		Where("id = ? AND owner_user_id IN ?", keyId, scope).
		First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, verrf("密钥不存在")
		}
		e.Log.Errorf("nasub supply key get: %s", err)
		return nil, err
	}
	return &row, nil
}

// SetStatus 停用/启用一把密钥。聚批渠道（还有同伴密钥在钥串里）上停用 =
// 逐钥摘除：本钥摘出站点钥串（Excluded），渠道与其他密钥不受牵连；启用
// = 接回钥串。渠道只剩本钥时 = 渠道级 SetStatus（与站点语义一致）。启用
// 时若建成行已全部撤下（渠道曾被整删/撤下），行拨回 pending 重走建渠道
// ——开关的含义是「恢复服务」，不是空翻牌。落完意图当场下发各站点
// （deliverKeyStatusNow——多站点分组逐站交付），失败站退回异步续推。
func (e *Keys) SetStatus(ctx context.Context, callerId, keyId int, enabled bool) (bool, string, error) {
	if _, err := e.ownKey(ctx, callerId, keyId); err != nil {
		return false, "", err
	}
	return e.setKeyStatusCore(ctx, keyId, enabled)
}

// AdminSetStatus 后台「密钥管理」的停用/启用：同核心，无可见域过滤（路由
// 层 SupplierGuard 挡供应商）。
func (e *Keys) AdminSetStatus(ctx context.Context, keyId int, enabled bool) (bool, string, error) {
	if _, err := e.locateKey(ctx, keyId); err != nil {
		return false, "", err
	}
	return e.setKeyStatusCore(ctx, keyId, enabled)
}

// AdminSetChannelStatus 后台「渠道管理」的行级停用/启用：一把密钥在一个
// 站点上的那一行。语义与密钥级 SetStatus 的行内规则同款，但只落这一行、
// 不动主表意图（密钥级状态横跨全部站点，这里管的是单站点）：聚批渠道上
// 有同伴密钥（未摘除的）时停用 = 摘钥（Excluded，重写站点钥串，渠道与
// 同伴不受牵连）、启用 = 接回；独占渠道走渠道级 SetStatus。
//
// 落完意图当场同步下发站点（deliverStatusNow——开关即生效，不等对账
// 轮）；推送失败不回滚意图：脏标记留着由对账轮按退避续推，synced=false
// + note 如实回报给前端「稍后自动重试」口径。
func (e *Keys) AdminSetChannelStatus(ctx context.Context, rowId int, enabled bool) (synced bool, note string, err error) {
	var row models.SupplyKeyChannel
	if err := e.Orm.WithContext(ctx).First(&row, "id = ?", rowId).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, "", verrf("渠道不存在")
		}
		e.Log.Errorf("nasub admin channel status get: %s", err)
		return false, "", err
	}
	if row.State != models.SupplyKeyChannelCreated || row.NewapiChannelId == nil || row.Abandoned {
		return false, "", verrf("渠道尚未建成，无法改状态")
	}
	if row.RemoteDeleted {
		return false, "", verrf("站点渠道已删除，无法改状态")
	}
	status := models.SupplyKeyStatusOn
	if !enabled {
		status = models.SupplyKeyStatusOff
	}
	updates := map[string]interface{}{
		"want_status": status, "status_dirty": true, "update_next_at": time.Now().Unix(), "update_lease_token": "",
	}
	if !enabled && !row.Excluded {
		// 聚批渠道上还有同伴密钥 = 摘钥停用（渠道与同伴不受牵连）；没有
		// 同伴 = 渠道级停用。已摘行再停是幂等重申，不动 Excluded。
		var sib int64
		if err := e.Orm.WithContext(ctx).Model(&models.SupplyKeyChannel{}).
			Where("site_id = ? AND newapi_channel_id = ? AND state = ? AND abandoned = false AND excluded = ? AND supply_key_id <> ?",
				row.SiteId, *row.NewapiChannelId, models.SupplyKeyChannelCreated, false, row.SupplyKeyId).
			Count(&sib).Error; err != nil {
			e.Log.Errorf("nasub admin channel status sib: %s", err)
			return false, "", err
		}
		if sib > 0 {
			updates["excluded"] = true
		}
	}
	if err := e.Orm.WithContext(ctx).Model(&models.SupplyKeyChannel{}).
		Where("id = ?", rowId).Updates(updates).Error; err != nil {
		e.Log.Errorf("nasub admin channel status write: %s", err)
		return false, "", err
	}
	if err := resetReadbackForRows(e.Orm.WithContext(ctx), []int{rowId}, time.Now().Unix()); err != nil {
		return false, "", err
	}
	synced, note = e.deliverStatusNow(ctx, rowId)
	// 密钥状态回卷：行级开关是密钥意图的局部投影——全行熄灯即密钥停
	// 用、重新点亮任一行即密钥启用（与密钥级开关整批扇出互为逆操作），
	// 两个页面写的是同一个「密钥在不在服务」
	e.rollupKeyStatus(ctx, row.SupplyKeyId)
	return synced, note, nil
}

// rollupKeyStatus 按行的现实回卷一把密钥的状态：有活行（在途/建成、未摘
// 出、意图启用）即启用，全行熄灯（失败/撤下/停用/摘除）即停用。行级开关
// 与重推在显式动作里就地回卷；状态回读轮（ReconcileStates）只做停用方向
// 的定时收敛——worker 不擅自复活密钥，复活只发生在管理员动作里。两条
// UPDATE 的 WHERE 里各自带着活行判定：单条 SQL 原子读判定写，并发开关
// 不会交错出中间态，两条各改一半也收敛。
func (e *Keys) rollupKeyStatus(ctx context.Context, keyId int) {
	live := "SELECT 1 FROM " + (&models.SupplyKeyChannel{}).TableName() + " c" +
		" WHERE c.supply_key_id = ? AND c.deleted_at = 0 AND c.abandoned = 0 AND c.excluded = 0" +
		" AND c.want_status = ? AND c.state IN (?, ?, ?)"
	args := func() []interface{} {
		return []interface{}{keyId, models.SupplyKeyStatusOn,
			models.SupplyKeyChannelPending, models.SupplyKeyChannelPushing, models.SupplyKeyChannelCreated}
	}
	if err := e.Orm.WithContext(ctx).Exec(
		"UPDATE "+(&models.SupplyKey{}).TableName()+" SET status = ? WHERE id = ? AND status = ? AND NOT EXISTS ("+live+")",
		append([]interface{}{models.SupplyKeyStatusOff, keyId, models.SupplyKeyStatusOn}, args()...)...,
	).Error; err != nil {
		e.Log.Errorf("nasub key status rollup off: %s", err)
	}
	if err := e.Orm.WithContext(ctx).Exec(
		"UPDATE "+(&models.SupplyKey{}).TableName()+" SET status = ? WHERE id = ? AND status = ? AND EXISTS ("+live+")",
		append([]interface{}{models.SupplyKeyStatusOn, keyId, models.SupplyKeyStatusOff}, args()...)...,
	).Error; err != nil {
		e.Log.Errorf("nasub key status rollup on: %s", err)
	}
}

func resetReadbackForKey(tx *gorm.DB, keyId int, now int64) error {
	var ids []int
	if err := tx.Model(&models.SupplyKeyChannel{}).
		Where("supply_key_id = ? AND state = ? AND newapi_channel_id IS NOT NULL AND abandoned = false", keyId, models.SupplyKeyChannelCreated).
		Pluck("id", &ids).Error; err != nil {
		return err
	}
	return resetReadbackForRows(tx, ids, now)
}

func resetReadbackForRows(tx *gorm.DB, rowIds []int, now int64) error {
	if len(rowIds) == 0 {
		return nil
	}
	var siteIds []int
	if err := tx.Model(&models.SupplyKeyChannel{}).Where("id IN ?", rowIds).
		Distinct().Pluck("site_id", &siteIds).Error; err != nil {
		return err
	}
	if err := tx.Model(&models.SupplyKeyChannel{}).Where("id IN ?", rowIds).
		Updates(map[string]interface{}{
			"remote_deleted":            false,
			"state_read_status":         models.StateReadHealthy,
			"state_read_changed_at":     now,
			"state_snapshot_changed_at": now,
			"state_read_error_since":    0,
		}).Error; err != nil {
		return err
	}
	if len(siteIds) == 0 {
		return nil
	}
	if err := tx.Model(&models.Site{}).Where("id IN ?", siteIds).
		Updates(map[string]interface{}{"state_read_next_at": 0, "state_scan_page": 0,
			"state_scan_token": "", "state_scan_started_at": 0}).Error; err != nil {
		return err
	}
	return tx.Model(&models.KeyLogCursor{}).Where("site_id IN ?", siteIds).
		Updates(map[string]interface{}{"stop_after": 0, "stopped_at": 0}).Error
}

// deliverStatusNow 当场把一行的启停意图下发站点：认领对账租约（拦住
// worker 同发）后走对账轮的单行路径（reconcileRow——聚批摘钥/接回整串
// 重写、独占渠道 SetStatus，成功清脏标并刷快照）。前置不满足（守门限
// 流/熔断、站点停用、客户端建不起来）或下发失败都退回异步：退避已由
// deferUpdate 落好或就地落好，对账轮续推，note 带原因。
func (e *Keys) deliverStatusNow(ctx context.Context, rowId int) (synced bool, note string) {
	claimToken, tokenErr := newClaimToken()
	if tokenErr != nil {
		return false, "同步认领失败，稍后自动重试"
	}
	// 放弃同步时把租约退回退避拍（对账轮 60s 后可续推，别压满 120s 租约）
	giveUp := func(reason string) (bool, string) {
		e.Orm.WithContext(ctx).Model(&models.SupplyKeyChannel{}).Where("id = ? AND update_lease_token = ?", rowId, claimToken).
			Updates(map[string]interface{}{"update_next_at": time.Now().Unix() + int64(models.SupplyKeyChannelBackoffMin), "update_lease_token": ""})
		return false, reason
	}
	now := time.Now().Unix()
	// 认领（CAS）：拿不到说明 worker 毫秒级抢先——它本轮就发，口径等价于
	// 「同步进行中」；已干净是幂等重放，按已同步回。
	res := e.Orm.WithContext(ctx).Model(&models.SupplyKeyChannel{}).
		Where("id = ? AND status_dirty = ? AND update_next_at <= ?", rowId, true, now).
		Updates(map[string]interface{}{"update_next_at": now + updateLeaseSec, "update_lease_token": claimToken})
	if res.Error != nil || res.RowsAffected == 0 {
		var fresh models.SupplyKeyChannel
		if err := e.Orm.WithContext(ctx).First(&fresh, "id = ?", rowId).Error; err == nil && !fresh.StatusDirty {
			return true, ""
		}
		return false, "对账轮正在下发"
	}
	var row models.SupplyKeyChannel
	if err := e.Orm.WithContext(ctx).First(&row, "id = ? AND update_lease_token = ?", rowId, claimToken).Error; err != nil {
		return giveUp("渠道行读取失败")
	}
	if !AllowSite(row.SiteId, time.Unix(now, 0)) {
		return giveUp("站点繁忙（限流/熔断），稍后自动同步")
	}
	box, err := requireMasterBox()
	if err != nil {
		return giveUp(err.Error())
	}
	var site models.Site
	if err := e.Orm.WithContext(ctx).First(&site, "id = ?", row.SiteId).Error; err != nil {
		return giveUp("站点不存在或已删除")
	}
	client, err := SiteClient(e.Orm, box, site)
	if err != nil {
		return giveUp(MaskClientErr(err))
	}
	if err := client.SetProxy(site.Proxy); err != nil {
		return giveUp(MaskClientErr(err))
	}
	// 密钥行一起取：摘钥/接回要重写整串钥串，共享站点渠道的全部行都带上
	keyIds := []int{row.SupplyKeyId}
	if row.NewapiChannelId != nil {
		var sibIds []int
		e.Orm.WithContext(ctx).Model(&models.SupplyKeyChannel{}).
			Where("site_id = ? AND newapi_channel_id = ? AND state = ? AND abandoned = false",
				row.SiteId, *row.NewapiChannelId, models.SupplyKeyChannelCreated).
			Pluck("supply_key_id", &sibIds)
		keyIds = append(keyIds, sibIds...)
	}
	var keyRows []models.SupplyKey
	e.Orm.WithContext(ctx).Where("id IN ?", keyIds).Find(&keyRows)
	keyById := make(map[int]models.SupplyKey, len(keyRows))
	for i := range keyRows {
		keyById[keyRows[i].Id] = keyRows[i]
	}
	// 单行对账（与 worker 同一条代码路径：成功清脏标+刷快照，失败退避保意图）
	push := &KeyPush{Service: e.Service}
	push.reconcileRow(ctx, client, row.SiteId, row, keyById, box, now, claimToken)
	push.releaseUpdateClaim(ctx, rowId, claimToken)
	var after models.SupplyKeyChannel
	if err := e.Orm.WithContext(ctx).First(&after, "id = ?", rowId).Error; err == nil && !after.StatusDirty {
		return true, ""
	}
	if after.LastError != "" {
		return false, after.LastError
	}
	return false, "站点同步失败，稍后自动重试"
}

// deliverKeyStatusNow 当场把一把密钥的全部启停意图下发各站点：认领该密
// 钥的全部待下发行（CAS 租约，拦住 worker 同发）后按站点分组——每站一
// 次守门/客户端，逐行走对账轮的单行路径（与 deliverStatusNow 同一条代
// 码：聚批摘钥/接回整串重写、渠道级 SetStatus）。某站失败不拖累别站：
// 该站行退回异步（退避落好，对账轮续推），note 汇总原因；全部清账才报
// 已同步。共享同一渠道的多行各自走一遍（SetStatus 幂等），行行清账。
func (e *Keys) deliverKeyStatusNow(ctx context.Context, keyId int) (synced bool, note string) {
	now := time.Now().Unix()
	claimToken, tokenErr := newClaimToken()
	if tokenErr != nil {
		return false, "同步认领失败，稍后自动重试"
	}
	lease := now + updateLeaseSec
	res := e.Orm.WithContext(ctx).Model(&models.SupplyKeyChannel{}).
		Where("supply_key_id = ? AND status_dirty = ? AND update_next_at <= ?", keyId, true, now).
		Updates(map[string]interface{}{"update_next_at": lease, "update_lease_token": claimToken})
	if res.Error != nil || res.RowsAffected == 0 {
		// 拿不到租约：要么 worker 毫秒级抢先（本轮就发，口径等价），要么
		// 已全部干净（幂等重放按已同步回）
		var dirty int64
		e.Orm.WithContext(ctx).Model(&models.SupplyKeyChannel{}).
			Where("supply_key_id = ? AND status_dirty = ?", keyId, true).Count(&dirty)
		if dirty == 0 {
			return true, ""
		}
		return false, "对账轮正在下发"
	}
	var rows []models.SupplyKeyChannel
	if err := e.Orm.WithContext(ctx).
		Where("supply_key_id = ? AND status_dirty = ? AND update_next_at = ? AND update_lease_token = ?", keyId, true, lease, claimToken).
		Order("site_id ASC, id ASC").Find(&rows).Error; err != nil || len(rows) == 0 {
		return false, "渠道行读取失败"
	}
	// 放弃某站的行：退回退避拍（对账轮 60s 后续推，别压满 120s 租约）
	deferSite := func(siteRows []models.SupplyKeyChannel, reason string) string {
		ids := make([]int, 0, len(siteRows))
		for i := range siteRows {
			ids = append(ids, siteRows[i].Id)
		}
		e.Orm.WithContext(ctx).Model(&models.SupplyKeyChannel{}).
			Where("id IN ? AND update_lease_token = ?", ids, claimToken).
			Updates(map[string]interface{}{"update_next_at": time.Now().Unix() + int64(models.SupplyKeyChannelBackoffMin), "update_lease_token": ""})
		return reason
	}
	box, err := requireMasterBox()
	if err != nil {
		deferSite(rows, err.Error())
		return false, err.Error()
	}
	// 密钥行 + 共享渠道的同伴密钥（摘钥/接回要整串重写钥串）
	keyIds := make([]int, 0, len(rows)+4)
	seenKey := map[int]bool{keyId: true}
	keyIds = append(keyIds, keyId)
	for i := range rows {
		if rows[i].NewapiChannelId == nil {
			continue
		}
		var sibIds []int
		e.Orm.WithContext(ctx).Model(&models.SupplyKeyChannel{}).
			Where("site_id = ? AND newapi_channel_id = ? AND state = ? AND abandoned = false",
				rows[i].SiteId, *rows[i].NewapiChannelId, models.SupplyKeyChannelCreated).
			Pluck("supply_key_id", &sibIds)
		for _, id := range sibIds {
			if !seenKey[id] {
				seenKey[id] = true
				keyIds = append(keyIds, id)
			}
		}
	}
	var keyRows []models.SupplyKey
	e.Orm.WithContext(ctx).Where("id IN ?", keyIds).Find(&keyRows)
	keyById := make(map[int]models.SupplyKey, len(keyRows))
	for i := range keyRows {
		keyById[keyRows[i].Id] = keyRows[i]
	}
	// 按站点分组逐站交付（守门/客户端每站一次，与 worker 的 reconcileSite
	// 同构；站点内逐行，不做渠道去重——SetStatus 幂等，行行清账）
	bySite := make(map[int][]models.SupplyKeyChannel, 4)
	for i := range rows {
		bySite[rows[i].SiteId] = append(bySite[rows[i].SiteId], rows[i])
	}
	siteIds := make([]int, 0, len(bySite))
	for id := range bySite {
		siteIds = append(siteIds, id)
	}
	sort.Ints(siteIds)
	push := &KeyPush{Service: e.Service}
	var notes []string
	for _, siteId := range siteIds {
		siteRows := bySite[siteId]
		if !AllowSite(siteId, time.Unix(now, 0)) {
			notes = append(notes, deferSite(siteRows, "站点繁忙（限流/熔断）"))
			continue
		}
		var site models.Site
		if err := e.Orm.WithContext(ctx).First(&site, "id = ?", siteId).Error; err != nil {
			notes = append(notes, deferSite(siteRows, "站点不存在或已删除"))
			continue
		}
		client, err := SiteClient(e.Orm, box, site)
		if err != nil {
			notes = append(notes, deferSite(siteRows, MaskClientErr(err)))
			continue
		}
		if err := client.SetProxy(site.Proxy); err != nil {
			notes = append(notes, deferSite(siteRows, MaskClientErr(err)))
			continue
		}
		for i := range siteRows {
			push.reconcileRow(ctx, client, siteId, siteRows[i], keyById, box, now, claimToken)
			push.releaseUpdateClaim(ctx, siteRows[i].Id, claimToken)
		}
	}
	// 收口：还有脏行 = 没全发出去（deferUpdate 的退避已落好，意图不丢）
	var dirty int64
	e.Orm.WithContext(ctx).Model(&models.SupplyKeyChannel{}).
		Where("supply_key_id = ? AND status_dirty = ?", keyId, true).Count(&dirty)
	if dirty == 0 {
		return true, ""
	}
	if len(notes) > 0 {
		return false, strings.Join(notes, "；")
	}
	var last models.SupplyKeyChannel
	if err := e.Orm.WithContext(ctx).
		Where("supply_key_id = ? AND status_dirty = ?", keyId, true).
		Order("id DESC").First(&last).Error; err == nil && last.LastError != "" {
		return false, last.LastError
	}
	return false, "部分站点同步失败，稍后自动重试"
}

// setKeyStatusCore 停用/启用核心（行由调用方定位：工作台按可见域，后台全
// 库）：意图事务先落库，随后当场下发各站点（某站失败退回异步续推，意图
// 不丢），返回同步结果给前端「已同步到站点 / 稍后自动重试」两路口径。
func (e *Keys) setKeyStatusCore(ctx context.Context, keyId int, enabled bool) (bool, string, error) {
	status := models.SupplyKeyStatusOn
	if !enabled {
		status = models.SupplyKeyStatusOff
	}
	now := time.Now().Unix()
	if err := e.Orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.SupplyKey{}).Where("id = ?", keyId).
			Updates(map[string]interface{}{"status": status}).Error; err != nil {
			return err
		}
		if enabled {
			// 建成行已全部撤下/失败/站点侧已删的启用：行拨回 pending 重走建渠道
			// （开关的含义是「恢复服务」，失败行也是熄灯——只复活撤下行会让全
			// 失败的密钥开了开关什么都不发生，再与状态回卷互相拉锯；渠道在站
			// 点上已不在——旧渠道 id 一并清掉，重推建成即落新 id。split 就地
			// 改 1：重建是恢复不是攒批，启用一把钥不能等一个可能永不到来的伙
			// 伴凑数。remote_deleted 的建成行一并复活：站点侧渠道已被外部删
			// 掉时行没有任何自动重建路径，留着就是「显示启用、实际无渠道」的
			// 死态——启用就是显式的重建意图）。
			//
			// **换新推送名**：撤下行遗留的旧名（channel_name 与 push_batch_name
			// 同值）指向可能仍存活的批次渠道——部分撤下时整串重写已把本钥剔
			// 除，按名找回会把行直接标成 created，本钥却不在站点钥串里（静默
			// 不服务、零流量零收入零告警，全量审计 2026-12-11 的 P0）。复活行
			// 以全新身份走 fresh 路径独立建渠道：新名带随机段全局唯一，按名找
			// 回只会命中自己这把钥的新渠道。
			var key models.SupplyKey
			if err := tx.First(&key, "id = ?", keyId).Error; err != nil {
				return err
			}
			var revive []models.SupplyKeyChannel
			if err := tx.Where("supply_key_id = ? AND (state IN ? OR (state = ? AND remote_deleted = ?))",
				keyId, []string{models.SupplyKeyChannelRemoved, models.SupplyKeyChannelFailed},
				models.SupplyKeyChannelCreated, true).Find(&revive).Error; err != nil {
				return err
			}
			for i := range revive {
				if err := tx.Model(&models.SupplyKeyChannel{}).Where("id = ?", revive[i].Id).
					Updates(map[string]interface{}{
						"state": models.SupplyKeyChannelPending, "abandoned": false,
						"newapi_channel_id": nil, "want_delete": false, "excluded": false,
						"status_dirty": false, "keys_dirty": false, "config_dirty": false,
						"want_status": models.SupplyKeyStatusOn, "attempts": 0,
						"split": 1, "next_attempt_at": now, "last_error": "",
						"channel_name": PushName(key.Label), "push_batch_name": "",
						"remote_deleted": false, "cached_status": 0,
					}).Error; err != nil {
					return err
				}
			}
		}
		// 未建成行（待推/在途）也落意图：不然停用密钥后 pending 行带着
		// want=1 进「有活行」口径，回卷被在途行骗到；建成按 pushChunk 的
		// kr.Status 兜底停用（两道保险同值），行内意图与现实一致
		if err := tx.Model(&models.SupplyKeyChannel{}).
			Where("supply_key_id = ? AND state IN ? AND abandoned = false", keyId,
				[]string{models.SupplyKeyChannelPending, models.SupplyKeyChannelPushing}).
			Update("want_status", status).Error; err != nil {
			return err
		}
		// 建成行逐渠道落意图：有同伴（未摘除的）走摘钥/接钥，没有走渠道级
		var rows []models.SupplyKeyChannel
		if err := tx.Model(&models.SupplyKeyChannel{}).
			Where("supply_key_id = ? AND state = ? AND newapi_channel_id IS NOT NULL AND abandoned = false", keyId, models.SupplyKeyChannelCreated).
			Find(&rows).Error; err != nil {
			return err
		}
		for i := range rows {
			updates := map[string]interface{}{
				"want_status": status, "status_dirty": true, "update_next_at": now, "update_lease_token": "",
			}
			if !enabled {
				var sib int64
				if err := tx.Model(&models.SupplyKeyChannel{}).
					Where("site_id = ? AND newapi_channel_id = ? AND state = ? AND abandoned = false AND excluded = ? AND supply_key_id <> ?",
						rows[i].SiteId, *rows[i].NewapiChannelId, models.SupplyKeyChannelCreated, false, keyId).
					Count(&sib).Error; err != nil {
					return err
				}
				if sib > 0 {
					// 摘钥：对账轮按 Excluded 重写钥串，渠道与同伴不动
					updates["excluded"] = true
				}
			}
			if err := tx.Model(&models.SupplyKeyChannel{}).Where("id = ?", rows[i].Id).
				Updates(updates).Error; err != nil {
				return err
			}
		}
		return resetReadbackForKey(tx, keyId, now)
	}); err != nil {
		return false, "", err
	}
	synced, note := e.deliverKeyStatusNow(ctx, keyId)
	// 密钥状态回卷收敛（事务已写目标值，这里按行现实对账——复活失败行等
	// 场景两处口径就此归一）
	e.rollupKeyStatus(ctx, keyId)
	return synced, note, nil
}

// ChangeKey 换一把密钥的内容：本地重封新钥 + 换钥时间，受影响的站点渠道
// 打换钥脏标记。聚批渠道一行换钥 = 整个站点渠道的钥串都要重写——脏标记
// 落在共享同一站点渠道 id 的全部子表行上，下发时按渠道重新聚合钥串。
func (e *Keys) ChangeKey(ctx context.Context, callerId, keyId int, newKey string) error {
	row, err := e.ownKey(ctx, callerId, keyId)
	if err != nil {
		return err
	}
	newKey = strings.TrimSpace(newKey)
	if newKey == "" {
		return verrf("请粘贴新密钥")
	}
	if len(newKey) > models.SupplyKeyMaxBytes {
		return verrf("密钥文本过大（上限 64KB）")
	}
	box, err := requireMasterBox()
	if err != nil {
		return err
	}
	sealed := box.Seal("supply_key", []byte(newKey))
	return e.Orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.SupplyKey{}).Where("id = ?", row.Id).
			Updates(map[string]interface{}{"key_sealed": sealed, "key_updated_at": time.Now().Unix()}).Error; err != nil {
			return err
		}
		// 受影响站点渠道：本密钥的建成行所指向的站点渠道 id 全集
		var ids []int
		if err := tx.Model(&models.SupplyKeyChannel{}).
			Where("supply_key_id = ? AND state = ? AND newapi_channel_id IS NOT NULL AND abandoned = false", row.Id, models.SupplyKeyChannelCreated).
			Pluck("newapi_channel_id", &ids).Error; err != nil {
			return err
		}
		if len(ids) == 0 {
			return resetReadbackForKey(tx, row.Id, time.Now().Unix())
		}
		// 受影响站点渠道：本密钥的建成行所指向的站点渠道 id 全集；已摘出
		// 的行不打标（钥不在站点串里，换钥经接回时按当前密文带上）
		if err := tx.Model(&models.SupplyKeyChannel{}).
			Where("newapi_channel_id IN ? AND state = ? AND abandoned = false AND excluded = ?", ids, models.SupplyKeyChannelCreated, false).
			Updates(map[string]interface{}{
				"keys_dirty": true, "update_next_at": time.Now().Unix(), "update_lease_token": "",
			}).Error; err != nil {
			return err
		}
		return resetReadbackForKey(tx, row.Id, time.Now().Unix())
	})
}

// Offline 撤下一把密钥：建成渠道打待撤标记（对账轮 DeleteChannel → 行转
// removed 保留历史）；在途推送（pushing）的行预打同一枚待撤标记——推送
// 若建成，created 不清标记、对账轮把渠道删掉；若没成，推送侧按 want_delete
// 就地收口。未建成的行直接收口：pending 转 removed（认领链从此看不见它），
// failed 原地废弃只挂废弃标（失败原因留给页面）——站点上不留孤儿，本地
// 日志与历史不丢（行与日志都在）。
func (e *Keys) Offline(ctx context.Context, callerId, keyId int) error {
	if _, err := e.ownKey(ctx, callerId, keyId); err != nil {
		return err
	}
	return e.offlineKeyCore(ctx, keyId)
}

// AdminOffline 后台「密钥管理」的撤下：同核心，无可见域过滤。
func (e *Keys) AdminOffline(ctx context.Context, keyId int) error {
	if _, err := e.locateKey(ctx, keyId); err != nil {
		return err
	}
	return e.offlineKeyCore(ctx, keyId)
}

// offlineKeyCore 撤下核心（行由调用方定位）。两条 UPDATE 的**顺序是正确
// 性的一部分**：先收口（pending 无批次行转 removed）再打标（want_delete）。
// 若反过来，认领恰好在「打标已执行、收口未执行」之间把 pending 无批次行
// CAS 成 pushing，两条谓词都够不着它（打标只认 created/pushing/带批次名
// 的 pending，收口只认 pending）——行逃逸：照常建渠道、继续服务出账，撤
// 下意图静默丢失。先收口后打标则任何交错都闭合：收口前被认领 → 行已是
// pushing → 打标命中；收口后才被认领 → CAS 落在 removed 行上直接落空。
func (e *Keys) offlineKeyCore(ctx context.Context, keyId int) error {
	now := time.Now().Unix()
	return e.Orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.SupplyKey{}).Where("id = ?", keyId).
			Update("status", models.SupplyKeyStatusOff).Error; err != nil {
			return err
		}
		// 未建成的行先收口：pending 无批次名转 removed（认领链从此看不见
		// 它）；此后的认领 CAS 落在 removed 行上直接失败，不存在逃逸窗口
		if err := tx.Model(&models.SupplyKeyChannel{}).
			Where("supply_key_id = ? AND state = ? AND abandoned = false AND push_batch_name = ''", keyId,
				models.SupplyKeyChannelPending).
			Updates(map[string]interface{}{
				"state": models.SupplyKeyChannelRemoved, "abandoned": true,
			}).Error; err != nil {
			return err
		}
		// 建成与在途：同一枚 want_delete——成与不成都有人负责收尾（建成行
		// 必有渠道 id，对账轮只认 state=created；在途行先走推送侧的收口；
		// 收口与打标之间被认领的行此刻已是 pushing，同样被这里打上标记）
		if err := tx.Model(&models.SupplyKeyChannel{}).
			Where("supply_key_id = ? AND abandoned = false AND (state IN ? OR (state = ? AND push_batch_name <> ''))", keyId,
				[]string{models.SupplyKeyChannelCreated, models.SupplyKeyChannelPushing}, models.SupplyKeyChannelPending).
			Updates(map[string]interface{}{
				"want_delete": true, "update_next_at": now, "update_lease_token": "",
			}).Error; err != nil {
			return err
		}
		return tx.Model(&models.SupplyKeyChannel{}).
			Where("supply_key_id = ? AND state = ? AND abandoned = false", keyId,
				models.SupplyKeyChannelFailed).
			Update("abandoned", true).Error
	})
}

// RepushConfig 重推一把密钥的冻结配置（推送名/模型名单）：建成渠道打配
// 置脏标记——对账轮 UpdateChannel（定点补 name/models，不碰 key）。
func (e *Keys) RepushConfig(ctx context.Context, callerId, keyId int) error {
	if _, err := e.ownKey(ctx, callerId, keyId); err != nil {
		return err
	}
	return e.repushConfigCore(ctx, keyId)
}

// AdminRepushConfig 后台「密钥管理」的配置重推：同核心，无可见域过滤。
func (e *Keys) AdminRepushConfig(ctx context.Context, keyId int) error {
	if _, err := e.locateKey(ctx, keyId); err != nil {
		return err
	}
	return e.repushConfigCore(ctx, keyId)
}

// repushConfigCore 配置重推核心（行由调用方定位）。
func (e *Keys) repushConfigCore(ctx context.Context, keyId int) error {
	now := time.Now().Unix()
	err := e.Orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.SupplyKeyChannel{}).
			Where("supply_key_id = ? AND state = ? AND newapi_channel_id IS NOT NULL AND abandoned = false", keyId, models.SupplyKeyChannelCreated).
			Updates(map[string]interface{}{
				"config_dirty": true, "update_next_at": now, "update_lease_token": "",
			}).Error; err != nil {
			return err
		}
		// 补推：终态 failed 的行拨回 pending 重走建渠道（显式人工动作；重
		// 复建渠道的残余风险由推送时按名找回兜底；split 就地改 1——补推是
		// 恢复不是攒批，与启用接回同口径）
		if err := tx.Model(&models.SupplyKeyChannel{}).
			Where("supply_key_id = ? AND state = ? AND abandoned = false", keyId, models.SupplyKeyChannelFailed).
			Updates(map[string]interface{}{
				"state": models.SupplyKeyChannelPending, "attempts": 0,
				"split": 1, "next_attempt_at": now, "last_error": "",
			}).Error; err != nil {
			return err
		}
		return resetReadbackForKey(tx, keyId, now)
	})
	if err != nil {
		return err
	}
	// 重推是显式复活：failed 行已拨回 pending（活行），密钥状态跟着回卷
	// 启用——不然定时回卷（全行熄灯→停用）会把刚重推的密钥又按下去
	e.rollupKeyStatus(ctx, keyId)
	return nil
}

// locateKey 后台全库定位一把密钥（路由层 SupplierGuard 挡供应商，此处无
// 可见域边界）；不存在同口径「密钥不存在」。
func (e *Keys) locateKey(ctx context.Context, keyId int) (*models.SupplyKey, error) {
	var row models.SupplyKey
	if err := e.Orm.WithContext(ctx).First(&row, "id = ?", keyId).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, verrf("密钥不存在")
		}
		e.Log.Errorf("nasub admin key get: %s", err)
		return nil, err
	}
	return &row, nil
}

// TestRow 测一个渠道子行的连通性（new-api 的渠道测试，跑一次真实模型调
// 用；model 空 = 站点自选，指定则测指定模型）：失败是结果不是错误。行须
// 属于家族内且已建成。
func (e *Keys) TestRow(ctx context.Context, callerId, rowId int, model string) (bool, string, float64, error) {
	var sub models.SupplyKeyChannel
	if err := e.Orm.WithContext(ctx).First(&sub, "id = ?", rowId).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, "", 0, verrf("渠道不存在")
		}
		e.Log.Errorf("nasub key test row: %s", err)
		return false, "", 0, err
	}
	var keyRow models.SupplyKey
	if err := e.Orm.WithContext(ctx).First(&keyRow, "id = ?", sub.SupplyKeyId).Error; err != nil {
		return false, "", 0, verrf("渠道不存在")
	}
	scope := e.ownerScope(ctx, callerId)
	if !containsInt(scope, keyRow.OwnerUserId) {
		return false, "", 0, verrf("渠道不存在")
	}
	return e.testRowCore(ctx, &sub, model)
}

// AdminTestRow 后台「密钥管理」的渠道测试：同核心，无可见域过滤。
func (e *Keys) AdminTestRow(ctx context.Context, rowId int, model string) (bool, string, float64, error) {
	var sub models.SupplyKeyChannel
	if err := e.Orm.WithContext(ctx).First(&sub, "id = ?", rowId).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, "", 0, verrf("渠道不存在")
		}
		e.Log.Errorf("nasub admin key test row: %s", err)
		return false, "", 0, err
	}
	return e.testRowCore(ctx, &sub, model)
}

// testRowCore 渠道测试核心（行由调用方定位与鉴权）。
func (e *Keys) testRowCore(ctx context.Context, sub *models.SupplyKeyChannel, model string) (bool, string, float64, error) {
	if sub.State != models.SupplyKeyChannelCreated || sub.NewapiChannelId == nil {
		return false, "", 0, verrf("渠道尚未建成，无法测试")
	}
	if err := resetReadbackForRows(e.Orm.WithContext(ctx), []int{sub.Id}, time.Now().Unix()); err != nil {
		return false, "", 0, err
	}
	box, err := requireMasterBox()
	if err != nil {
		return false, "", 0, err
	}
	var site models.Site
	if err := e.Orm.WithContext(ctx).First(&site, "id = ?", sub.SiteId).Error; err != nil {
		return false, "", 0, verrf("站点不存在或已删除")
	}
	client, err := SiteClient(e.Orm, box, site)
	if err != nil {
		return false, "", 0, verrf("%s", MaskClientErr(err))
	}
	ok, msg, secs, err := client.TestChannel(ctx, *sub.NewapiChannelId, newapi.TestOptions{Model: model})
	if err != nil {
		return false, "", 0, verrf("%s", MaskClientErr(err))
	}
	return ok, msg, secs, nil
}
