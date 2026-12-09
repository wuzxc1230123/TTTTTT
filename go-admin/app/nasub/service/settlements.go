package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"sort"
	"strings"
	"time"

	plog "github.com/go-admin-team/go-admin-core/v2/logger"
	"github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"go-admin/app/nasub/dbx"
	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/dto"
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/syncinfra"
)

// settlements.go —— 按天按模型的结算出账：worker 每轮把请求日志（有归属
// 的消费日志）按「出账主体 × UTC 自然日 × 模型」聚合，折扣当场查站点推送规则
// （EffectiveRate 同语义：明细启用行 = rate，停用行/不在明细/无规则 = 面值
// 1——折扣的编辑、启停即时作用于下一次出账），金额 = 用量 × 折扣六位小数
// 量化，Σ明细 = 账单。
//
// 出账主体 = 供应商（nasub_portal / nasub_portal_master 角色 + 档案行，
// Level != 3）与子代理（nasub_portal_sub 角色）两类账号，各自一本账；平台
// 自传号（工作台角色都不挂）的用量不出账。后台「结算记录」页看全库，工作
// 台「结算记录」页（/nasub/portal/settlements）看调用者自己。
//
// 出账节律：账单日锚定 UTC，昨天的账在「日终 + SettlementDelaySec」（UTC
// 01:00）后的首轮才首出——给日志同步舰队（60s 轮）留出收尾时宽；每天出账
// 前先验「日志就绪」（laggingSites：启用且有渠道的站点游标推过日终、无
// 欠账段），没收全的整日让路并落 deferred 读数——宁可晚出，不可缺数据出
// 账。最终一致的老三样同样成立：幂等重算（值不变不写，updated_at 不抖）、
// 缺单补账（BackfillDays 窗口）、迟到对账（RecomputeDays 窗口全量重算）；
// 重算窗内的日子出账后顺带做 stat 对账读数（本地合计 vs 站点合计，diff 落
// 痕不改账）。每轮收口在单写者租约上（多实例一台在跑、轮内按日续租），
// panic 兜底与 key_logs.go 同款。
type Settlements struct {
	service.Service
	// nowf 让测试把时钟拨快拨慢（nil = 真实时间）。
	nowf func() int64
	// statQuota 向站点问一个渠道在窗口内的消费 quota 合计（/api/log/stat）
	// ——测试注入替换真实实现（nil = statQuotaViaSite 走 SiteClient）。
	statQuota func(ctx context.Context, site *models.Site, channelID int, start, end int64) (int64, error)
	lease     *syncinfra.Lease
}

// settleBillData 是一个供应商一天的聚合结果（写账的入参）。
type settleBillData struct {
	rows   int64
	usage  float64
	amount float64
	items  []models.SettlementBillItem // 模型名升序，行内字段已量化
	// rates 是本单实际用到的折扣查表（rateKeyOf 键 → 折扣，含面值命中）：
	// 写账时冻进 RateSnapshot，重算时作为单价 override——折扣编辑不追溯
	// 已出账单。
	rates map[string]float64
}

// Start 在自己的 goroutine 里跑出账轮询；首轮立即执行（重启捡起漏掉的
// 日子），其后按 SettlementRoundEverySec 节拍。
func (e *Settlements) Start() {
	host, _ := os.Hostname()
	e.lease = syncinfra.NewLease(e.Orm, fmt.Sprintf("%s:%d:settle", host, os.Getpid()), syncinfra.LeaseSlotSettle)
	ticker := time.NewTicker(models.SettlementRoundEverySec * time.Second)
	defer ticker.Stop()
	e.Round(context.Background())
	for range ticker.C {
		e.Round(context.Background())
	}
}

// Round 一轮：窗口 [昨日−(BackfillDays−1), 昨日] 逐日出账（账单日是 UTC
// 自然日），最近 RecomputeDays 天（含昨日）全量重算对账（站点日志欠账/
// 迟到最常见落在这里），更早的日子缺单补、有单冻结。昨天的账要等「日终
// + SettlementDelaySec」（UTC 01:00）之后的首轮才首出；今天永不出账。
// 每天出账前先验日志就绪（laggingSites 闸门），没收全的整日让路并落
// deferred 读数；重算窗内的日子出账后做 stat 对账读数。返回本轮实际写账
// 的张数。租约不在手就整轮让路（单写者）；轮内按日续租，易主即止——余
// 下日子归新持有者的下一轮（与日志同步舰队同款）。
func (e *Settlements) Round(ctx context.Context) (n int) {
	// 轮级兜底：后台 goroutine 里的 panic 没人接就是整个进程退出——记下
	// 来，下一轮照常跑。
	defer func() {
		if r := recover(); r != nil {
			e.errorf("nasub settlement round panic: %v", r)
			n = 0
		}
	}()
	now := e.now()
	if e.lease != nil && !e.lease.Acquire(now) {
		return 0
	}
	// 账单日锚定 UTC：最新一张可出的账单日 = 满足「日终 + SettlementDelaySec
	// ≤ now」的最近一天——正常是昨天；UTC 01:00 未到则昨天还没到期，最新
	// = 前日（今天无论如何不进窗口）。
	nowT := time.Unix(now, 0).UTC()
	todayStart := time.Date(nowT.Year(), nowT.Month(), nowT.Day(), 0, 0, 0, 0, time.UTC)
	latest := todayStart.AddDate(0, 0, -1)
	if now < latest.AddDate(0, 0, 1).Unix()+models.SettlementDelaySec {
		latest = latest.AddDate(0, 0, -1)
	}
	deferred := make([]string, 0, 2)
	for i := models.SettlementBackfillDays - 1; i >= 0; i-- {
		// 按日续租：一轮再长也在 TTL 内续着，别让一轮跑过 TTL 被别的实例
		// 截胡成双写者。
		if e.lease != nil && !e.lease.Acquire(e.now()) {
			return n
		}
		billDate := latest.AddDate(0, 0, -i).Format("2006-01-02")
		start, end, err := dayRange(billDate)
		if err != nil {
			e.errorf("nasub settlement day range %s: %s", billDate, err)
			continue
		}
		// 日志就绪闸门：游标没收全的日子整日让路（含重算日——用残缺的
		// 日志重算会把写对的账单改小，等收全再动）。让路落痕：滞后站点各
		// 落一行 deferred 读数——「为什么今天没账单」在结算页上看得见，
		// 不只活在日志里。
		if lag, ok := e.laggingSites(ctx, end); !ok || len(lag) > 0 {
			deferred = append(deferred, billDate)
			e.markDeferred(ctx, billDate, lag)
			continue
		}
		n += e.settleDay(ctx, billDate, i < models.SettlementRecomputeDays)
		// 重算窗内的日子做对账读数（每站点每天至多一次，ok/diff 六小时节
		// 流）：本地合计 vs 站点 /api/log/stat 合计，diff 落痕不改账——重
		// 算窗内下一轮按日志改写，冻结后靠人工重算。
		if i < models.SettlementRecomputeDays {
			e.reconcileDay(ctx, billDate, start, end)
		}
	}
	if len(deferred) > 0 {
		// 让路心跳：缺了这条日志，「某天的账一直没出」就只剩谜面（每轮
		// 一条聚合行，不逐日刷屏）。
		e.infof("nasub settlement deferred %s: request-log sync not caught up to day end", strings.Join(deferred, ","))
	}
	return n
}

// laggingSites 日志游标没收全的站点清单（出账闸门与让路落痕共用）：每个
// 「启用且有建成渠道」的站点，游标须推过该日日终（cursor_at ≥ end——新
// 数据上界越过日终）且无欠账段（backlog_from = 0——没有低于水位的未读旧
// 段）；从没同步过的新站点没有游标行，按 0 读同样拦住。停用站点不在此列
// ——它不再产生同步，账以停用前抄到的为准。ok=false 表示查询出错（按未
// 就绪处理：宁可晚出账，不可缺数据出账；让路落痕那侧对错不敏感）。
func (e *Settlements) laggingSites(ctx context.Context, end int64) (lag []int64, ok bool) {
	if err := e.Orm.WithContext(ctx).
		Table("nasub_site AS s").
		Joins("LEFT JOIN nasub_key_log_cursor AS c ON c.site_id = s.id").
		Where("s.enabled = ? AND s.id IN (SELECT DISTINCT site_id FROM nasub_supply_key_channel WHERE newapi_channel_id IS NOT NULL)", true).
		Where("COALESCE(c.cursor_at, 0) < ? OR COALESCE(c.backlog_from, 0) > 0", end).
		Pluck("s.id", &lag).Error; err != nil {
		e.errorf("nasub settlement logs ready: %s", err)
		return nil, false
	}
	return lag, true
}

// markDeferred 让路落痕：滞后站点各落一行 deferred 读数（checked_at 随轮
// 更新——它同时是「闸门还堵着」的心跳；站点收全后下一轮 reconcile 翻正）。
func (e *Settlements) markDeferred(ctx context.Context, billDate string, lag []int64) {
	for _, siteId := range lag {
		e.upsertReconcile(ctx, siteId, billDate, models.SettleReconcileDeferred,
			"日志游标未过该日日终或仍有欠账段，整日让路未出账", 0, 0)
	}
}

// reconcileDay 一天的对账读数：对每个「启用且有建成渠道」的站点，本地
// 该日合计 vs 站点 /api/log/stat 合计。节流：ok/diff 六小时内不重查；
// error/deferred 每轮都试（翻正要快）。
func (e *Settlements) reconcileDay(ctx context.Context, billDate string, start, end int64) {
	var sites []models.Site
	if err := e.Orm.WithContext(ctx).
		Where("enabled = ? AND id IN (SELECT DISTINCT site_id FROM nasub_supply_key_channel WHERE newapi_channel_id IS NOT NULL)", true).
		Order("id ASC").Find(&sites).Error; err != nil {
		e.errorf("nasub settlement reconcile sites: %s", err)
		return
	}
	for i := range sites {
		var prev models.SettlementReconcile
		findErr := e.Orm.WithContext(ctx).
			Where("site_id = ? AND bill_date = ?", sites[i].Id, billDate).
			First(&prev).Error
		if findErr == nil &&
			(prev.Status == models.SettleReconcileOK || prev.Status == models.SettleReconcileDiff) &&
			prev.CheckedAt > e.now()-6*3600 {
			continue // ok/diff 六小时节流；error/deferred 总是重试
		}
		e.reconcileSite(ctx, &sites[i], billDate, start, end)
	}
}

// reconcileSite 一个站点一天的对账：本地按站点渠道聚合的 quota vs 站点
// stat 的渠道合计，逐渠道比，落一行读数。问不到（限流/网络/配置）落
// error——不误报 diff；有差异落 diff 并 warn（账单不动，重算窗内下一轮
// 按日志改写，冻结后靠人工重算）。
func (e *Settlements) reconcileSite(ctx context.Context, site *models.Site, billDate string, start, end int64) {
	// 本地：该站该日按站点渠道聚合（含无归属行？不会——入库前已按归属
	// 过滤；同渠道的平台号用量两边同算，口径一致）。
	var local []struct {
		Channel int
		Quota   int64
	}
	if err := e.Orm.WithContext(ctx).
		Table("nasub_key_request_log").
		Select("newapi_channel_id AS channel, COALESCE(SUM(quota), 0) AS quota").
		Where("site_id = ? AND created_at >= ? AND created_at < ?", site.Id, start, end).
		Group("newapi_channel_id").Scan(&local).Error; err != nil {
		e.errorf("nasub settlement reconcile local site=%d: %s", site.Id, err)
		return
	}
	localOf := make(map[int]int64, len(local))
	var localTotal int64
	for i := range local {
		localOf[local[i].Channel] = local[i].Quota
		localTotal += local[i].Quota
	}
	// 渠道清单：凡拿到过站点渠道 id 的子表行（与日志归属同口径，含已摘
	// 除/已撤下的——它们的历史用量本地照抄、站点照记）。
	var chans []int
	if err := e.Orm.WithContext(ctx).Model(&models.SupplyKeyChannel{}).
		Where("site_id = ? AND newapi_channel_id IS NOT NULL", site.Id).
		Distinct().Pluck("newapi_channel_id", &chans).Error; err != nil {
		e.errorf("nasub settlement reconcile chans site=%d: %s", site.Id, err)
		return
	}
	var remoteTotal int64
	var diffParts []string
	for _, ch := range chans {
		remote, err := e.quotaOf(ctx, site, ch, start, end)
		if err != nil {
			e.upsertReconcile(ctx, int64(site.Id), billDate, models.SettleReconcileError,
				"站点 stat 问不到: "+clipErr(err.Error()), localTotal, remoteTotal)
			return
		}
		remoteTotal += remote
		if remote != localOf[ch] {
			diffParts = append(diffParts, fmt.Sprintf("渠道%d 本地%d 站点%d", ch, localOf[ch], remote))
		}
	}
	if len(diffParts) == 0 {
		e.upsertReconcile(ctx, int64(site.Id), billDate, models.SettleReconcileOK, "", localTotal, remoteTotal)
		return
	}
	e.warnf("nasub settlement reconcile %s site=%d mismatch: %s", billDate, site.Id, strings.Join(diffParts, "; "))
	e.upsertReconcile(ctx, int64(site.Id), billDate, models.SettleReconcileDiff,
		clipErr(strings.Join(diffParts, "; ")), localTotal, remoteTotal)
}

// quotaOf 问站点一个渠道窗口内的消费 quota：测试注入优先，否则真实实现。
func (e *Settlements) quotaOf(ctx context.Context, site *models.Site, channelID int, start, end int64) (int64, error) {
	if e.statQuota != nil {
		return e.statQuota(ctx, site, channelID, start, end)
	}
	return e.statQuotaViaSite(ctx, site, channelID, start, end)
}

// statQuotaViaSite 真实实现：走站点客户端的 /api/log/stat（type=2 由客户
// 端钉死），过守门（限流/熔断与日志同步共用计数）与主密钥配置。
func (e *Settlements) statQuotaViaSite(ctx context.Context, site *models.Site, channelID int, start, end int64) (int64, error) {
	if !AllowLogSite(site.Id, time.Now()) {
		return 0, verrf("站点日志接口限流/熔断中")
	}
	box, err := requireMasterBox()
	if err != nil {
		return 0, err
	}
	client, err := SiteClient(e.Orm, box, *site)
	if err != nil {
		return 0, err
	}
	stat, err := client.LogStat(ctx, channelID, newapi.LogQuery{Start: start, End: end})
	if err != nil {
		return 0, err
	}
	return stat.Quota, nil
}

// upsertReconcile 落/翻一行对账读数（替换式：状态随最新一轮走）。
func (e *Settlements) upsertReconcile(ctx context.Context, siteId int64, billDate, status, detail string, local, remote int64) {
	row := models.SettlementReconcile{
		SiteId: siteId, BillDate: billDate, Status: status, Detail: clipErr(detail),
		LocalQuota: local, RemoteQuota: remote, CheckedAt: e.now(),
	}
	if err := e.Orm.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "site_id"}, {Name: "bill_date"}},
		DoUpdates: clause.AssignmentColumns([]string{"local_quota", "remote_quota", "status", "detail", "checked_at"}),
	}).Create(&row).Error; err != nil {
		e.errorf("nasub settlement reconcile write site=%d date=%s: %s", siteId, billDate, err)
	}
}

// settleDay 出一天（billDate）的账：聚合一次得到每个供应商的结果，逐家
// 写账。recompute = true 时全量重算（值不变不写）；false 时只给还没有账
// 单的供应商补单（已有行视为冻结，迟到数据不改写）。已出账单带着折扣快
// 照（RateSnapshot）进聚合：重算沿用出账时的单价——迟到日志只增金额不
// 改单价；快照里没有的键（迟到日志里的全新模型）按当前规则并进快照。
func (e *Settlements) settleDay(ctx context.Context, billDate string, recompute bool) int {
	start, end, err := dayRange(billDate)
	if err != nil {
		e.errorf("nasub settlement day range %s: %s", billDate, err)
		return 0
	}
	data, err := e.computeDay(ctx, start, end, e.loadRateSnapshots(ctx, billDate))
	if err != nil {
		return 0 // computeDay 已记日志
	}
	if len(data) == 0 {
		return 0
	}
	ids := make([]int, 0, len(data))
	for id := range data {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	written := 0
	for _, id := range ids {
		if !recompute {
			var have int64
			if err := e.Orm.WithContext(ctx).Model(&models.SettlementBill{}).
				Where("supplier_user_id = ? AND bill_date = ?", id, billDate).
				Count(&have).Error; err != nil {
				e.errorf("nasub settlement have count: %s", err)
				continue
			}
			if have > 0 {
				continue // 冻结日：已有账单不改写
			}
		}
		ok, err := e.writeBill(ctx, id, billDate, data[id], "定时")
		if err != nil {
			continue // writeBill 已记日志
		}
		if ok {
			written++
		}
	}
	return written
}

// RunDaily 全量重算某一天的账单（测试与运维兜底入口，幂等）：对该日有
// 用量的每个供应商写账（值不变不写），byName 记进账单的生成来源。不经
// Round 的延迟与日志就绪闸门——运维显式点名要的就是当下这份账；修完同
// 步再跑一次即按新数据重写。reprice = false（默认）沿用各账单出账时的
// 折扣快照——数据修复口径，迟到日志只增金额不改单价；reprice = true 按
// 当前规则重算单价并刷新快照——纠正折扣配错的显式动作。
func (e *Settlements) RunDaily(ctx context.Context, billDate, byName string, reprice bool) (int, error) {
	start, end, err := dayRange(billDate)
	if err != nil {
		return 0, err
	}
	var snaps map[int]map[string]float64
	if !reprice {
		snaps = e.loadRateSnapshots(ctx, billDate)
	}
	data, err := e.computeDay(ctx, start, end, snaps)
	if err != nil {
		return 0, err
	}
	ids := make([]int, 0, len(data))
	for id := range data {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	written := 0
	for _, id := range ids {
		ok, werr := e.writeBill(ctx, id, billDate, data[id], byName)
		if werr != nil {
			return written, werr
		}
		if ok {
			written++
		}
	}
	return written, nil
}

// SettlementDayRange 校验并折算账单日（apis 层的语义校验入口；包内各处
// 直接走 dayRange）。
func SettlementDayRange(billDate string) (int64, int64, error) {
	return dayRange(billDate)
}

// dayRange 把账单日（2006-01-02，UTC）折成 unix 秒窗口 [start, end)（左
// 闭右开；UTC 无夏令时，AddDate 跨日恒稳）。账单日与日志时刻同在绝对时间
// 轴上切日——账单口径不随部署服务器时区漂移。
func dayRange(billDate string) (int64, int64, error) {
	day, err := time.ParseInLocation("2006-01-02", billDate, time.UTC)
	if err != nil {
		return 0, 0, verrf("账单日期不合法（应为 2006-01-02）")
	}
	return day.Unix(), day.AddDate(0, 0, 1).Unix(), nil
}

// computeDay 聚合一天：请求日志 JOIN 密钥主表（渠道分类）与站点（换算
// 单位），GROUP BY (提交者, 站点, 分类, 模型)；提交者收窄到供应商集合
//（nasub_portal / nasub_portal_master 角色 + 档案行，Level 3 除外；或
// nasub_portal_sub 角色的子代理）；折扣一把载入全部推送规则建查表。
// overrides 是已出账单的折扣快照（供应商 → 查表）：命中键按快照单价
// （折扣编辑不追溯），快照没有的键按当前规则——每个实际用到的键（含面
// 值命中）记进该供应商结果的 rates，写账时冻进账单。返回 供应商 → 聚
// 合结果（金额与明细已量化）。
func (e *Settlements) computeDay(ctx context.Context, start, end int64, overrides map[int]map[string]float64) (map[int]*settleBillData, error) {
	var rows []struct {
		OwnerUserId  int
		SiteId       int64
		ChannelType  *string
		ModelName    string
		Quota        int64
		Cnt          int64
		QuotaPerUnit float64
	}
	if err := e.Orm.WithContext(ctx).
		Table("nasub_key_request_log AS l").
		Joins("LEFT JOIN nasub_supply_key AS k ON k.id = l.supply_key_id").
		Joins("LEFT JOIN nasub_site AS s ON s.id = l.site_id").
		Select("l.owner_user_id, l.site_id, k.channel_type, l.model_name, SUM(l.quota) AS quota, COUNT(*) AS cnt, COALESCE(s.quota_per_unit, 0) AS quota_per_unit").
		Where("l.created_at >= ? AND l.created_at < ?", start, end).
		Group("l.owner_user_id, l.site_id, k.channel_type, l.model_name, s.quota_per_unit").
		Scan(&rows).Error; err != nil {
		e.Log.Errorf("nasub settlement aggregate: %s", err)
		return nil, err
	}
	if len(rows) == 0 {
		return map[int]*settleBillData{}, nil
	}

	// 出账主体集合：本日有日志的提交者 ∩（nasub_portal / nasub_portal_master
	// 角色 + 档案行且 Level != 3，或 nasub_portal_sub 角色的子代理账号）——
	// 供应商（含总供应商）与子代理各自一本账。平台自传号（工作台角色都不
	// 挂）天然落在集合外；master 角色当前创建流程不赋值，但常量是正式口径
	// 的一部分，挂上即出账，不留静默漏账的口子。
	ownerIds := make([]int, 0, len(rows))
	seen := make(map[int]bool, len(rows))
	for i := range rows {
		if !seen[rows[i].OwnerUserId] {
			seen[rows[i].OwnerUserId] = true
			ownerIds = append(ownerIds, rows[i].OwnerUserId)
		}
	}
	var supplierIds []int
	if err := e.Orm.WithContext(ctx).
		Table("sys_user AS u").
		Joins("JOIN sys_role AS r ON r.role_id = u.role_id").
		Joins("LEFT JOIN nasub_portal_profile AS p ON p.user_id = u.user_id").
		Where("u.user_id IN ? AND (r.role_key = ? OR (r.role_key IN ? AND COALESCE(p.level, 0) != ?))",
			ownerIds, models.RoleKeyPortalSub,
			[]string{models.RoleKeyPortal, models.RoleKeyPortalMaster}, models.LevelSub).
		Pluck("u.user_id", &supplierIds).Error; err != nil {
		e.Log.Errorf("nasub settlement suppliers: %s", err)
		return nil, err
	}
	supplierSet := make(map[int]bool, len(supplierIds))
	for _, id := range supplierIds {
		supplierSet[id] = true
	}
	if len(supplierSet) == 0 {
		return map[int]*settleBillData{}, nil
	}

	// 折扣查表：全部推送规则一把载入，(站点, 分类) → 模型 → 折扣。语义与
	// EffectiveRate 对齐：只有明细里启用的行进表（停用行查不到按面值——
	// 停用即不推送，被查到也按面值兜底）；规则行自身的 Enabled 不参与——
	// 停用只撤「推送」，存量渠道的账照常按折扣走。
	var rules []models.SitePushRule
	if err := e.Orm.WithContext(ctx).Find(&rules).Error; err != nil {
		e.Log.Errorf("nasub settlement rules: %s", err)
		return nil, err
	}
	type rateKey struct {
		site        int64
		channelType string
	}
	rateOf := make(map[rateKey]map[string]float64, len(rules))
	for i := range rules {
		key := rateKey{site: int64(rules[i].SiteId), channelType: rules[i].ChannelType}
		lines := rateOf[key]
		if lines == nil {
			lines = make(map[string]float64)
			rateOf[key] = lines
		}
		for _, line := range parseRuleModels(rules[i].Models) {
			if line.Enabled {
				lines[line.Model] = line.Rate
			}
		}
	}

	// 累计：供应商 → 模型 → (用量, 金额, 行数)。用量按站点换算单位折算
	// （≤0 兜 new-api 默认 500000，与请求日志页同口径）。
	type itemAgg struct {
		usage  float64
		amount float64
	}
	billOf := make(map[int]map[string]*itemAgg)
	logRows := make(map[int]int64)
	ratesOf := make(map[int]map[string]float64)
	for i := range rows {
		r := &rows[i]
		if !supplierSet[r.OwnerUserId] {
			continue
		}
		unit := r.QuotaPerUnit
		if unit <= 0 {
			unit = 500000
		}
		usage := quantize6(float64(r.Quota) / unit)
		// 单价三档：账单快照（已出账单沿用出账时折扣）→ 当前规则 → 面
		// 值 1。用到的键（含面值命中）记进 ratesOf——后来才配的规则不
		// 追溯已出账单。
		key := rateKeyOf(r.SiteId, derefStr(r.ChannelType), r.ModelName)
		rate := 1.0
		if v, ok := overrides[r.OwnerUserId][key]; ok {
			rate = v
		} else if lines := rateOf[rateKey{site: r.SiteId, channelType: derefStr(r.ChannelType)}]; lines != nil {
			if v, ok := lines[r.ModelName]; ok {
				rate = v
			}
		}
		if ratesOf[r.OwnerUserId] == nil {
			ratesOf[r.OwnerUserId] = make(map[string]float64)
		}
		ratesOf[r.OwnerUserId][key] = rate
		modelsOf := billOf[r.OwnerUserId]
		if modelsOf == nil {
			modelsOf = make(map[string]*itemAgg)
			billOf[r.OwnerUserId] = modelsOf
		}
		agg := modelsOf[r.ModelName]
		if agg == nil {
			agg = &itemAgg{}
			modelsOf[r.ModelName] = agg
		}
		agg.usage += usage
		agg.amount += usage * rate
		logRows[r.OwnerUserId] += r.Cnt
	}

	// 收口成账单数据：明细按模型名排序、逐项量化（Σ量化明细 = 账单合计，
	// 重算同数据同结果）。
	out := make(map[int]*settleBillData, len(billOf))
	for supplier, modelsOf := range billOf {
		names := make([]string, 0, len(modelsOf))
		for name := range modelsOf {
			names = append(names, name)
		}
		sort.Strings(names)
		data := &settleBillData{rows: logRows[supplier], rates: ratesOf[supplier]}
		for _, name := range names {
			agg := modelsOf[name]
			usage := quantize6(agg.usage)
			amount := quantize6(agg.amount)
			data.items = append(data.items, models.SettlementBillItem{
				ModelName: name, UsageUsd: usage, AmountUsd: amount,
				Rate: quantize6(rateOfBill(amount, usage)),
			})
			data.usage += usage
			data.amount += amount
		}
		data.usage = quantize6(data.usage)
		data.amount = quantize6(data.amount)
		out[supplier] = data
	}
	return out, nil
}

// writeBill 写一家一天的账（幂等）：与库内现存值完全一致则不写（updated_at
// 不抖）；有出入则事务内重写账单行 + 明细整批替换（明细硬删——它跟着账单
// 成批进退，没有独立生命周期）。聚合时实际用到的折扣表（data.rates，快照
// override 命中或当前规则）冻进账单的 RateSnapshot——下次重算沿用它。返
// 回是否实际落笔。
func (e *Settlements) writeBill(ctx context.Context, supplierId int, billDate string, data *settleBillData, byName string) (bool, error) {
	var old models.SettlementBill
	findErr := e.Orm.WithContext(ctx).
		Where("supplier_user_id = ? AND bill_date = ?", supplierId, billDate).
		First(&old).Error
	if findErr != nil && !errors.Is(findErr, gorm.ErrRecordNotFound) {
		e.Log.Errorf("nasub settlement bill get: %s", findErr)
		return false, findErr
	}
	snap := marshalRates(data.rates)
	if findErr == nil && e.billUnchanged(ctx, &old, data, snap) {
		return false, nil
	}

	wrote := false
	err := e.Orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		wrote = true
		if findErr == nil {
			if err := tx.Model(&models.SettlementBill{}).Where("id = ?", old.Id).
				Updates(map[string]interface{}{
					"usage_usd": data.usage, "amount_usd": data.amount,
					"log_rows": data.rows, "generated_name": byName,
					"rate_snapshot": snap,
				}).Error; err != nil {
				return err
			}
			// 明细整批替换：先硬删后重插（软删会让每次重算都攒一批死行）
			if err := tx.Unscoped().Where("bill_id = ?", old.Id).
				Delete(&models.SettlementBillItem{}).Error; err != nil {
				return err
			}
		} else {
			row := models.SettlementBill{
				SupplierUserId: supplierId, BillDate: billDate,
				UsageUsd: data.usage, AmountUsd: data.amount,
				LogRows: data.rows, GeneratedName: byName,
				RateSnapshot: snap,
			}
			if err := tx.Create(&row).Error; err != nil {
				return err
			}
			old = row
		}
		// 明细整批一次插入（模型多时省成百次单行往返；空切片跳过，不试
		// 探 gorm 对空切片 Create 的方言差异）。
		if len(data.items) > 0 {
			items := make([]models.SettlementBillItem, len(data.items))
			copy(items, data.items)
			for i := range items {
				items[i].BillId = old.Id
			}
			if err := tx.Create(&items).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		e.Log.Errorf("nasub settlement bill write supplier=%d date=%s: %s", supplierId, billDate, err)
		return false, err
	}
	return wrote, nil
}

// billUnchanged 账单与明细是否与聚合结果完全一致（一致即免写）。明细按
// 模型名升序读出，逐项对值；折扣快照一并比对——新键并入必然伴随明细变
// 化，这里兜住「值没变但快照漂了」的边角。
func (e *Settlements) billUnchanged(ctx context.Context, old *models.SettlementBill, data *settleBillData, snap string) bool {
	if old.UsageUsd != data.usage || old.AmountUsd != data.amount || old.LogRows != data.rows {
		return false
	}
	if old.RateSnapshot != snap {
		return false
	}
	if len(data.items) == 0 {
		return true // 用量为零的聚合不出现在 data 里；出现即有明细
	}
	var items []models.SettlementBillItem
	if err := e.Orm.WithContext(ctx).Where("bill_id = ?", old.Id).
		Order("model_name ASC").Find(&items).Error; err != nil || len(items) != len(data.items) {
		return false
	}
	for i := range items {
		if items[i].ModelName != data.items[i].ModelName ||
			items[i].UsageUsd != data.items[i].UsageUsd ||
			items[i].Rate != data.items[i].Rate ||
			items[i].AmountUsd != data.items[i].AmountUsd {
			return false
		}
	}
	return true
}

// rateKeyOf 折扣查表键：site:channelType:model——三类名都不含冒号（站点是
// 数字、分类与模型名是部署侧受控的标识），键可逆解析、可读可对账。
func rateKeyOf(site int64, channelType, model string) string {
	return fmt.Sprintf("%d:%s:%s", site, channelType, model)
}

// marshalRates 折扣表冻进账单（JSON；空表落空串——无折扣命中的账单不背
// 一坨 "{}"）。值经 quantize6，浮点序列化稳定。
func marshalRates(rates map[string]float64) string {
	if len(rates) == 0 {
		return ""
	}
	out := make(map[string]float64, len(rates))
	for k, v := range rates {
		out[k] = quantize6(v)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return "" // map[string]float64 不会失败；兜底不挡写账
	}
	return string(raw)
}

// parseRates 读回折扣快照；空串/坏 JSON 按无快照（重算按当前规则补齐）。
func parseRates(snap string) map[string]float64 {
	if snap == "" {
		return nil
	}
	var out map[string]float64
	if json.Unmarshal([]byte(snap), &out) != nil {
		return nil
	}
	return out
}

// loadRateSnapshots 一天全部已出账单的折扣快照（供应商 → 查表）——重算
// 的单价 override 来源。
func (e *Settlements) loadRateSnapshots(ctx context.Context, billDate string) map[int]map[string]float64 {
	var rows []struct {
		SupplierUserId int
		RateSnapshot   string
	}
	if err := e.Orm.WithContext(ctx).Model(&models.SettlementBill{}).
		Where("bill_date = ?", billDate).
		Select("supplier_user_id, rate_snapshot").
		Scan(&rows).Error; err != nil {
		e.Log.Errorf("nasub settlement snapshots: %s", err)
		return nil // 读不动按无快照重算：值可能漂，下一轮再对（幂等兜底）
	}
	out := make(map[int]map[string]float64, len(rows))
	for i := range rows {
		if rates := parseRates(rows[i].RateSnapshot); rates != nil {
			out[rows[i].SupplierUserId] = rates
		}
	}
	return out
}

// List 全库结算账单（「配置与运维 · 结算记录」页）：服务端分页，供应商
// 关键字对用户名/昵称模糊匹配，start/end 收窄账单日（含端点，空 = 不限）；
// 合计（用量/结算金额）覆盖全部筛选行（非仅本页）。每行带三口径：本次
// （本行）、距上次结算（结算锚点之后的未结合计）、累计总（到本行日为止），
// 以及该供应商当前的结算锚点日——四个聚合列全部查询时实时算（关联子查
// 询，账单重算改写后数字跟着对），不是行内快照。
func (e *Settlements) List(ctx context.Context, req dto.SettlementGetPageReq, out *dto.SettlementPage) error {
	if err := validDateRange(req.Start, req.End); err != nil {
		return err
	}
	// 三段查询各起一条新链（count / 合计 / 分页行）：gorm 链在 finisher 执行
	// 过后续接会踩脏语句，别复用同一条。
	base := func() *gorm.DB {
		q := e.Orm.WithContext(ctx).
			Table("nasub_settlement_bill AS b").
			Joins("JOIN sys_user AS u ON u.user_id = b.supplier_user_id").
			Joins("LEFT JOIN nasub_settlement_mark AS mk ON mk.supplier_user_id = b.supplier_user_id")
		if req.Start != "" {
			q = q.Where("b.bill_date >= ? AND b.bill_date <= ?", req.Start, req.End)
		}
		if kw := strings.TrimSpace(req.Keyword); kw != "" {
			like := "%" + dbx.EscapeLike(kw) + "%"
			q = q.Where("u.username LIKE ? ESCAPE '\\' OR u.nick_name LIKE ? ESCAPE '\\'", like, like)
		}
		return q
	}
	var count int64
	if err := base().Count(&count).Error; err != nil {
		e.Log.Errorf("nasub settlement count: %s", err)
		return err
	}
	// 别名避开 MySQL 保留字（USAGE）——`AS usage` 在 MySQL 8 是语法错误，
	// sqlite 不保留所以测试绿、线上红；alias 与扫描字段用 gorm tag 对齐。
	var sums struct {
		Usage  float64 `gorm:"column:usage_total"`
		Amount float64 `gorm:"column:amount_total"`
	}
	if err := base().Select("COALESCE(SUM(b.usage_usd), 0) AS usage_total, COALESCE(SUM(b.amount_usd), 0) AS amount_total").
		Scan(&sums).Error; err != nil {
		e.Log.Errorf("nasub settlement sums: %s", err)
		return err
	}
	var rows []struct {
		Id             int
		SupplierUserId int
		Username       string
		NickName       string
		BillDate       string
		UsageUsd       float64
		AmountUsd      float64
		LogRows        int64
		GeneratedName  string
		UpdatedAt      time.Time
		SettledThrough *string
		CumulativeUsage  float64
		CumulativeAmount float64
		SinceSettleUsage  float64
		SinceSettleAmount float64
		ReconcileLevel   int
	}
	if err := dbx.PageScope(base().Select(
		"b.id, b.supplier_user_id, u.username, u.nick_name, b.bill_date, "+
			"b.usage_usd, b.amount_usd, b.log_rows, b.generated_name, b.updated_at, "+
			"mk.settled_through AS settled_through, "+
			"(SELECT COALESCE(SUM(x.usage_usd), 0) FROM nasub_settlement_bill x "+
			"WHERE x.supplier_user_id = b.supplier_user_id AND x.bill_date <= b.bill_date) AS cumulative_usage, "+
			"(SELECT COALESCE(SUM(x.amount_usd), 0) FROM nasub_settlement_bill x "+
			"WHERE x.supplier_user_id = b.supplier_user_id AND x.bill_date <= b.bill_date) AS cumulative_amount, "+
			"(SELECT COALESCE(SUM(x.usage_usd), 0) FROM nasub_settlement_bill x "+
			"WHERE x.supplier_user_id = b.supplier_user_id AND x.bill_date > COALESCE(mk.settled_through, '') "+
			"AND x.bill_date <= b.bill_date) AS since_settle_usage, "+
			"(SELECT COALESCE(SUM(x.amount_usd), 0) FROM nasub_settlement_bill x "+
			"WHERE x.supplier_user_id = b.supplier_user_id AND x.bill_date > COALESCE(mk.settled_through, '') "+
			"AND x.bill_date <= b.bill_date) AS since_settle_amount, "+
			"(SELECT MAX(CASE r.status WHEN 'diff' THEN 4 WHEN 'error' THEN 3 WHEN 'deferred' THEN 2 "+
			"WHEN 'ok' THEN 1 ELSE 0 END) FROM nasub_settlement_reconcile r "+
			"WHERE r.bill_date = b.bill_date) AS reconcile_level").
		Order("b.bill_date DESC, b.supplier_user_id ASC"), req.GetPageIndex(), req.GetPageSize()).
		Scan(&rows).Error; err != nil {
		e.Log.Errorf("nasub settlement page: %s", err)
		return err
	}
	list := make([]dto.SettlementRow, 0, len(rows))
	for i := range rows {
		list = append(list, dto.SettlementRow{
			Id: rows[i].Id, SupplierUserId: rows[i].SupplierUserId,
			Username: rows[i].Username, NickName: rows[i].NickName,
			BillDate:      rows[i].BillDate,
			UsageUsd:      rows[i].UsageUsd, AmountUsd: rows[i].AmountUsd,
			LogRows:       rows[i].LogRows, GeneratedName: rows[i].GeneratedName,
			UpdatedAt:     rows[i].UpdatedAt.Unix(),
			SettledThrough: derefStr(rows[i].SettledThrough),
			SinceSettleUsage:  quantize6(rows[i].SinceSettleUsage),
			SinceSettleAmount: quantize6(rows[i].SinceSettleAmount),
			CumulativeUsage:   quantize6(rows[i].CumulativeUsage),
			CumulativeAmount:  quantize6(rows[i].CumulativeAmount),
			ReconcileState:    reconcileStateOf(rows[i].ReconcileLevel),
		})
	}
	*out = dto.SettlementPage{
		List: list, Count: count,
		UsageTotal: quantize6(sums.Usage), AmountTotal: quantize6(sums.Amount),
	}
	return nil
}

// ListForSupplier 一个供应商的账单（供应商管理页行上的「结算」弹窗与工
// 作台「结算记录」页同源）：同一套日期过滤与合计，供应商固定（不存在的
// id 按人话拒绝）。每行带三口径（本次 / 距上次结算 / 累计总，实时聚合），
// 页带结算锚点（mark：上次结算到哪天、结了多少、谁标的——「上次结算消
// 耗多少刀」的答案；无锚点 = 从未结算，距上次结算退化为累计总）。
func (e *Settlements) ListForSupplier(ctx context.Context, supplierId int, req dto.SettlementGetPageReq, out *dto.SettlementPage) error {
	if err := validDateRange(req.Start, req.End); err != nil {
		return err
	}
	var user int64
	if err := e.Orm.WithContext(ctx).Table("sys_user").
		Where("user_id = ?", supplierId).Count(&user).Error; err != nil {
		e.Log.Errorf("nasub settlement supplier: %s", err)
		return err
	}
	if user == 0 {
		return verrf("供应商不存在")
	}
	mark := e.loadMarkView(ctx, supplierId)
	anchor := ""
	if mark != nil {
		anchor = mark.SettledThrough
	}
	// 三段查询各起一条新链（与 List 同因）。分页行查询换 Table 别名形态：
	// 四个聚合列是关联子查询，锚点参数化（空串 = 从未结算，bill_date > ''
	// 命中全部——距上次结算即累计总）。
	base := func() *gorm.DB {
		q := e.Orm.WithContext(ctx).Model(&models.SettlementBill{}).
			Where("supplier_user_id = ?", supplierId)
		if req.Start != "" {
			q = q.Where("bill_date >= ? AND bill_date <= ?", req.Start, req.End)
		}
		return q
	}
	var count int64
	if err := base().Count(&count).Error; err != nil {
		e.Log.Errorf("nasub supplier settlement count: %s", err)
		return err
	}
	var sums struct {
		Usage  float64 `gorm:"column:usage_total"`
		Amount float64 `gorm:"column:amount_total"`
	}
	if err := base().Select("COALESCE(SUM(usage_usd), 0) AS usage_total, COALESCE(SUM(amount_usd), 0) AS amount_total").
		Scan(&sums).Error; err != nil {
		e.Log.Errorf("nasub supplier settlement sums: %s", err)
		return err
	}
	page := e.Orm.WithContext(ctx).Table("nasub_settlement_bill AS b").
		Where("b.supplier_user_id = ?", supplierId)
	if req.Start != "" {
		page = page.Where("b.bill_date >= ? AND b.bill_date <= ?", req.Start, req.End)
	}
	var rows []struct {
		models.SettlementBill
		CumulativeUsage  float64
		CumulativeAmount float64
		SinceSettleUsage float64
		SinceSettleAmount float64
		ReconcileLevel   int
	}
	if err := dbx.PageScope(page.Select(
		"b.*, "+
			"(SELECT COALESCE(SUM(x.usage_usd), 0) FROM nasub_settlement_bill x "+
			"WHERE x.supplier_user_id = b.supplier_user_id AND x.bill_date <= b.bill_date) AS cumulative_usage, "+
			"(SELECT COALESCE(SUM(x.amount_usd), 0) FROM nasub_settlement_bill x "+
			"WHERE x.supplier_user_id = b.supplier_user_id AND x.bill_date <= b.bill_date) AS cumulative_amount, "+
			"(SELECT COALESCE(SUM(x.usage_usd), 0) FROM nasub_settlement_bill x "+
			"WHERE x.supplier_user_id = b.supplier_user_id AND x.bill_date > ? AND x.bill_date <= b.bill_date) AS since_settle_usage, "+
			"(SELECT COALESCE(SUM(x.amount_usd), 0) FROM nasub_settlement_bill x "+
			"WHERE x.supplier_user_id = b.supplier_user_id AND x.bill_date > ? AND x.bill_date <= b.bill_date) AS since_settle_amount, "+
			"(SELECT MAX(CASE r.status WHEN 'diff' THEN 4 WHEN 'error' THEN 3 WHEN 'deferred' THEN 2 "+
			"WHEN 'ok' THEN 1 ELSE 0 END) FROM nasub_settlement_reconcile r "+
			"WHERE r.bill_date = b.bill_date) AS reconcile_level",
		anchor, anchor).
		Order("b.bill_date DESC"), req.GetPageIndex(), req.GetPageSize()).
		Scan(&rows).Error; err != nil {
		e.Log.Errorf("nasub supplier settlement page: %s", err)
		return err
	}
	list := make([]dto.SettlementRow, 0, len(rows))
	for i := range rows {
		list = append(list, dto.SettlementRow{
			Id: rows[i].Id, SupplierUserId: rows[i].SupplierUserId, BillDate: rows[i].BillDate,
			UsageUsd: rows[i].UsageUsd, AmountUsd: rows[i].AmountUsd,
			LogRows: rows[i].LogRows, GeneratedName: rows[i].GeneratedName,
			UpdatedAt:        rows[i].UpdatedAt.Unix(),
			SettledThrough:   anchor,
			SinceSettleUsage:  quantize6(rows[i].SinceSettleUsage),
			SinceSettleAmount: quantize6(rows[i].SinceSettleAmount),
			CumulativeUsage:   quantize6(rows[i].CumulativeUsage),
			CumulativeAmount:  quantize6(rows[i].CumulativeAmount),
			ReconcileState:    reconcileStateOf(rows[i].ReconcileLevel),
		})
	}
	*out = dto.SettlementPage{
		List: list, Count: count, Mark: mark,
		UsageTotal: quantize6(sums.Usage), AmountTotal: quantize6(sums.Amount),
	}
	return nil
}

// loadMarkView 读一个供应商的结算锚点（无锚点 = nil）：「上次结算到哪
// 天、结了多少、谁标的」。区间合计是落锚那刻的快照——历史事实，不随区
// 间内账单后续重算追改。
func (e *Settlements) loadMarkView(ctx context.Context, supplierId int) *dto.SettlementMarkView {
	var view dto.SettlementMarkView
	err := e.Orm.WithContext(ctx).
		Table("nasub_settlement_mark AS m").
		Joins("LEFT JOIN sys_user AS u ON u.user_id = m.marked_by").
		Where("m.supplier_user_id = ?", supplierId).
		Select("m.settled_through, m.settled_usage, m.settled_amount, m.marked_at, COALESCE(u.username, '') AS marked_by_name").
		Scan(&view).Error
	if err != nil {
		e.Log.Errorf("nasub settlement mark: %s", err)
		return nil
	}
	if view.SettledThrough == "" {
		return nil // 没有锚点行：从未结算过
	}
	return &view
}

// MarkSettled 标记结算（管理端动作，审计在路由层）：把供应商的账「结算
// 到 settledThrough（含）」——落锚后「距上次结算」从这天之后起算。区间
// (旧锚点, 新锚点] 的用量/金额合计快照进锚点行。锚点只能前进（倒退/原地
// 重打拒绝——倒退会让已结区间重新变欠账），只能标到已出账的日子（≤ 昨
// 日 UTC），区间内必须真有账单（防手滑标到没账的日子）。
func (e *Settlements) MarkSettled(ctx context.Context, supplierId int, settledThrough string, byId int, out *dto.SettlementMarkView) error {
	var user int64
	if err := e.Orm.WithContext(ctx).Table("sys_user").
		Where("user_id = ?", supplierId).Count(&user).Error; err != nil {
		e.Log.Errorf("nasub settlement mark supplier: %s", err)
		return err
	}
	if user == 0 {
		return verrf("供应商不存在")
	}
	if _, _, err := dayRange(settledThrough); err != nil {
		return err // 账单日期不合法（应为 2006-01-02）
	}
	// 只能结算到已出账的日子：最晚昨天（UTC）。字符串同格式比较即日期序。
	nowT := time.Unix(e.now(), 0).UTC()
	yesterday := time.Date(nowT.Year(), nowT.Month(), nowT.Day(), 0, 0, 0, 0, time.UTC).
		AddDate(0, 0, -1).Format("2006-01-02")
	if settledThrough > yesterday {
		return verrf("只能结算到已出账的日子（最晚 %s）", yesterday)
	}
	var old models.SettlementMark
	findErr := e.Orm.WithContext(ctx).
		Where("supplier_user_id = ?", supplierId).First(&old).Error
	if findErr != nil && !errors.Is(findErr, gorm.ErrRecordNotFound) {
		e.Log.Errorf("nasub settlement mark get: %s", findErr)
		return findErr
	}
	if findErr == nil && settledThrough <= old.SettledThrough {
		return verrf("结算锚点只能前进（当前已结算到 %s）", old.SettledThrough)
	}
	// 区间合计：(旧锚点, 新锚点] 的账单用量与金额。空串起点命中全部。
	var agg struct {
		Rows   int64
		Usage  float64 `gorm:"column:usage_total"`
		Amount float64 `gorm:"column:amount_total"`
	}
	from := ""
	if findErr == nil {
		from = old.SettledThrough
	}
	if err := e.Orm.WithContext(ctx).Model(&models.SettlementBill{}).
		Where("supplier_user_id = ? AND bill_date > ? AND bill_date <= ?", supplierId, from, settledThrough).
		Select("COUNT(*) AS rows, COALESCE(SUM(usage_usd), 0) AS usage_total, COALESCE(SUM(amount_usd), 0) AS amount_total").
		Scan(&agg).Error; err != nil {
		e.Log.Errorf("nasub settlement mark sum: %s", err)
		return err
	}
	if agg.Rows == 0 {
		return verrf("结算区间内没有账单，无可结算（%s 之后还没有出账）", from)
	}
	row := models.SettlementMark{
		SupplierUserId: supplierId, SettledThrough: settledThrough,
		SettledUsage: quantize6(agg.Usage), SettledAmount: quantize6(agg.Amount),
		MarkedBy: byId, MarkedAt: e.now(),
	}
	if err := e.Orm.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "supplier_user_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"settled_through", "settled_usage", "settled_amount", "marked_by", "marked_at"}),
		}).Create(&row).Error; err != nil {
		e.Log.Errorf("nasub settlement mark write: %s", err)
		return err
	}
	*out = *e.loadMarkView(ctx, supplierId)
	return nil
}

// Items 一张账单的逐模型明细（金额降序、模型名次序稳定）。
func (e *Settlements) Items(ctx context.Context, billId int, out *[]dto.SettlementItemView) error {
	var bill models.SettlementBill
	if err := e.Orm.WithContext(ctx).First(&bill, "id = ?", billId).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return verrf("账单不存在或已删除")
		}
		e.Log.Errorf("nasub settlement bill: %s", err)
		return err
	}
	return e.loadItems(ctx, billId, out)
}

// PortalList 工作台「结算记录」：调用者自己的账单（供应商与子代理同一
// 入口，各自一本账；可见面由服务端写死为 caller，不收归属参数）。
func (e *Settlements) PortalList(ctx context.Context, callerId int, req dto.SettlementGetPageReq, out *dto.SettlementPage) error {
	return e.ListForSupplier(ctx, callerId, req, out)
}

// PortalItems 工作台明细：只能看自己的账单——别人的一律按「不存在」回，
// 不泄露账单归属面。
func (e *Settlements) PortalItems(ctx context.Context, callerId, billId int, out *[]dto.SettlementItemView) error {
	var bill models.SettlementBill
	if err := e.Orm.WithContext(ctx).First(&bill, "id = ?", billId).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return verrf("账单不存在或已删除")
		}
		e.Log.Errorf("nasub settlement bill: %s", err)
		return err
	}
	if bill.SupplierUserId != callerId {
		return verrf("账单不存在或已删除")
	}
	return e.loadItems(ctx, billId, out)
}

// loadItems 账单明细读取主体（后台与工作台同款：金额降序、模型名次序稳定）。
func (e *Settlements) loadItems(ctx context.Context, billId int, out *[]dto.SettlementItemView) error {
	var rows []models.SettlementBillItem
	if err := e.Orm.WithContext(ctx).Where("bill_id = ?", billId).
		Order("amount_usd DESC, model_name ASC").Find(&rows).Error; err != nil {
		e.Log.Errorf("nasub settlement items: %s", err)
		return err
	}
	list := make([]dto.SettlementItemView, 0, len(rows))
	for i := range rows {
		list = append(list, dto.SettlementItemView{
			ModelName: rows[i].ModelName, UsageUsd: rows[i].UsageUsd,
			Rate: rows[i].Rate, AmountUsd: rows[i].AmountUsd,
		})
	}
	*out = list
	return nil
}

// validDateRange 校验账单日范围：两端要么都空（不限），要么都合法且起 ≤ 止。
func validDateRange(start, end string) error {
	if start == "" && end == "" {
		return nil
	}
	if start == "" || end == "" {
		return verrf("账单日期范围须两端齐全")
	}
	s, _, serr := dayRange(start)
	er, _, eerr := dayRange(end)
	if serr != nil || eerr != nil {
		return verrf("账单日期不合法（应为 2006-01-02）")
	}
	if s > er {
		return verrf("时间范围不合法")
	}
	return nil
}

// rateOfBill 算加权有效折扣（amount/usage）；用量为零给 0（不该出现，防除零）。
func rateOfBill(amount, usage float64) float64 {
	if usage <= 0 {
		return 0
	}
	return amount / usage
}

// quantize6 资金量化到 6 位小数（重算同数据同结果的数值前提）。
func quantize6(v float64) float64 {
	return math.Round(v*1e6) / 1e6
}

// reconcileStateOf 把对账等级（SQL CASE 聚合的 MAX）翻回状态串：差 > 错 >
// 让路 > 一致；0 = 无读数（未核对）。
func reconcileStateOf(level int) string {
	switch level {
	case 4:
		return models.SettleReconcileDiff
	case 3:
		return models.SettleReconcileError
	case 2:
		return models.SettleReconcileDeferred
	case 1:
		return models.SettleReconcileOK
	}
	return ""
}

func (e *Settlements) now() int64 {
	if e.nowf != nil {
		return e.nowf()
	}
	return time.Now().Unix()
}

// errorf 日志兜底：worker 裸构造的实例可能没接 Log（不走 MakeService）——
// 兜回包级 logger，别让「记日志」自己成为新的崩溃点。
func (e *Settlements) errorf(template string, args ...interface{}) {
	if e.Log != nil {
		e.Log.Errorf(template, args...)
		return
	}
	plog.Errorf(template, args...)
}

// infof 同款兜底的信息级（让路心跳这类「不是错但该被看见」的事）。
func (e *Settlements) infof(template string, args ...interface{}) {
	if e.Log != nil {
		e.Log.Infof(template, args...)
		return
	}
	plog.Infof(template, args...)
}

// warnf 同款兜底的告警级（对账差异——账没坏，但该有人看见）。
func (e *Settlements) warnf(template string, args ...interface{}) {
	if e.Log != nil {
		e.Log.Warnf(template, args...)
		return
	}
	plog.Warnf(template, args...)
}
