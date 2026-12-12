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
	"go-admin/app/nasub/service/audit"
	"go-admin/app/nasub/service/dto"
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/syncinfra"
)

var errSettlementBillFrozen = errors.New("已结算账单已冻结，不能通过重算改写结算事实")

// settlements.go —— 按天按模型的结算出账：worker 每轮把请求日志（有归属
// 的消费日志）按「出账主体 × UTC 自然日 × 模型」聚合，折扣当场按
// 「用户折扣分组（档案绑定、组启用）→ 站点推送规则（行启停不参与）→ 面值
// 1」取值（与推送白名单口径分叉：停用行不推送，但存量模型的账照按折扣
// 走——编辑、启停即时作用于后续结算），金额 = 用量 × 折扣六位小数量化，
// Σ明细 = 账单。账单只承载消耗（用量 + 逐模型折扣，折后金额是汇率折算
// 的美元基数）。
//
// 「结算」是管理端动作（Settle）：勾选若干未结账单、按汇率落一张结算单
// ——母表 nasub_settlement_order（合计/汇率/结算金额/备注/经手人）+ 子表
// nasub_settlement_order_item（逐模型用量/折扣/金额 = 汇率 × 用量 × 折扣），
// 覆盖的账单回填 settlement_id（0 = 未结算，关联本体在账单侧：结算单详情
// 反查它列出「这次结的是哪几天的账」）。母表的汇率与结算金额可后改
// （UpdateOrder：汇率改时子表金额重算）；结算后账单重算不追改结算单——
// 它是落单那刻的财务事实快照。
//
// 出账主体 = 供应商/总供应商（nasub_portal / nasub_portal_master 角色 +
// 档案行，Level != 3）；子供应商（nasub_portal_sub）的消耗沿
// sys_user.create_by 并入创建者的账单（折扣按消耗者自己的折扣分组算价），
// 自己不出账；创建者不可出账（平台号/环/缺档）的遗留子账号保持自账——
// 宁多算不丢账。平台自传号（工作台角色都不挂）的用量不出账。后台「结算
// 记录」页看全库，工作台「结算记录」页（/nasub/portal/settlements）看调
// 用者自己（行上带各自的结算字段，页头带最近一张结算单摘要）。
//
// 出账节律：账单日锚定 UTC，昨天的账在「日终 + SettlementDelaySec」（UTC
// 01:00）后的首轮才首出——给日志同步舰队（180s 轮）留出收尾时宽；每天出账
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
	e.StartContext(context.Background())
}

// StartContext drives settlement rounds until the host is shutting down.
func (e *Settlements) StartContext(ctx context.Context) {
	host, _ := os.Hostname()
	e.lease = syncinfra.NewLease(e.Orm, fmt.Sprintf("%s:%d:%d:settle", host, os.Getpid(), time.Now().UnixNano()), syncinfra.LeaseSlotSettle)
	ticker := time.NewTicker(models.SettlementRoundEverySec * time.Second)
	defer ticker.Stop()
	e.Round(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			e.Round(ctx)
		}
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
	if e.lease != nil {
		var stop context.CancelFunc
		ctx, stop = e.lease.KeepAlive(ctx)
		defer stop()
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
	// 方式2收盘快照先于出账闸门：闸门的「该日收盘读数齐备」判据就是它。
	e.snapshotQuotaSites(ctx, now)
	for i := models.SettlementBackfillDays - 1; i >= 0; i-- {
		// 按日续租：一轮再长也在 TTL 内续着，别让一轮跑过 TTL 被别的实例
		// 截胡成双写者。
		if e.lease != nil && !e.lease.Renew(e.now()) {
			return n
		}
		billDate := latest.AddDate(0, 0, -i).Format("2006-01-02")
		start, end, err := dayRange(billDate)
		if err != nil {
			e.errorf("nasub settlement day range %s: %s", billDate, err)
			continue
		}
		// 出账闸门（按站点结算方式分流）：方式1看日志游标（没收全的日子
		// 整日让路，含重算日——用残缺的日志重算会把写对的账单改小）；方
		// 式2看渠道收盘读数（该日尚无收盘行的站点让路）。让路落痕：滞后
		// 站点各落一行 deferred 读数——「为什么今天没账单」在结算页上看
		// 得见，不只活在日志里。
		logLag, quotaLag, ok := e.laggingSites(ctx, billDate, end)
		if !ok || len(logLag) > 0 || len(quotaLag) > 0 {
			deferred = append(deferred, billDate)
			e.markDeferred(ctx, billDate, logLag, "日志游标未过该日日终或仍有欠账段，整日让路未出账")
			e.markDeferred(ctx, billDate, quotaLag, "渠道收盘读数未齐（每日额度结算：该日尚无收盘行），整日让路未出账")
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
	// 窗外读数清场：对账窗只看最近 RecomputeDays 天，窗外的 ok/diff/error
	// 不再被任何轮触碰，留着就是死掉的误导读数（error 行尤其误导——界面
	// 上「站点问不到」其实只是读数老了）。deferred 例外：补账窗内它仍被每
	// 轮改写（「为什么这天没账」的活落痕），过了补账窗才一起清。
	reFloor := latest.AddDate(0, 0, -(models.SettlementRecomputeDays - 1)).Format("2006-01-02")
	bfFloor := latest.AddDate(0, 0, -(models.SettlementBackfillDays - 1)).Format("2006-01-02")
	// Unscoped 硬删：对账读数表是 (site, bill_date) 唯一键上的替换式 upsert，
	// 软删的读数行不释放键位、upsert 命中 DO UPDATE 也不复活——写入「成
	// 功」而行永不可见（读数静默丢失）。清场即删净。
	if err := e.Orm.WithContext(ctx).Unscoped().
		Where("bill_date < ? OR (bill_date < ? AND status <> ?)",
			bfFloor, reFloor, models.SettleReconcileDeferred).
		Delete(&models.SettlementReconcile{}).Error; err != nil {
		e.errorf("nasub settlement reconcile stale prune: %s", err)
	}
	if len(deferred) > 0 {
		// 让路心跳：缺了这条日志，「某天的账一直没出」就只剩谜面（每轮
		// 一条聚合行，不逐日刷屏）。
		e.infof("nasub settlement deferred %s: request-log sync not caught up to day end", strings.Join(deferred, ","))
	}
	return n
}

// laggingSites 出账闸门的站点清单（让路落痕共用）：按站点结算方式分流。
// 方式1（log，含存量默认）：游标须推过该日日终（cursor_at ≥ end——新数据
// 上界越过日终）且无欠账段（backlog_from = 0）；从没同步过的新站点没有
// 游标行，按 0 读同样拦住；**未勾「日志读取」模块的站点例外**——日志同
// 步被模块门控停了，游标永远不会推进，把它算滞后会让全库的账跟着堵死，
// 它只是不再产生新账（数据源关闸）。方式2（quota_daily）不看游标，看渠
// 道收盘读数：该日尚无收盘行的站点让路。停用站点不在此列——它不再产生
// 同步，账以停用前抄到的为准。ok=false 表示查询出错（按未就绪处理：宁
// 可晚出账，不可缺数据出账；让路落痕那侧对错不敏感）。
func (e *Settlements) laggingSites(ctx context.Context, billDate string, end int64) (logLag, quotaLag []int64, ok bool) {
	var rows []struct {
		Id         int64
		Modules    string
		SettleMode string
		CursorAt   int64
		BacklogFrom int64
		NextPage   int64
	}
	if err := e.Orm.WithContext(ctx).
		Table("nasub_site AS s").
		Joins("LEFT JOIN nasub_key_log_cursor AS c ON c.site_id = s.id").
		Where("(s.id IN (SELECT DISTINCT site_id FROM nasub_supply_key_channel WHERE newapi_channel_id IS NOT NULL AND abandoned = false AND remote_deleted = false AND state_read_status <> ?) OR "+
			"(s.id IN (SELECT DISTINCT site_id FROM nasub_supply_key_channel WHERE newapi_channel_id IS NOT NULL) AND COALESCE(c.stopped_at, 0) = 0))",
			models.StateReadDead).
		Select("s.id AS id, COALESCE(s.modules, '') AS modules, COALESCE(s.settle_mode, '') AS settle_mode, "+
			"COALESCE(c.cursor_at, 0) AS cursor_at, COALESCE(c.backlog_from, 0) AS backlog_from, COALESCE(c.next_page, 0) AS next_page").
		Scan(&rows).Error; err != nil {
		e.errorf("nasub settlement logs ready: %s", err)
		return nil, nil, false
	}
	for i := range rows {
		r := &rows[i]
		if r.SettleMode == models.SettleModeQuotaDaily {
			continue // 方式2走收盘闸门，不参与日志游标判据
		}
		if !models.ParseSiteModules(r.Modules)[models.SiteModuleLogRead] {
			continue // 模块关闸：不再产生新账，不堵全库出账
		}
		if r.CursorAt < end || r.BacklogFrom > 0 || r.NextPage > 0 {
			logLag = append(logLag, r.Id)
		}
	}
	// 方式2收盘闸门：有登记渠道但该日尚无收盘行的站点。
	if err := e.Orm.WithContext(ctx).
		Table("nasub_site AS s").
		Where("COALESCE(s.settle_mode, '') = ?", models.SettleModeQuotaDaily).
		Where("s.id IN (SELECT DISTINCT site_id FROM nasub_supply_key_channel WHERE newapi_channel_id IS NOT NULL)").
		Where("NOT EXISTS (SELECT 1 FROM nasub_site_quota_day q WHERE q.site_id = s.id AND q.day = ?)", billDate).
		Pluck("s.id", &quotaLag).Error; err != nil {
		e.errorf("nasub settlement quota ready: %s", err)
		return nil, nil, false
	}
	return logLag, quotaLag, true
}

// markDeferred 让路落痕：滞后站点各落一行 deferred 读数（checked_at 随轮
// 更新——它同时是「闸门还堵着」的心跳；站点收全后下一轮 reconcile 翻正）。
// 让路是「暂缓」不是「推翻」：上次 ok/diff 的对账读数还有参考价值，照抄
// 进 deferred 行，别抹成 0/0。
func (e *Settlements) markDeferred(ctx context.Context, billDate string, lag []int64, reason string) {
	for _, siteId := range lag {
		local, remote := int64(0), int64(0)
		var prev models.SettlementReconcile
		if err := e.Orm.WithContext(ctx).
			Where("site_id = ? AND bill_date = ?", siteId, billDate).
			First(&prev).Error; err == nil &&
			(prev.Status == models.SettleReconcileOK || prev.Status == models.SettleReconcileDiff) {
			local, remote = prev.LocalQuota, prev.RemoteQuota
		}
		e.upsertReconcile(ctx, siteId, billDate, models.SettleReconcileDeferred,
			reason, local, remote)
	}
}

// reconcileDay 一天的对账读数：对每个「启用且有建成渠道」的站点，本地
// 该日合计 vs 站点 /api/log/stat 合计。节流：ok/diff 六小时内不重查；
// error/deferred 每轮都试（翻正要快）。方式2站点跳过（它不按日志出账，
// 日志合计与账单没有可比性）；未勾「用量统计」模块的站点跳过（stat 接
// 口不在启用范围）。
func (e *Settlements) reconcileDay(ctx context.Context, billDate string, start, end int64) {
	var sites []models.Site
	if err := e.Orm.WithContext(ctx).
		Where("id IN (SELECT DISTINCT site_id FROM nasub_supply_key_channel WHERE newapi_channel_id IS NOT NULL AND abandoned = false AND remote_deleted = false AND state_read_status <> ?)", models.StateReadDead).
		Order("id ASC").Find(&sites).Error; err != nil {
		e.errorf("nasub settlement reconcile sites: %s", err)
		return
	}
	for i := range sites {
		if sites[i].SettleMode == models.SettleModeQuotaDaily {
			continue // 方式2不按日志出账：日志合计与账单口径不可比
		}
		if !models.ParseSiteModules(sites[i].Modules)[models.SiteModuleBoard] {
			continue // 统计模块未启用：stat 接口不调
		}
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

// settleStatGateWait 是对账 stat 在守门上的等待上限：与同步舰队同相位起跑
// 的每个对账拍必然先撞一次 1s 最小间隔（两 ticker 同毫秒启动、600 整除
// 60），阻塞 3s 足够跨过间隔空隙；熔断真打开时等满即按限流口径回——错误
// 落痕文案与既有口径一致。
const settleStatGateWait = 3 * time.Second

// statQuotaViaSite 真实实现：走站点客户端的 /api/log/stat（type=2 由客户
// 端钉死），过守门（限流/熔断与日志同步共用计数；等待见 AllowLogSiteWait
// ——非阻塞 allow 在同秒相位下永远输给同步轮，对账会活锁成常态 error）
// 与主密钥配置；出口代理与同步舰队同口径——代理配置坏按「问不到」落
// error，不静默直连（仅代理可达的站点对账才能翻正，绕代理直连也违背
// 「宁可不抄也不绕代理」的既有纪律）。
func (e *Settlements) statQuotaViaSite(ctx context.Context, site *models.Site, channelID int, start, end int64) (int64, error) {
	if !AllowLogSiteWait(site.Id, settleStatGateWait) {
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
	if err := client.SetProxy(site.Proxy); err != nil {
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
	snaps, err := e.loadRateSnapshots(ctx, billDate)
	if err != nil {
		return 0 // 快照读失败时停在这里，不能按当前折扣重算
	}
	// 两条计算路径合流：方式1（日志明细）+ 方式2（收盘差值）落到同一批
	// 账单（同主体同日合并明细）。方式2的收盘窗口以该日日终为界（start
	// 即昨日日终，0 开盘判定用）。
	data, mergedSubs, err := e.computeDay(ctx, start, end, snaps)
	if err != nil {
		return 0 // computeDay 已记日志
	}
	qdata, qsubs, err := e.computeQuotaDeltaDay(ctx, billDate, start, snaps)
	if err != nil {
		return 0 // computeQuotaDeltaDay 已记日志
	}
	mergedSubs = append(mergedSubs, qsubs...)
	data = mergeSettleData(data, qdata)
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
			if errors.Is(err, errSettlementBillFrozen) {
				continue // 已结算账单是财务事实；迟到日志留给显式调整流程
			}
			continue // writeBill 已记日志
		}
		if ok {
			written++
		}
	}
	// 归并清场（仅重算日）：子供应商的旧账（「子账号各自出账」旧口径的
	// 遗物）不再有任何数据来源——重算日留着就是永久的幽灵账。只删未结
	// 的（已结是财务事实，与结算单关联，不动）。
	if recompute {
		e.pruneSubBills(ctx, billDate, mergedSubs)
	}
	return written
}

// pruneSubBills 删掉被归并子账号在某账单日的未结账单（旧口径遗物：消耗
// 已并进创建者的账单，这些行成了幽灵账，会出现在清单与合计里误导人）。
// 已结的不动——那是结算时的快照事实。
func (e *Settlements) pruneSubBills(ctx context.Context, billDate string, mergedSubs []int) {
	if len(mergedSubs) == 0 {
		return
	}
	var staleIds []int
	if err := e.Orm.WithContext(ctx).Model(&models.SettlementBill{}).
		Where("bill_date = ? AND supplier_user_id IN ? AND (settlement_id = 0 OR settlement_id IS NULL)",
			billDate, mergedSubs).
		Pluck("id", &staleIds).Error; err != nil {
		e.errorf("nasub settlement sub bill prune: %s", err)
		return
	}
	if len(staleIds) == 0 {
		return
	}
	deletedCount := 0
	if err := e.Orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Recheck and lock only still-unsettled bills in the deleting transaction.
		// A stale ID selected above may have been settled meanwhile; deleting it
		// would orphan the order's bill association.
		var deletable []int
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Model(&models.SettlementBill{}).
			Where("id IN ? AND (settlement_id = 0 OR settlement_id IS NULL)", staleIds).
			Pluck("id", &deletable).Error; err != nil {
			return err
		}
		if len(deletable) == 0 {
			return nil
		}
		if err := tx.Unscoped().Where("bill_id IN ?", deletable).Delete(&models.SettlementBillItem{}).Error; err != nil {
			return err
		}
		// 账单硬删（与明细同口径）：软删的幽灵行会占着 (供应商, 账单日) 的
		// 唯一索引位——归并链中途恢复时缺单补账撞键出不了账；全库清单与合
		// 计的 Table() 裸查询不走软删过滤，幽灵行照常进合计（多算）。行本就
		// 是旧口径遗物、从未是财务事实，硬删干净。
		res := tx.Unscoped().Where("id IN ? AND (settlement_id = 0 OR settlement_id IS NULL)", deletable).
			Delete(&models.SettlementBill{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != int64(len(deletable)) {
			return errors.New("some stale bills became settled during pruning")
		}
		deletedCount = len(deletable)
		return nil
	}); err != nil {
		e.errorf("nasub settlement sub bill prune delete: %s", err)
		return
	}
	e.infof("nasub settlement sub bills pruned %s: %d unsettled bills of merged subs",
		billDate, deletedCount)
}

// RunDaily 全量重算某一天的账单（测试与运维兜底入口，幂等）：对该日有
// 用量的每个供应商写账（值不变不写），byName 记进账单的生成来源。两条
// 计算路径都跑（方式1日志明细 + 方式2收盘差值，方式2用库内已有收盘读
// 数——本函数不现场问站点）。不经 Round 的延迟与出账闸门——运维显式
// 点名要的就是当下这份账；修完同步再跑一次即按新数据重写。reprice =
// false（默认）沿用各账单出账时的折扣快照——数据修复口径，迟到日志只
// 增金额不改单价；reprice = true 按当前折扣链（分组 > 规则 > 面值）重算
// 单价并刷新快照——纠正折扣配错的显式动作。
func (e *Settlements) RunDaily(ctx context.Context, billDate, byName string, reprice bool) (int, error) {
	start, end, err := dayRange(billDate)
	if err != nil {
		return 0, err
	}
	var snaps map[int]map[string]float64
	if !reprice {
		snaps, err = e.loadRateSnapshots(ctx, billDate)
		if err != nil {
			return 0, err
		}
	}
	data, mergedSubs, err := e.computeDay(ctx, start, end, snaps)
	if err != nil {
		return 0, err
	}
	qdata, qsubs, err := e.computeQuotaDeltaDay(ctx, billDate, start, snaps)
	if err != nil {
		return 0, err
	}
	mergedSubs = append(mergedSubs, qsubs...)
	data = mergeSettleData(data, qdata)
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
	// 归并清场：被归并子账号的未结旧账（「子账号各自出账」旧口径遗物）随
	// 本次重算清掉——它们已无数据来源，留着就是清单与合计里的幽灵账。
	e.pruneSubBills(ctx, billDate, mergedSubs)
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
// （nasub_portal / nasub_portal_master 角色 + 档案行，Level 3 除外；或
// nasub_portal_sub 角色的子代理）；折扣一把载入全部推送规则建查表。
// overrides 是已出账单的折扣快照（供应商 → 查表）：命中键按快照单价
// （折扣编辑不追溯），快照没有的键按当前规则——每个实际用到的键（含面
// 值命中）记进该供应商结果的 rates，写账时冻进账单。返回 供应商 → 聚
// 合结果（金额与明细已量化）。
// 返回：出账主体 → 聚合数据；被归并的子账号清单（旧口径的账单持有者，
// 重算日据此清幽灵账，见 pruneSubBills）。
func (e *Settlements) computeDay(ctx context.Context, start, end int64, overrides map[int]map[string]float64) (map[int]*settleBillData, []int, error) {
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
		Where("l.ingested_at >= ? AND l.ingested_at < ?", start, end).
		Group("l.owner_user_id, l.site_id, k.channel_type, l.model_name, s.quota_per_unit").
		Scan(&rows).Error; err != nil {
		e.Log.Errorf("nasub settlement aggregate: %s", err)
		return nil, nil, err
	}
	if len(rows) == 0 {
		return map[int]*settleBillData{}, nil, nil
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
	// 出账主体归并、供应商集合与折扣链装载收口到共享装载器：方式2（收盘
	// 差值）路径逐字复用同一套口径。
	pc, err := e.loadSettleContext(ctx, ownerIds)
	if err != nil {
		return nil, nil, err
	}

	// 累计：供应商 → 模型 → (用量, 金额, 行数)。用量按站点换算单位折算
	// （≤0 兜 new-api 默认 500000，与请求日志页同口径）。
	billOf := make(map[int]map[string]*settleItemAgg)
	logRows := make(map[int]int64)
	ratesOf := make(map[int]map[string]float64)
	for i := range rows {
		r := &rows[i]
		// 出账主体归并：子账号的消耗记到创建者名下（折扣仍按消耗者自己的
		// 分组取价——见 loadSettleContext 的 profGroups）。
		owner := pc.billOwnerOf[r.OwnerUserId]
		if !pc.supplierSet[owner] {
			continue
		}
		unit := r.QuotaPerUnit
		if unit <= 0 {
			unit = 500000
		}
		usage := quantize6(float64(r.Quota) / unit)
		// 单价四档：账单快照（已出账单沿用出账时折扣）→ 用户折扣分组（按
		// 消耗发生者的档案绑定取价，组启用才参与，组内查不到落下一级）→
		// 推送规则（行启停不参与）→ 面值 1。用到的键（含面值命中）记进
		// ratesOf——后来才配的折扣不追溯已出账单。
		key := rateKeyOf(r.SiteId, derefStr(r.ChannelType), r.ModelName)
		if owner != r.OwnerUserId {
			key = fmt.Sprintf("u%d:%s", r.OwnerUserId, key)
			// A legacy merged snapshot cannot tell whose price survived the
			// overwrite. Preserve the existing bill until explicitly repriced.
			if _, exists := overrides[owner][key]; !exists && overrides[owner] != nil && overrides[owner][rateSnapshotVersionKey] < 2 {
				if _, ambiguous := overrides[owner][rateKeyOf(r.SiteId, derefStr(r.ChannelType), r.ModelName)]; ambiguous {
					err := fmt.Errorf("legacy merged rate snapshot for supplier %d lacks source account %d; explicit repricing is required", owner, r.OwnerUserId)
					e.errorf("nasub settlement snapshot: %s", err)
					return nil, nil, err
				}
			}
		}
		rate := pc.resolveRateOf(overrides, owner, r.OwnerUserId, r.SiteId, derefStr(r.ChannelType), r.ModelName)
		if ratesOf[owner] == nil {
			ratesOf[owner] = make(map[string]float64)
		}
		ratesOf[owner][rateSnapshotVersionKey] = 2
		ratesOf[owner][key] = rate
		modelsOf := billOf[owner]
		if modelsOf == nil {
			modelsOf = make(map[string]*settleItemAgg)
			billOf[owner] = modelsOf
		}
		agg := modelsOf[r.ModelName]
		if agg == nil {
			agg = &settleItemAgg{}
			modelsOf[r.ModelName] = agg
		}
		agg.usage += usage
		// 金额按组量化（与用量同法）：浮点积先落六位再累加，累加序（SQL
		// GROUP BY 的行序无保证）不再影响终值——重算同数据同结果的数值前
		// 提对金额也成立，billUnchanged 的精确等值比较才有根基。
		agg.amount += quantize6(usage * rate)
		logRows[owner] += r.Cnt
	}
	return finalizeSettleBill(billOf, logRows, ratesOf), pc.mergedSubs, nil
}

// ruleRateKey 是推送规则折扣查表的键（站点 × 渠道分类）。
type ruleRateKey struct {
	site        int64
	channelType string
}

// settleContext 是一次出账聚合共用的主体与价格装载：出账主体归并链（子
// 账号 → 创建者）、可出账供应商集合、折扣分组与推送规则查表。两条计算
// 路径（方式1日志明细 computeDay / 方式2收盘差值 computeQuotaDeltaDay）
// 共用同一份装载——口径一处收口，改任何一档两边同时生效。
type settleContext struct {
	billOwnerOf  map[int]int  // 原始消耗者 → 出账主体（归并后）
	supplierSet  map[int]bool // 可出账主体集合（归并后的最终持账人）
	profGroups   map[int]int  // 原始消耗者 → 折扣分组（0 = 未绑定；折扣按消耗者自己的组取价）
	mergedSubs   []int        // 被归并的子账号（重算日清幽灵账用，见 pruneSubBills）
	groupEnabled map[int]bool
	// groupRate: 折扣分组 → 渠道类型 → 模型 → 折扣（第一优先级）
	groupRate map[int]map[string]map[string]float64
	// rateOf: (站点, 渠道分类) → 模型 → 折扣（第二优先级；键集兼作方式2
	// 的候选模型清单来源）
	rateOf map[ruleRateKey]map[string]float64
}

// loadSettleContext 装载出账主体与折扣链（两条计算路径共用）。ownerIds
// 是本轮参与聚合的**原始消耗者**集合（方式1 = 日志提交者；方式2 = 渠道
// 成员密钥的提交者）。
func (e *Settlements) loadSettleContext(ctx context.Context, ownerIds []int) (*settleContext, error) {
	pc := &settleContext{
		billOwnerOf:  make(map[int]int, len(ownerIds)),
		supplierSet:  make(map[int]bool, len(ownerIds)),
		profGroups:   make(map[int]int, len(ownerIds)),
		mergedSubs:   make([]int, 0, 2),
		groupEnabled: make(map[int]bool),
		groupRate:    make(map[int]map[string]map[string]float64),
		rateOf:       make(map[ruleRateKey]map[string]float64),
	}
	// 出账主体归并：子供应商（portal_sub / LevelSub）的消耗不单独出账——
	// 沿 sys_user.create_by 链并入创建者名下（两跳装载，环/缺档护栏）。
	// 创建者不可出账（平台号/无工作台角色）时保持子账号自账——宁多算不丢
	// 账；折扣仍按消耗发生者自己的档案分组算价，再并进创建者的账单。
	profLevels := make(map[int]int, len(ownerIds))
	var profs []struct {
		UserId          int
		Level           int
		DiscountGroupId int
	}
	if err := e.Orm.WithContext(ctx).Table("nasub_portal_profile").
		Where("user_id IN ?", ownerIds).
		Select("user_id, level, discount_group_id").Scan(&profs).Error; err != nil {
		e.Log.Errorf("nasub settlement profile groups: %s", err)
		return nil, err
	}
	for i := range profs {
		profLevels[profs[i].UserId] = profs[i].Level
		pc.profGroups[profs[i].UserId] = profs[i].DiscountGroupId
	}
	createBy := make(map[int]int, len(ownerIds))
	roles := make(map[int]string, len(ownerIds))
	metas := append([]int(nil), ownerIds...)
	// 口径注（全量审计 2026-12-11）：这里与下面的出账主体判定**有意**不过
	// 滤 sys_user/sys_role 的软删（裸 JOIN 本来也不走 gorm 过滤）——软删账
	// 号的历史用量照常出账，账是事实、宁多算不丢账。三面口径：出账面不
	// 过滤（这里）；结算面拒软删（Settle 的存在性检查带 deleted_at=0）；
	// 清单面走 Model() 自动过滤。改任何一面先读这条再动。
	for hop := 0; hop < 2 && len(metas) > 0; hop++ { // 两跳装载：真实子链只有一层
		var us []struct {
			UserId   int
			CreateBy int
			RoleKey  string
		}
		if err := e.Orm.WithContext(ctx).
			Table("sys_user AS u").
			Joins("JOIN sys_role AS r ON r.role_id = u.role_id").
			Where("u.user_id IN ?", metas).
			Select("u.user_id AS user_id, u.create_by AS create_by, r.role_key AS role_key").
			Scan(&us).Error; err != nil {
			e.Log.Errorf("nasub settlement user meta: %s", err)
			return nil, err
		}
		next := make([]int, 0, len(us))
		for _, u := range us {
			createBy[u.UserId] = u.CreateBy
			roles[u.UserId] = u.RoleKey
			if u.CreateBy > 0 {
				if _, ok := createBy[u.CreateBy]; !ok {
					next = append(next, u.CreateBy)
				}
			}
		}
		metas = next
	}
	// 归并链中间档的 level 补装：billable 的判定要读创建者的档案层级——中
	// 间档自己没有日志时不在 ownerIds 里，缺装载会把 LevelSub 误判成可出
	// 账主体；归并把账挂上去又被 supplierSet 过滤掉，就是静默丢账（宁多
	// 算不丢账的护栏补在这里）。折扣分组仍只按消耗者装载，链上补的只有
	// level。
	chainIds := make([]int, 0, len(roles))
	for id := range roles {
		if _, ok := profLevels[id]; !ok {
			chainIds = append(chainIds, id)
		}
	}
	if len(chainIds) > 0 {
		var chainProfs []struct {
			UserId int
			Level  int
		}
		if err := e.Orm.WithContext(ctx).Table("nasub_portal_profile").
			Where("user_id IN ?", chainIds).
			Select("user_id, level").Scan(&chainProfs).Error; err != nil {
			e.Log.Errorf("nasub settlement chain profiles: %s", err)
			return nil, err
		}
		for i := range chainProfs {
			profLevels[chainProfs[i].UserId] = chainProfs[i].Level
		}
	}
	billable := func(id int) bool {
		return (roles[id] == models.RoleKeyPortal || roles[id] == models.RoleKeyPortalMaster) &&
			profLevels[id] != models.LevelSub
	}
	billOwnerIds := make([]int, 0, len(ownerIds))
	boSeen := make(map[int]bool, len(ownerIds))
	for _, o := range ownerIds {
		cur := o
		visited := map[int]bool{cur: true}
		for profLevels[cur] == models.LevelSub {
			cb := createBy[cur]
			if cb == 0 || visited[cb] || !billable(cb) {
				break // 无创建者/环/创建者不可出账：保持子账号自账（宁多算不丢账）
			}
			visited[cb] = true
			cur = cb
		}
		pc.billOwnerOf[o] = cur
		if cur != o {
			pc.mergedSubs = append(pc.mergedSubs, o)
		}
		if !boSeen[cur] {
			boSeen[cur] = true
			billOwnerIds = append(billOwnerIds, cur)
		}
	}

	// 出账主体判定（归并后的最终持账人）：供应商/总供应商（层级 ≠ 子），
	// 以及「无创建者的遗留子账号」（自账兜底，宁多算不丢账）。
	var supplierIds []int
	if err := e.Orm.WithContext(ctx).
		Table("sys_user AS u").
		Joins("JOIN sys_role AS r ON r.role_id = u.role_id").
		Joins("LEFT JOIN nasub_portal_profile AS p ON p.user_id = u.user_id").
		Where("u.user_id IN ?", billOwnerIds).
		Where("(r.role_key IN ? AND COALESCE(p.level, 0) <> ?) OR r.role_key = ?",
			[]string{models.RoleKeyPortal, models.RoleKeyPortalMaster}, models.LevelSub, models.RoleKeyPortalSub).
		Pluck("u.user_id", &supplierIds).Error; err != nil {
		e.Log.Errorf("nasub settlement suppliers: %s", err)
		return nil, err
	}
	for _, id := range supplierIds {
		pc.supplierSet[id] = true
	}

	// 折扣分组：按**消耗发生者**（归并前的原始用户）档案绑定的组取价——
	// 子账号的消耗用自己的组算价，再并进创建者的账单（DiscountGroupId，
	// 0 = 未绑定）。结算折扣的第一优先级，「启用的折扣」= 组的选用开关
	// （Enabled）打开才参与；组内按 (渠道类型, 模型) 直查，Rate 0（免结
	// 算）是合法值。一把载入。
	gids := make([]int, 0, len(ownerIds))
	gidSeen := make(map[int]bool, len(ownerIds))
	for _, o := range ownerIds {
		if g := pc.profGroups[o]; g > 0 && !gidSeen[g] {
			gidSeen[g] = true
			gids = append(gids, g)
		}
	}
	if len(gids) > 0 {
		var grows []models.DiscountGroup
		if err := e.Orm.WithContext(ctx).Where("id IN ?", gids).Find(&grows).Error; err != nil {
			e.Log.Errorf("nasub settlement discount groups: %s", err)
			return nil, err
		}
		enabledGids := make([]int, 0, len(grows))
		for i := range grows {
			if grows[i].Enabled {
				pc.groupEnabled[grows[i].Id] = true
				enabledGids = append(enabledGids, grows[i].Id)
			}
		}
		if len(enabledGids) > 0 {
			var items []models.DiscountGroupItem
			if err := e.Orm.WithContext(ctx).Where("group_id IN ?", enabledGids).Find(&items).Error; err != nil {
				e.Log.Errorf("nasub settlement discount group items: %s", err)
				return nil, err
			}
			for i := range items {
				byType := pc.groupRate[items[i].GroupId]
				if byType == nil {
					byType = make(map[string]map[string]float64)
					pc.groupRate[items[i].GroupId] = byType
				}
				byModel := byType[items[i].ChannelType]
				if byModel == nil {
					byModel = make(map[string]float64)
					byType[items[i].ChannelType] = byModel
				}
				byModel[items[i].Name] = items[i].Rate
			}
		}
	}

	// 推送规则折扣：全部推送规则一把载入，(站点, 分类) → 模型 → 折扣——
	// 结算折扣的第二优先级。行的启停不参与：停用只撤「推送」（可推模型
	// 白名单口径），存量模型的账照常按折扣走——结算与推送白名单自此分叉，
	// 展示侧的 EffectiveRate 仍是推送口径。
	var rules []models.SitePushRule
	if err := e.Orm.WithContext(ctx).Find(&rules).Error; err != nil {
		e.Log.Errorf("nasub settlement rules: %s", err)
		return nil, err
	}
	for i := range rules {
		key := ruleRateKey{site: int64(rules[i].SiteId), channelType: rules[i].ChannelType}
		lines := pc.rateOf[key]
		if lines == nil {
			lines = make(map[string]float64)
			pc.rateOf[key] = lines
		}
		for _, line := range parseRuleModels(rules[i].Models) {
			lines[line.Model] = line.Rate
		}
	}
	return pc, nil
}

// resolveRateOf 是四档折扣链的单价解析（两路径共用）：账单快照 override
// （已出账单沿用出账时折扣）→ 用户折扣分组（消耗发生者的档案绑定，组启
// 用才参与）→ 推送规则 → 面值 1。
func (pc *settleContext) resolveRateOf(overrides map[int]map[string]float64, billOwner, rawOwner int, siteId int64, channelType, modelName string) float64 {
	key := rateKeyOf(siteId, channelType, modelName)
	if rawOwner != billOwner {
		key = fmt.Sprintf("u%d:%s", rawOwner, key)
	}
	if v, ok := overrides[billOwner][key]; ok {
		return v
	}
	if g := pc.profGroups[rawOwner]; g > 0 && pc.groupEnabled[g] {
		if v, ok := pc.groupRate[g][channelType][modelName]; ok {
			return v
		}
	}
	if lines := pc.rateOf[ruleRateKey{site: siteId, channelType: channelType}]; lines != nil {
		if v, ok := lines[modelName]; ok {
			return v
		}
	}
	return 1.0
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
	if findErr == nil && old.SettlementId != 0 {
		return false, errSettlementBillFrozen
	}
	snap := marshalRates(data.rates)
	if findErr == nil && e.billUnchanged(ctx, &old, data, snap) {
		return false, nil
	}

	wrote := false
	err := e.Orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if findErr == nil {
			// Settlement and recomputation serialize on the same bill row. If
			// settlement won the race, preserve both the bill and its items as
			// the immutable facts referenced by the order.
			var current models.SettlementBill
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
				First(&current, "id = ?", old.Id).Error; err != nil {
				return err
			}
			if current.SettlementId != 0 {
				return errSettlementBillFrozen
			}
			if err := e.lockSettlementLease(tx); err != nil {
				return err
			}
			wrote = true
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
			if err := e.lockSettlementLease(tx); err != nil {
				return err
			}
			wrote = true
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

// lockSettlementLease fences a long computation that outlived its worker lease.
// Locking the lease row serializes a commit with a new holder taking over; tests
// and explicit RunDaily calls have no worker lease and remain independent.
func (e *Settlements) lockSettlementLease(tx *gorm.DB) error {
	if e.lease == nil {
		return nil
	}
	var row syncinfra.WorkerLease
	return tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ? AND holder = ? AND held_until >= ?", e.lease.Slot(), e.lease.Holder(), e.now()).
		Take(&row).Error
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

const rateSnapshotVersionKey = "$version"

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
func parseRateSnapshot(snap string) (map[string]float64, error) {
	if snap == "" {
		return map[string]float64{}, nil
	}
	var out map[string]float64
	if err := json.Unmarshal([]byte(snap), &out); err != nil {
		return nil, fmt.Errorf("invalid rate snapshot: %w", err)
	}
	if out == nil {
		return nil, errors.New("invalid rate snapshot: expected an object")
	}
	return out, nil
}

// parseRates is the best-effort display/test parser. Recompute paths use
// parseRateSnapshot and fail closed on malformed persisted snapshots.
func parseRates(snap string) map[string]float64 {
	rates, err := parseRateSnapshot(snap)
	if err != nil || len(rates) == 0 {
		return nil
	}
	delete(rates, rateSnapshotVersionKey) // Metadata is not a displayable price.
	return rates
}

// loadRateSnapshots 一天全部已出账单的折扣快照（供应商 → 查表）——重算
// 的单价 override 来源。
func (e *Settlements) loadRateSnapshots(ctx context.Context, billDate string) (map[int]map[string]float64, error) {
	var rows []struct {
		SupplierUserId int
		RateSnapshot   string
	}
	if err := e.Orm.WithContext(ctx).Model(&models.SettlementBill{}).
		Where("bill_date = ?", billDate).
		Select("supplier_user_id, rate_snapshot").
		Scan(&rows).Error; err != nil {
		e.Log.Errorf("nasub settlement snapshots: %s", err)
		return nil, err // fail closed: never replace a frozen rate with current config
	}
	out := make(map[int]map[string]float64, len(rows))
	for i := range rows {
		rates, err := parseRateSnapshot(rows[i].RateSnapshot)
		if err != nil {
			e.Log.Errorf("nasub settlement snapshot supplier=%d date=%s: %s", rows[i].SupplierUserId, billDate, err)
			return nil, err
		}
		out[rows[i].SupplierUserId] = rates
	}
	return out, nil
}

// List 全库结算账单（「配置与运维 · 结算记录」页）：服务端分页，供应商
// 关键字对用户名/昵称模糊匹配，start/end 收窄账单日（含端点，空 = 不限），
// settled 收窄结算状态（nil = 不限）；合计（用量/折后基数）覆盖全部筛选行
// （非仅本页）。每行带消耗口径（用量/折后基数）与结算关联：已结行带该次
// 结算单的金额/汇率/备注/时间（LEFT JOIN 结算单，settlement_id = 0 即未结）。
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
			Joins("LEFT JOIN nasub_settlement_order AS o ON o.id = b.settlement_id")
		// Table() 裸查询不走 gorm 的软删过滤——幽灵行不得进清单与合计
		// （pruneSubBills 已改硬删，这里兜存量与将来）。
		q = q.Where("b.deleted_at = 0")
		if req.Start != "" {
			q = q.Where("b.bill_date >= ? AND b.bill_date <= ?", req.Start, req.End)
		}
		if kw := strings.TrimSpace(req.Keyword); kw != "" {
			like := "%" + dbx.EscapeLike(kw) + "%"
			q = q.Where("u.username LIKE ?"+dbx.LikeEscape(e.Orm)+
				" OR u.nick_name LIKE ?"+dbx.LikeEscape(e.Orm), like, like)
		}
		// 结算状态：账单挂没挂结算单（settlement_id = 0 即未结）
		if req.Settled != nil {
			if *req.Settled {
				q = q.Where("b.settlement_id > 0")
			} else {
				q = q.Where("b.settlement_id = 0")
			}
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
	var rows []settleRowScan
	if err := dbx.PageScope(base().Select(
		"b.id, b.supplier_user_id, u.username, u.nick_name, b.bill_date, "+
			"b.usage_usd, b.amount_usd, b.settlement_id, b.updated_at, "+
			"o.amount AS order_amount, o.exchange_rate AS order_rate, "+
			"o.remark AS order_remark, o.created_at AS order_created_at").
		Order("b.bill_date DESC, b.supplier_user_id ASC"), req.GetPageIndex(), req.GetPageSize()).
		Scan(&rows).Error; err != nil {
		e.Log.Errorf("nasub settlement page: %s", err)
		return err
	}
	list := make([]dto.SettlementRow, 0, len(rows))
	for i := range rows {
		list = append(list, settleRowOf(&rows[i]))
	}
	*out = dto.SettlementPage{
		List: list, Count: count,
		UsageTotal: quantize6(sums.Usage), AmountTotal: quantize6(sums.Amount),
	}
	return nil
}

// settleRowScan 账单行的扫描载体（全库面与单供应商面共用；单供应商面
// username/nickName 不查、留空）。
type settleRowScan struct {
	Id             int
	SupplierUserId int
	Username       string
	NickName       string
	BillDate       string
	UsageUsd       float64
	AmountUsd      float64
	SettlementId   int
	UpdatedAt      time.Time
	OrderAmount    *float64
	OrderRate      *float64
	OrderRemark    *string
	OrderCreatedAt *int64
}

// settleRowOf 把一行扫描结果折成 DTO：已结行带上结算单口径（金额/汇率/
// 备注/时间）。
func settleRowOf(r *settleRowScan) dto.SettlementRow {
	row := dto.SettlementRow{
		Id: r.Id, SupplierUserId: r.SupplierUserId,
		Username: r.Username, NickName: r.NickName,
		BillDate: r.BillDate,
		UsageUsd: r.UsageUsd, AmountUsd: r.AmountUsd,
		SettlementId: r.SettlementId,
		UpdatedAt:    r.UpdatedAt.Unix(),
	}
	if r.SettlementId != 0 {
		row.Settled = true
		row.SettlementAmount = derefF64(r.OrderAmount)
		row.ExchangeRate = derefF64(r.OrderRate)
		row.Remark = derefStr(r.OrderRemark)
		row.SettledAt = derefI64(r.OrderCreatedAt)
	}
	return row
}

// familyScope 一个出账主体的家族用户集（自己 + 名下创建的子供应商）：后
// 台的结算面按家族出账单与结算单——子供应商各有自己的账本，行上带归属，
// 结算时按归属各自落单。非供应商（子代理/无档案）家族只有自己。
// Pluck 失败降级为「只有自己」但必须记日志（与 keys.ownerScope 同一理
// 由）：DB 抖动期间家族账单会从结算面静默消失，运营以为丢数据——留痕
// 让人分得清「没出过账」与「查不到」。
func (e *Settlements) familyScope(ctx context.Context, supplierId int) []int {
	ids := []int{supplierId}
	var level int
	if err := e.Orm.WithContext(ctx).Model(&models.PortalProfile{}).
		Where("user_id = ?", supplierId).Pluck("level", &level).Error; err != nil {
		e.errorf("nasub settlement family scope level of %d: %s", supplierId, err)
		return ids
	} else if level != models.LevelSupplier {
		return ids
	}
	var childIds []int
	if err := e.Orm.WithContext(ctx).Table("sys_user").
		Where("create_by = ? AND deleted_at = 0", supplierId).
		Pluck("user_id", &childIds).Error; err != nil {
		e.errorf("nasub settlement family scope children of %d: %s", supplierId, err)
		return ids
	}
	return append(ids, childIds...)
}

// ListForSupplier 一个供应商的账单（供应商管理页行上的「结算」弹窗与工
// 作台「结算记录」页同源）：同一套日期过滤与合计；withFamily = true（后
// 台结算面）按家族出——该供应商与名下子供应商的账单一起出，行上带归属
// （username/nickName），lastOrder 同口径取家族最近一张；工作台面
// （withFamily = false）只看调用者自己的账本。req.Settled 收窄结算状态
// （后台「结算」弹窗写死 false = 只出未结；nil = 不限）。每行带消耗口径
// 与结算关联（已结行带该次结算单的金额/汇率/备注/时间）。
func (e *Settlements) ListForSupplier(ctx context.Context, supplierId int, req dto.SettlementGetPageReq, out *dto.SettlementPage, withFamily bool) error {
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
	scope := []int{supplierId}
	if withFamily {
		scope = e.familyScope(ctx, supplierId)
	}
	// 三段查询各起一条新链（与 List 同因）。分页行走 Table 别名形态：结算
	// 字段 LEFT JOIN 结算单（settlement_id = 0 时全部为 NULL → 未结行），
	// 家族口径 JOIN sys_user 带归属。
	base := func() *gorm.DB {
		q := e.Orm.WithContext(ctx).Model(&models.SettlementBill{})
		if withFamily {
			q = q.Where("supplier_user_id IN ?", scope)
		} else {
			q = q.Where("supplier_user_id = ?", supplierId)
		}
		if req.Start != "" {
			q = q.Where("bill_date >= ? AND bill_date <= ?", req.Start, req.End)
		}
		// 结算状态：账单挂没挂结算单（settlement_id = 0 即未结）
		if req.Settled != nil {
			if *req.Settled {
				q = q.Where("settlement_id > 0")
			} else {
				q = q.Where("settlement_id = 0")
			}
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
		Joins("LEFT JOIN nasub_settlement_order AS o ON o.id = b.settlement_id").
		Joins("JOIN sys_user AS u ON u.user_id = b.supplier_user_id")
	// 与 base()（Model 形态，软删自动过滤）对齐：分页行同样排除幽灵账单，
	// 行数与合计一个口径。
	page = page.Where("b.deleted_at = 0")
	if withFamily {
		page = page.Where("b.supplier_user_id IN ?", scope)
	} else {
		page = page.Where("b.supplier_user_id = ?", supplierId)
	}
	if req.Start != "" {
		page = page.Where("b.bill_date >= ? AND b.bill_date <= ?", req.Start, req.End)
	}
	// 结算状态（与 base 同口径）：后台「结算」弹窗固定只办未结的账
	if req.Settled != nil {
		if *req.Settled {
			page = page.Where("b.settlement_id > 0")
		} else {
			page = page.Where("b.settlement_id = 0")
		}
	}
	// 供应商身份（username/nick_name）两个面都带：家族面给归属列；单供应
	// 商面（工作台与行弹窗）是调用者自己的身份，明细弹窗的「供应商分组」
	// 头要用。
	selectCols := "b.id, b.supplier_user_id, u.username, u.nick_name, b.bill_date, b.usage_usd, b.amount_usd, " +
		"b.settlement_id, b.updated_at, " +
		"o.amount AS order_amount, o.exchange_rate AS order_rate, " +
		"o.remark AS order_remark, o.created_at AS order_created_at"
	var rows []settleRowScan
	if err := dbx.PageScope(page.Select(selectCols).
		Order("b.bill_date DESC"), req.GetPageIndex(), req.GetPageSize()).
		Scan(&rows).Error; err != nil {
		e.Log.Errorf("nasub supplier settlement page: %s", err)
		return err
	}
	list := make([]dto.SettlementRow, 0, len(rows))
	for i := range rows {
		list = append(list, settleRowOf(&rows[i]))
	}
	lastOrder := e.loadLastOrderView(ctx, scope)
	*out = dto.SettlementPage{
		List: list, Count: count, LastOrder: lastOrder,
		UsageTotal: quantize6(sums.Usage), AmountTotal: quantize6(sums.Amount),
	}
	return nil
}

// ListOrders 结算单清单（后台「结算记录」页——只显示已结算的数据：每行
// 一次「结算」动作；供应商结算弹窗的「结算日志」同源，supplierUserId 收
// 窄到该供应商）：服务端分页，keyword 对供应商用户名/昵称模糊匹配，
// start/end 收窄「结算到哪天」（settled_through，含端点）；合计（结算用
// 量/结算金额）覆盖全部筛选行。行是母表口径（明细走 Order 单查），最近
// 落的排前面（id DESC）。
func (e *Settlements) ListOrders(ctx context.Context, req dto.SettlementOrderGetPageReq, out *dto.SettlementOrderPage) error {
	if err := validDateRange(req.Start, req.End); err != nil {
		return err
	}
	// 三段查询各起一条新链（count / 合计 / 分页行）：gorm 链在 finisher 执行
	// 过后续接会踩脏语句，别复用同一条。includeSubs 与 supplierUserId 同用
	// 时按家族出（该供应商 + 名下子供应商的单一起列，行上带归属）。
	scope := []int{req.SupplierUserId}
	if req.SupplierUserId > 0 && req.IncludeSubs {
		scope = e.familyScope(ctx, req.SupplierUserId)
	}
	base := func() *gorm.DB {
		q := e.Orm.WithContext(ctx).
			Table("nasub_settlement_order AS o").
			Joins("JOIN sys_user AS su ON su.user_id = o.supplier_user_id").
			Joins("LEFT JOIN sys_user AS cb ON cb.user_id = o.created_by")
		if req.SupplierUserId > 0 {
			if req.IncludeSubs {
				q = q.Where("o.supplier_user_id IN ?", scope)
			} else {
				q = q.Where("o.supplier_user_id = ?", req.SupplierUserId)
			}
		}
		if req.Start != "" {
			q = q.Where("o.settled_through >= ? AND o.settled_through <= ?", req.Start, req.End)
		}
		if kw := strings.TrimSpace(req.Keyword); kw != "" {
			like := "%" + dbx.EscapeLike(kw) + "%"
			q = q.Where("su.username LIKE ?"+dbx.LikeEscape(e.Orm)+
				" OR su.nick_name LIKE ?"+dbx.LikeEscape(e.Orm), like, like)
		}
		return q
	}
	var count int64
	if err := base().Count(&count).Error; err != nil {
		e.Log.Errorf("nasub settlement orders count: %s", err)
		return err
	}
	var sums struct {
		Usage  float64 `gorm:"column:usage_total"`
		Amount float64 `gorm:"column:amount_total"`
	}
	if err := base().Select("COALESCE(SUM(o.settled_usage), 0) AS usage_total, COALESCE(SUM(o.amount), 0) AS amount_total").
		Scan(&sums).Error; err != nil {
		e.Log.Errorf("nasub settlement orders sums: %s", err)
		return err
	}
	var rows []dto.SettlementOrderView
	if err := dbx.PageScope(base().Select(
		"o.id, o.supplier_user_id, su.username, su.nick_name, o.settled_through, "+
			"o.bill_count, o.settled_usage, o.exchange_rate, o.amount, o.remark, "+
			"o.created_at, COALESCE(cb.username, '') AS created_by_name").
		Order("o.id DESC"), req.GetPageIndex(), req.GetPageSize()).
		Scan(&rows).Error; err != nil {
		e.Log.Errorf("nasub settlement orders page: %s", err)
		return err
	}
	if rows == nil {
		rows = []dto.SettlementOrderView{}
	}
	*out = dto.SettlementOrderPage{
		List: rows, Count: count,
		UsageTotal: quantize6(sums.Usage), AmountTotal: quantize6(sums.Amount),
	}
	return nil
}

// loadLastOrderView 读一个家族最近一张结算单的母表摘要（无单 = nil）：
// scope 是家族用户集——后台结算面按家族口径（子供应商的单也算数），工作
// 台面单传自己。「上次结算到哪天、结算金额多少、汇率、备注、谁结的」。
// 账单用量是落单那刻的快照——历史事实，不随账单后续重算追改。只填母表
// 字段（Bills/Items 为 null），明细走 Order 单查。
func (e *Settlements) loadLastOrderView(ctx context.Context, scope []int) *dto.SettlementOrderView {
	var view dto.SettlementOrderView
	err := e.Orm.WithContext(ctx).
		Table("nasub_settlement_order AS o").
		Joins("LEFT JOIN sys_user AS su ON su.user_id = o.supplier_user_id").
		Joins("LEFT JOIN sys_user AS cb ON cb.user_id = o.created_by").
		Where("o.supplier_user_id IN ?", scope).
		Order("o.id DESC").
		Select("o.id, o.supplier_user_id, su.username, su.nick_name, o.settled_through, o.bill_count, " +
			"o.settled_usage, o.exchange_rate, o.amount, o.remark, o.created_at, " +
			"COALESCE(cb.username, '') AS created_by_name").
		Scan(&view).Error
	if err != nil {
		e.Log.Errorf("nasub settlement last order: %s", err)
		return nil
	}
	if view.Id == 0 {
		return nil // 没有结算单：从未结算过
	}
	return &view
}

// Settle 结算（管理端动作，审计在路由层）：把 supplier 名下 billIds 这些
// 未结账单落成一张结算单——母表（合计快照/汇率/结算金额/备注/经手人）+
// 子表（逐模型用量/折扣/金额），覆盖账单回填 settlement_id。子表从覆盖账
// 单的逐模型明细聚合快照；金额 = 汇率 × 用量 × 折扣（逐模型量化再求和）。
// amount 收前端最终值（预填计算合计、可手改——人工调整与计算值的差只体
// 现为母表金额与子表 Σ 的差，子表不动）。事务里回填账单并核影响行数：
// 并发双结算抢先一步即整体回滚。
func (e *Settlements) Settle(ctx context.Context, supplierId int, billIds []int, exchangeRate, amount float64, remark string, byId int, out *dto.SettlementOrderView) error {
	if err := validOrderParams(exchangeRate, amount, remark); err != nil {
		return err
	}
	var user int64
	// 软删的供应商拒绝结算（全量审计 2026-12-11 P2 口径统一）：Table() 裸
	// 查询不走 gorm 软删过滤，旧口径软删账号的账单照常可结——账单面仍可
	// 查看（账是事实），要结先恢复账号（显式动作）；出账面（computeDay）
	// 有意不过滤——软删账号的历史用量照常出账，宁多算不丢账。
	if err := e.Orm.WithContext(ctx).Table("sys_user").
		Where("user_id = ? AND deleted_at = 0", supplierId).Count(&user).Error; err != nil {
		e.Log.Errorf("nasub settlement settle supplier: %s", err)
		return err
	}
	if user == 0 {
		return verrf("供应商不存在")
	}
	ids := dedupeBillIds(billIds)
	if len(ids) == 0 {
		return verrf("请勾选要结算的账单")
	}
	// 校验、子表快照与落单全部在**一个事务**里做，账单行 FOR UPDATE 锁定
	// （按 id 升序加锁，并发结算不会互相死锁）——与 worker 重算的写账事务
	// 串行化：结算快照、校验、落单全部基于锁后的最新已提交账面，消除「重
	// 算撞结算」的毫秒级快照漂移（迟到数据在锁后可见，只增金额不改单价）。
	// 业务拒绝（verrf）从事务里返回即整体回滚，文案与旧口径一致。
	order := models.SettlementOrder{}
	itemsAmount := 0.0 // 子表 Σ 金额（审计差额用）
	err := e.Orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var bills []models.SettlementBill
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id IN ?", ids).Order("id ASC").Find(&bills).Error; err != nil {
			e.Log.Errorf("nasub settlement settle bills: %s", err)
			return err
		}
		if len(bills) != len(ids) {
			return verrf("部分账单不存在，请刷新后重选")
		}
		var settledUsage float64
		maxDate := ""
		for i := range bills {
			if bills[i].SupplierUserId != supplierId {
				return verrf("账单 %s 不属于该供应商", bills[i].BillDate)
			}
			if bills[i].SettlementId != 0 {
				return verrf("账单 %s 已结算，请刷新后重选", bills[i].BillDate)
			}
			settledUsage += bills[i].UsageUsd
			if bills[i].BillDate > maxDate {
				maxDate = bills[i].BillDate
			}
		}
		// 子表快照：覆盖账单的逐模型明细按模型聚合（Σ用量、加权折扣）。
		var items []models.SettlementBillItem
		if err := tx.Where("bill_id IN ?", ids).Find(&items).Error; err != nil {
			e.Log.Errorf("nasub settlement settle items: %s", err)
			return err
		}
		type itemAgg struct {
			usage    float64
			weighted float64 // Σ 用量 × 折扣（结算金额的美元基数）
		}
		aggOf := make(map[string]*itemAgg, len(items))
		for i := range items {
			a := aggOf[items[i].ModelName]
			if a == nil {
				a = &itemAgg{}
				aggOf[items[i].ModelName] = a
			}
			a.usage += items[i].UsageUsd
			a.weighted += items[i].UsageUsd * items[i].Rate
		}
		names := make([]string, 0, len(aggOf))
		for name := range aggOf {
			names = append(names, name)
		}
		sort.Strings(names)
		orderItems := make([]models.SettlementOrderItem, 0, len(names))
		for _, name := range names {
			a := aggOf[name]
			usage := quantize6(a.usage)
			weighted := quantize6(a.weighted)
			rate := quantize6(rateOfBill(weighted, usage))
			orderItems = append(orderItems, models.SettlementOrderItem{
				ModelName: name, UsageUsd: usage, Rate: rate,
				Amount: quantize6(exchangeRate * usage * rate),
			})
			itemsAmount += orderItems[len(orderItems)-1].Amount
		}
		order = models.SettlementOrder{
			SupplierUserId: supplierId, SettledThrough: maxDate, BillCount: len(ids),
			SettledUsage: quantize6(settledUsage),
			ExchangeRate: quantize6(exchangeRate), Amount: quantize6(amount),
			Remark: remark, CreatedBy: byId, CreatedAt: e.now(),
		}
		if err := tx.Create(&order).Error; err != nil {
			return err
		}
		// 明细整批一次插入（空切片跳过——不试探 gorm 对空切片的方言差异）。
		if len(orderItems) > 0 {
			for i := range orderItems {
				orderItems[i].OrderId = order.Id
			}
			if err := tx.Create(&orderItems).Error; err != nil {
				return err
			}
		}
		// 回填账单归属：条件带未结算谓词——0 之外 NULL 同样算未挂结算单
		// （列收紧前的老库留过 NULL 行，界面按未结显示，这里一并认账），
		// 并发双结算时后来者改不动行、影响行数对不上即整体回滚（连同刚建
		// 的结算单）。
		res := tx.Model(&models.SettlementBill{}).
			Where("id IN ? AND (settlement_id = 0 OR settlement_id IS NULL)", ids).
			Update("settlement_id", order.Id)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != int64(len(ids)) {
			return verrf("部分账单刚被别的结算抢先结掉了，请刷新后重选")
		}
		return nil
	})
	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			e.Log.Errorf("nasub settlement settle write: %s", err)
		}
		return err
	}
	e.auditSettle(ctx, byId, supplierId, &order, itemsAmount)
	return e.loadOrderView(ctx, order.Id, out)
}

// auditSettle 结算落单的审计行（best effort）：金额口径进 Detail——人工填
// 的结算金额与子表 Σ 的差额是财务自由裁量的事实（注释见 validOrderParams），
// 从此有痕可查，而不是只活在结算页的对照里。失败的拒绝由路由层 Audit 中间
// 件补记（covered 路由的成功行由这里独占）。
func (e *Settlements) auditSettle(ctx context.Context, byId, supplierId int, order *models.SettlementOrder, itemsAmount float64) {
	actorName := "system"
	var name string
	if err := e.Orm.WithContext(ctx).Table("sys_user").
		Where("user_id = ?", byId).Pluck("username", &name).Error; err == nil && name != "" {
		actorName = name
	}
	_ = audit.Write(ctx, e.Orm, audit.Record{
		ActorID: byId, ActorName: actorName, Action: "settlement.settle",
		Target: "settlement_order", TargetID: fmt.Sprintf("%d", order.Id), Success: true,
		Detail: audit.Detail{
			"supplier_user_id": supplierId, "bill_count": order.BillCount,
			"settled_usage": order.SettledUsage, "settled_through": order.SettledThrough,
			"exchange_rate": order.ExchangeRate, "amount": order.Amount,
			"items_amount": quantize6(itemsAmount), "amount_diff": quantize6(order.Amount - itemsAmount),
			"remark": order.Remark,
		},
	})
}

// Order 一张结算单的完整视图（母表 + 关联账单 + 逐模型子表）。
func (e *Settlements) Order(ctx context.Context, orderId int, out *dto.SettlementOrderView) error {
	return e.loadOrderView(ctx, orderId, out)
}

// UpdateOrder 修改结算单（管理端动作，审计在路由层）：只改母表的汇率/
// 结算金额/备注。汇率变更时子表金额按新汇率重算（用量与折扣是账单事实
// 快照，不动）；结算金额收最终值（改汇率时前端预填新计算合计、可手改）。
// 覆盖的账单与用量快照不在修改范围——那是落单时的账单事实。
func (e *Settlements) UpdateOrder(ctx context.Context, orderId int, exchangeRate, amount float64, remark string, out *dto.SettlementOrderView) error {
	if err := validOrderParams(exchangeRate, amount, remark); err != nil {
		return err
	}
	var order models.SettlementOrder
	if err := e.Orm.WithContext(ctx).First(&order, "id = ?", orderId).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return verrf("结算单不存在或已删除")
		}
		e.Log.Errorf("nasub settlement order get: %s", err)
		return err
	}
	rate := quantize6(exchangeRate)
	err := e.Orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 行锁串行化并发改单（与 Settle 同款）：两个管理员同时改汇率时，
		// 子表金额按锁后的单一汇率整批重算，不会留下新旧汇率交错的中间
		// 态提交（sqlite 忽略 FOR UPDATE，MySQL 生效）。
		var locked models.SettlementOrder
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&locked, "id = ?", orderId).Error; err != nil {
			return err
		}
		if err := tx.Model(&models.SettlementOrder{}).Where("id = ?", orderId).
			Updates(map[string]interface{}{
				"exchange_rate": rate, "amount": quantize6(amount), "remark": remark,
			}).Error; err != nil {
			return err
		}
		// 子表金额重算（逐行量化，与 Settle 同公式：汇率 × 用量 × 折扣）。
		var items []models.SettlementOrderItem
		if err := tx.Where("order_id = ?", orderId).Find(&items).Error; err != nil {
			return err
		}
		for i := range items {
			if err := tx.Model(&models.SettlementOrderItem{}).Where("id = ?", items[i].Id).
				Update("amount", quantize6(rate*items[i].UsageUsd*items[i].Rate)).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		e.Log.Errorf("nasub settlement order update: %s", err)
		return err
	}
	return e.loadOrderView(ctx, orderId, out)
}

// loadOrderView 读一张结算单的完整视图：母表（经手人名 join 解析）+ 关联
// 账单（settlement_id 反查——「这次结的是哪几天的账」）+ 逐模型子表
// （金额降序、模型名次序稳定）。不存在按人话拒绝。
func (e *Settlements) loadOrderView(ctx context.Context, orderId int, out *dto.SettlementOrderView) error {
	var view dto.SettlementOrderView
	err := e.Orm.WithContext(ctx).
		Table("nasub_settlement_order AS o").
		Joins("LEFT JOIN sys_user AS su ON su.user_id = o.supplier_user_id").
		Joins("LEFT JOIN sys_user AS cb ON cb.user_id = o.created_by").
		Where("o.id = ?", orderId).
		Select("o.id, o.supplier_user_id, su.username, su.nick_name, o.settled_through, o.bill_count, " +
			"o.settled_usage, o.exchange_rate, o.amount, o.remark, o.created_at, " +
			"COALESCE(cb.username, '') AS created_by_name").
		Scan(&view).Error
	if err != nil {
		e.Log.Errorf("nasub settlement order: %s", err)
		return err
	}
	if view.Id == 0 {
		return verrf("结算单不存在或已删除")
	}
	var bills []models.SettlementBill
	if err := e.Orm.WithContext(ctx).Where("settlement_id = ?", orderId).
		Order("bill_date ASC").Find(&bills).Error; err != nil {
		e.Log.Errorf("nasub settlement order bills: %s", err)
		return err
	}
	view.Bills = make([]dto.SettlementOrderBillView, 0, len(bills))
	for i := range bills {
		view.Bills = append(view.Bills, dto.SettlementOrderBillView{
			Id: bills[i].Id, BillDate: bills[i].BillDate, UsageUsd: bills[i].UsageUsd,
		})
	}
	var items []models.SettlementOrderItem
	if err := e.Orm.WithContext(ctx).Where("order_id = ?", orderId).
		Order("amount DESC, model_name ASC").Find(&items).Error; err != nil {
		e.Log.Errorf("nasub settlement order items: %s", err)
		return err
	}
	view.Items = make([]dto.SettlementOrderItemView, 0, len(items))
	for i := range items {
		view.Items = append(view.Items, dto.SettlementOrderItemView{
			ModelName: items[i].ModelName, UsageUsd: items[i].UsageUsd,
			Rate: items[i].Rate, Amount: items[i].Amount,
		})
	}
	*out = view
	return nil
}

// validOrderParams 结算单母表参数校验：汇率 > 0、金额 ≥ 0、备注 ≤ 512。
func validOrderParams(exchangeRate, amount float64, remark string) error {
	if exchangeRate <= 0 {
		return verrf("汇率必须大于 0")
	}
	if amount < 0 {
		return verrf("结算金额不能为负")
	}
	if len([]rune(remark)) > 512 {
		return verrf("备注最多 512 个字符")
	}
	return nil
}

// dedupeBillIds 勾选去重（正数才收；重放/手搓请求不放心）。
func dedupeBillIds(billIds []int) []int {
	seen := make(map[int]bool, len(billIds))
	ids := make([]int, 0, len(billIds))
	for _, id := range billIds {
		if id > 0 && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids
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
	return e.ListForSupplier(ctx, callerId, req, out, false)
}

// PortalItems 工作台明细：只能看自己的账单——别人的一律按「不存在」回，
// 不泄露账单归属面。合并口径下子供应商的消耗并进了持账供应商的账单，明
// 细按**消耗发生者**拆行署名（OwnerUserId/OwnerName）——前端按其分组展示
// 「供应商 / 子供应商」各自的模型构成；日志超出保留期（聚合为空）回落账
// 单明细平铺。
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
	return e.loadPortalItems(ctx, &bill, out)
}

// loadPortalItems 工作台明细主体：从请求日志按 (消耗发生者, 模型) 聚合
// 该账单日的用量——归并家族 = 持账供应商 + 名下子供应商（create_by 指向
// 供应商的子账号）；模型折扣挂账单明细的加权值；用量按站点换算单位折美
// 元（≤0 兜 500000）。排序：持账供应商在前、子供应商按用户号随后，组内
// 用量降序。
func (e *Settlements) loadPortalItems(ctx context.Context, bill *models.SettlementBill, out *[]dto.SettlementItemView) error {
	start, end, err := dayRange(bill.BillDate)
	if err != nil {
		return err
	}
	// 归并家族：持账供应商 + 名下子供应商（create_by 指向供应商的子账号）
	var owners []int
	if err := e.Orm.WithContext(ctx).Table("sys_user").
		Where("deleted_at = 0 AND (user_id = ? OR (create_by = ? AND user_id IN "+
			"(SELECT user_id FROM nasub_portal_profile WHERE level = ?)))",
			bill.SupplierUserId, bill.SupplierUserId, models.LevelSub).
		Pluck("user_id", &owners).Error; err != nil {
		e.Log.Errorf("nasub settlement portal item owners: %s", err)
		return err
	}
	if len(owners) == 0 {
		owners = []int{bill.SupplierUserId}
	}
	var rows []struct {
		OwnerUserId int
		Username    string
		NickName    string
		ModelName   string
		Quota       int64
		Unit        float64
	}
	if err := e.Orm.WithContext(ctx).
		Table("nasub_key_request_log AS l").
		Joins("JOIN sys_user AS u ON u.user_id = l.owner_user_id").
		Joins("LEFT JOIN nasub_site AS s ON s.id = l.site_id").
		Where("l.ingested_at >= ? AND l.ingested_at < ? AND l.owner_user_id IN ?", start, end, owners).
		Select("l.owner_user_id AS owner_user_id, u.username AS username, u.nick_name AS nick_name, " +
			"l.model_name AS model_name, SUM(l.quota) AS quota, COALESCE(s.quota_per_unit, 0) AS unit").
		Group("l.owner_user_id, u.username, u.nick_name, l.model_name, s.quota_per_unit").
		Scan(&rows).Error; err != nil {
		e.Log.Errorf("nasub settlement portal items: %s", err)
		return err
	}
	if len(rows) == 0 {
		return e.loadItems(ctx, bill.Id, out) // 日志超保留期：回落平铺明细
	}
	// 模型折扣挂账单明细（合并加权值——子/父各按自己的折扣分组算价后并账）
	rateOf := make(map[string]float64)
	var billItems []models.SettlementBillItem
	if err := e.Orm.WithContext(ctx).Where("bill_id = ?", bill.Id).Find(&billItems).Error; err != nil {
		e.Log.Errorf("nasub settlement portal item rates: %s", err)
		return err
	}
	for i := range billItems {
		rateOf[billItems[i].ModelName] = billItems[i].Rate
	}
	ownerLabel := func(username, nickname string) string {
		parts := make([]string, 0, 2)
		if username != "" {
			parts = append(parts, username)
		}
		if nickname != "" && nickname != username {
			parts = append(parts, nickname)
		}
		return strings.Join(parts, " · ")
	}
	// 站点换算单位不同：先按行折美元，再按 (消耗发生者, 模型) 合并——同一
	// 模型跨站点聚成一行，账单明细口径（Σ明细 = 账单）不破。
	type rowKey struct {
		owner int
		model string
	}
	usageOf := make(map[rowKey]float64, len(rows))
	labelOf := make(map[int]string, len(owners))
	for i := range rows {
		r := &rows[i]
		unit := r.Unit
		if unit <= 0 {
			unit = 500000
		}
		usageOf[rowKey{r.OwnerUserId, r.ModelName}] += float64(r.Quota) / unit
		labelOf[r.OwnerUserId] = ownerLabel(r.Username, r.NickName)
	}
	list := make([]dto.SettlementItemView, 0, len(usageOf))
	for k, usage := range usageOf {
		list = append(list, dto.SettlementItemView{
			ModelName:   k.model,
			UsageUsd:    quantize6(usage),
			Rate:        rateOf[k.model],
			OwnerUserId: k.owner,
			OwnerName:   labelOf[k.owner],
		})
	}
	sort.SliceStable(list, func(a, b int) bool {
		sa := list[a].OwnerUserId == bill.SupplierUserId
		sb := list[b].OwnerUserId == bill.SupplierUserId
		if sa != sb {
			return sa // 持账供应商在前
		}
		if list[a].OwnerUserId != list[b].OwnerUserId {
			return list[a].OwnerUserId < list[b].OwnerUserId
		}
		return list[a].UsageUsd > list[b].UsageUsd // 组内用量降序
	})
	*out = list
	return nil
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
			Rate: rows[i].Rate,
		})
	}
	*out = list
	return nil
}

// BillUsages 一张账单的用量下钻（管理端面）：该账单日里「站点 × 渠道 ×
// 模型」的消耗明细——哪个渠道的哪个模型刷了多少用量。渠道名是站点侧推送
// 名（聚批渠道的钥串行共用同一渠道 id 与名字）。请求日志保留 30 天，更早
// 的账单下钻不出明细（空表即答案）。
func (e *Settlements) BillUsages(ctx context.Context, billId int, out *[]dto.SettlementBillUsageView) error {
	var bill models.SettlementBill
	if err := e.Orm.WithContext(ctx).First(&bill, "id = ?", billId).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return verrf("账单不存在或已删除")
		}
		e.Log.Errorf("nasub settlement bill: %s", err)
		return err
	}
	return e.billUsages(ctx, &bill, out)
}

// PortalBillUsages 工作台用量下钻：只能看自己的账单——别人的一律按
// 「不存在」回，不泄露账单归属面。
func (e *Settlements) PortalBillUsages(ctx context.Context, callerId, billId int, out *[]dto.SettlementBillUsageView) error {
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
	return e.billUsages(ctx, &bill, out)
}

// billUsages 用量下钻主体：请求日志按 (站点, 渠道, 模型) 聚合。用量按各
// 自站点的换算单位折美元（单位随分组行携带，跨站点不可共用一个除数）；
// 聚批渠道多行共享同一站点渠道 id，MIN(channel_name) 收拢名字、行数按
// DISTINCT l.id 计（join 放大会虚增计数）。
func (e *Settlements) billUsages(ctx context.Context, bill *models.SettlementBill, out *[]dto.SettlementBillUsageView) error {
	start, end, err := dayRange(bill.BillDate)
	if err != nil {
		return err
	}
	var rows []struct {
		SiteName    string  `gorm:"column:site_name"`
		ChannelName string  `gorm:"column:channel_name"`
		ModelName   string  `gorm:"column:model_name"`
		Requests    int64   `gorm:"column:requests"`
		QuotaSum    int64   `gorm:"column:quota_sum"`
		Unit        float64 `gorm:"column:unit"`
	}
	if err := e.Orm.WithContext(ctx).
		Table("nasub_key_request_log AS l").
		Joins("LEFT JOIN nasub_site AS s ON s.id = l.site_id").
		Joins("LEFT JOIN nasub_supply_key_channel AS c ON c.site_id = l.site_id AND c.newapi_channel_id = l.newapi_channel_id").
		Where("l.owner_user_id = ? AND l.ingested_at >= ? AND l.ingested_at < ?", bill.SupplierUserId, start, end).
		Select("COALESCE(s.name, '') AS site_name, COALESCE(MIN(c.channel_name), '') AS channel_name, " +
			"l.model_name AS model_name, COUNT(DISTINCT l.log_id) AS requests, SUM(l.quota) AS quota_sum, " +
			"COALESCE(s.quota_per_unit, 0) AS unit").
		Group("l.site_id, l.newapi_channel_id, l.model_name, s.name, s.quota_per_unit").
		Order("quota_sum DESC, model_name ASC, channel_name ASC").
		Scan(&rows).Error; err != nil {
		e.Log.Errorf("nasub settlement bill usages: %s", err)
		return err
	}
	list := make([]dto.SettlementBillUsageView, 0, len(rows))
	for i := range rows {
		unit := rows[i].Unit
		if unit <= 0 {
			unit = 500000 // new-api 默认换算单位，与出账/请求日志同口径
		}
		list = append(list, dto.SettlementBillUsageView{
			SiteName: rows[i].SiteName, ChannelName: rows[i].ChannelName,
			ModelName: rows[i].ModelName, Requests: rows[i].Requests,
			UsageUsd: quantize6(float64(rows[i].QuotaSum) / unit),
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

// derefF64 解引用可空浮点（LEFT JOIN 的结算单列：未结行为 nil → 0）。
func derefF64(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

// derefI64 解引用可空整数（同 derefF64 的场景）。
func derefI64(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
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
