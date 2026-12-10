package service

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"os"
	"time"

	plog "github.com/go-admin-team/go-admin-core/v2/logger"
	"github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/syncinfra"
)

// key_logs.go —— 密钥请求日志的定时同步：每个「启用站点 × 有建成渠道」
// 的组合，按增量窗口抄站点的日志清单，能归到本系统渠道的行落进
// nasub_key_request_log（消费，type=2）与 nasub_key_error_log（错误，
// type=5）——同一趟窗口按行类型分Route，成功率的分母（失败请求）从错误
// 表来。最终一致的老三样在这里同样成立：DB 游标落盘、重叠重读、幂等主键
// 去重——一轮崩了重读一小段，永不跳段、永不重复。
//
// 归属映射：站点渠道 id → 渠道子表行，**凡拿到过站点渠道 id 的行都在归
// 属内（不限当前状态）**——被站点禁用/待撤下的渠道可能仍在产生用量，数
// 据不丢失。聚批（split>1）共享同一站点渠道 id 的多行记批次首行。
//
// 每轮收口在单写者租约上（多实例一台在跑；租约一行一舰队，与推送互不
// 挤占），且按站点续租——一轮再长也不会越过 TTL 双写，租约易主即让位。
// 站点调用过守门（限流+熔断，与推送分列独立计数——日志侧连败不挡推送）
// 与出口代理；传输优先流式导出（/api/log/export 按 KeyLogStreamChunkSec
// 切段逐段抄，单连接 60s 封顶、一轮带时间预算，段间进度实时落游标，窗
// 口再大也逐段收敛），部署不支持回退分页清单（KeyLogPagesMax 页到顶就
// 立/压欠账水位，下一轮接着追）。
type KeyLogSync struct {
	service.Service
	// nowf 让测试把时钟拨快拨慢（nil = 真实时间）。
	nowf  func() int64
	lease *syncinfra.Lease
}

// keyLogStreamBudget 是单站点单轮花在流式导出上的时间预算：预算用完余段
// 下轮接着抄（进度已在游标里），密集站点的一段拖不死整轮 tick。
const keyLogStreamBudget = 15 * time.Second

// keyLogOwner 是站点渠道 id 到渠道子表行的归属：入库时抄给日志行的快照。
type keyLogOwner struct {
	supplyKeyId  int
	channelRowId int
}

// Start runs sync rounds on the ticker; the first round answers immediately
// so a restart picks up where the cursor left off. In its own goroutine.
func (e *KeyLogSync) Start() {
	host, _ := os.Hostname()
	e.lease = syncinfra.NewLease(e.Orm, fmt.Sprintf("%s:%d:keylogs", host, os.Getpid()), syncinfra.LeaseSlotKeyLog)
	ticker := time.NewTicker(models.KeyLogRoundEverySec * time.Second)
	defer ticker.Stop()
	e.Round(context.Background())
	for range ticker.C {
		e.Round(context.Background())
	}
}

// Round 同步一轮：候选站点逐个抄增量窗口，顺带（整点节拍）删一遍过期段。
// 返回本轮实际抄过的站点数。租约不在于手就整轮让路（单写者）。
func (e *KeyLogSync) Round(ctx context.Context) (n int) {
	// 轮级兜底：后台 goroutine 里的 panic 没人接就是整个进程退出——记下
	// 来，下一轮照常跑。
	defer func() {
		if r := recover(); r != nil {
			e.errorf("nasub key log round panic: %v", r)
			n = 0
		}
	}()
	now := e.now()
	if e.lease != nil && !e.lease.Acquire(now) {
		return 0
	}
	sites := e.sitesWithChannels(ctx)
	for i := range sites {
		// 单写者按站点续租：一轮再长也在 TTL 内续着；租约易主即止——
		// 余下站点归新持有者的下一轮
		if e.lease != nil && !e.lease.Acquire(e.now()) {
			return n
		}
		e.SyncSite(ctx, &sites[i], now)
		n++
	}
	// 保留期清理：每整点节拍跑一次（60s 轮 × 60），不单独起计时器。
	if now/models.KeyLogRoundEverySec%60 == 0 {
		e.prune(ctx, now)
	}
	return n
}

// sitesWithChannels 有建成渠道的启用站点清单——没有站点渠道 id 的站点
// 没有归属可谈，连日志接口都不必调。
func (e *KeyLogSync) sitesWithChannels(ctx context.Context) []models.Site {
	var sites []models.Site
	if err := e.Orm.WithContext(ctx).
		Where("enabled = ? AND id IN (SELECT DISTINCT site_id FROM nasub_supply_key_channel WHERE newapi_channel_id IS NOT NULL)",
			true).
		Order("id ASC").Find(&sites).Error; err != nil {
		e.errorf("nasub key log sites: %s", err)
		return nil
	}
	return sites
}

// SyncSite 抄一个站点的增量窗口：无欠账读新段（[CursorAt−重叠, 本轮时钟]，
// 首轮从 24h 前起），有欠账先追旧段（[BacklogFrom−重叠, BacklogFrom]，窗
// 口向下宽出 24h 回看——稀疏欠账一轮追完）。无欠账的轮优先流式导出：按
// KeyLogStreamChunkSec 切段逐段抄（单连接 60s 封顶、一轮带时间预算，段间
// 进度实时落游标），部署不支持或答数对不上回退分页清单；有欠账的轮直接
// 分页清单（KeyLogPagesMax 页到顶就压欠账水位，下一轮接着追）——欠账的
// 低水位语义与流式分段的新数据游标是两个方向的边界，不混用。
func (e *KeyLogSync) SyncSite(ctx context.Context, site *models.Site, now int64) {
	if !AllowLogSite(site.Id, time.Unix(now, 0)) {
		return // 限流窗口/熔断跳闸：本轮让路
	}
	box, err := requireMasterBox()
	if err != nil {
		return // 全局配置问题：每轮同样的日志不值得逐站点刷屏
	}
	cursor := e.loadCursor(ctx, site.Id)

	// 归属映射：站点渠道 id → (子表行, 密钥行)。聚批共享同一站点渠道 id
	// 的多行取 id 最小（批次首行）。
	var subs []models.SupplyKeyChannel
	if err := e.Orm.WithContext(ctx).
		Where("site_id = ? AND newapi_channel_id IS NOT NULL", site.Id).
		Order("id ASC").Find(&subs).Error; err != nil {
		e.recordCursor(ctx, site.Id, cursor.CursorAt, cursor.BacklogFrom, 0, "读渠道子表失败: "+err.Error(), now)
		return
	}
	owned := make(map[int]keyLogOwner, len(subs))
	for i := range subs {
		id := *subs[i].NewapiChannelId
		if _, ok := owned[id]; !ok {
			owned[id] = keyLogOwner{supplyKeyId: subs[i].SupplyKeyId, channelRowId: subs[i].Id}
		}
	}
	if len(owned) == 0 {
		// 没有可归属的渠道也回写一次心跳：LastRunAt 停摆会被当成同步死亡
		e.recordCursor(ctx, site.Id, cursor.CursorAt, cursor.BacklogFrom, 0, "", now)
		return
	}
	// 提交者：主表行带 OwnerUserId——一批取（不逐行查）。
	keyIds := make([]int, 0, len(owned))
	seen := map[int]bool{}
	for _, o := range owned {
		if !seen[o.supplyKeyId] {
			seen[o.supplyKeyId] = true
			keyIds = append(keyIds, o.supplyKeyId)
		}
	}
	var keyRows []models.SupplyKey
	if err := e.Orm.WithContext(ctx).Where("id IN ?", keyIds).Find(&keyRows).Error; err != nil {
		e.recordCursor(ctx, site.Id, cursor.CursorAt, cursor.BacklogFrom, 0, "读密钥主表失败: "+err.Error(), now)
		return
	}
	keyOwner := make(map[int]int, len(keyRows))
	for i := range keyRows {
		keyOwner[keyRows[i].Id] = keyRows[i].OwnerUserId
	}

	client, err := SiteClient(e.Orm, box, *site)
	if err != nil {
		ReportLogSite(site.Id, false, time.Unix(now, 0))
		e.recordCursor(ctx, site.Id, cursor.CursorAt, cursor.BacklogFrom, 0, MaskClientErr(err), now)
		return
	}
	if err := client.SetProxy(site.Proxy); err != nil {
		// 出口代理配置坏：静默直连等于悄悄绕过代理，宁可不抄
		ReportLogSite(site.Id, false, time.Unix(now, 0))
		e.recordCursor(ctx, site.Id, cursor.CursorAt, cursor.BacklogFrom, 0, MaskClientErr(err), now)
		return
	}

	// 窗口：欠账轮先追旧段（[BacklogFrom−重叠, BacklogFrom]，向下再宽出
	// 24h 回看），无欠账读新段（[CursorAt−重叠, 本轮时钟]）——新数据不断
	// 档，旧欠账按轮消化。
	end := now
	backlog := cursor.BacklogFrom
	if backlog > 0 {
		end = backlog
	}
	start := cursor.CursorAt
	if backlog > 0 || start <= 0 {
		start = end - models.KeyLogBackfillSec
	}
	start -= models.KeyLogOverlapSec
	inserted := int64(0)

	// ingestRow 把一行抄进明细（类型分Route + 归属/时间复核 + 无 id 哈希
	// 顶替），返回实际入库行数。消费（type=2）落用量明细，错误（type=5）
	// 落错误表——成功率的分母；其余类型（充值/管理/系统/退款）既不是用量
	// 也不是请求失败，丢弃。流式分段与分页两条路共用。
	ingestRow := func(r newapi.LogRow) int64 {
		// 类型分Route：窗口查询带了 type=0（全类型），不复核的话，充值/
		// 管理行会冒充用量入库
		o, ok := owned[r.ChannelID]
		if !ok || r.CreatedAt <= 0 {
			return 0 // 无归因或时间损坏的行：不入库
		}
		if r.ID <= 0 {
			// 无 id 的部署：content 哈希顶替幂等键（负数，与站点的正 id
			// 永不相撞）
			r.ID = contentHash(&r)
		}
		switch r.Type {
		case models.KeyLogConsume:
			return e.insertRow(ctx, site.Id, &r, o, keyOwner)
		case models.KeyLogError:
			return e.insertErrorRow(ctx, site.Id, &r, o, keyOwner)
		}
		return 0
	}

	// ---- 欠账轮：直接分页清单（低水位追账见 syncByPages 收口）。 ----
	if backlog > 0 {
		e.syncByPages(ctx, client, site, now, cursor, start, end, ingestRow, &inserted)
		return
	}

	// ---- 无欠账：优先流式导出，按段切批逐段抄。 ----
	// 单连接本有 60s 封顶，整窗一段时窗口大到抄不完会永不收敛（每轮同
	// 窗重试、越滚越大）；按段推进后窗口再大也逐段消化。段间进度实时落
	// 游标（doneTo = 已完整抄完的最新段边界），一轮预算内抄多少算多少，
	// 余段下一轮从游标−重叠接着来——游标是「新数据抄到哪」的上界，天然
	// 朝着新数据方向推进，欠账水位（向下追旧）不掺和。
	doneTo := int64(0) // 已完整抄完的最新段边界（0 = 一段都没成）
	chunkFrom := start // 下一段的起点（段边界两端都闭，重叠 1 秒去重）
	budget := time.Now().Add(keyLogStreamBudget)
	fallToPage := false // 部署不提供导出流 / 流答数与信封对不上：回退分页清单
	for chunkFrom < end {
		if time.Now().After(budget) {
			break // 本站点本轮预算用完：余段下轮接着抄（进度已在游标里）
		}
		chunkTo := chunkFrom + models.KeyLogStreamChunkSec
		if chunkTo > end {
			chunkTo = end
		}
		stat, serr := client.StreamLogs(ctx, chunkFrom, chunkTo, func(r newapi.LogRow) error {
			inserted += ingestRow(r)
			return nil
		})
		if serr == nil && stat.Reported >= 0 && stat.Reported != stat.Lines {
			// 站点自称 N 行、实收 M 行：流被截/行被丢——本段不算数，回退
			// 分页清单把窗口重抄一遍（幂等键兜住已入库的行）
			fallToPage = true
			break
		}
		if serr == nil {
			doneTo = chunkTo
			chunkFrom = chunkTo // 下一段从同一秒起：边界行两段各见一次，幂等去重
			continue
		}
		if errors.Is(serr, newapi.ErrExportUnsupported) {
			fallToPage = true
			break
		}
		// 其他失败（超时/5xx/断流）：已抄段不白抄——游标推到已完成段边
		// 界，余段下一轮从游标−重叠接着来
		ReportLogSite(site.Id, false, time.Unix(now, 0))
		e.recordCursor(ctx, site.Id, max64(cursor.CursorAt, doneTo), cursor.BacklogFrom, inserted, MaskClientErr(serr), now)
		return
	}
	if !fallToPage {
		ReportLogSite(site.Id, true, time.Unix(now, 0))
		if chunkFrom >= end {
			// 全窗口抄完：游标推到窗口顶、欠账清零
			e.recordCursor(ctx, site.Id, max64(cursor.CursorAt, end), 0, inserted, "", now)
			return
		}
		// 预算内没抄完：游标推到已完成段边界，余段下一轮接着抄
		e.recordCursor(ctx, site.Id, max64(cursor.CursorAt, doneTo), cursor.BacklogFrom, inserted, "", now)
		return
	}

	// ---- 回退分页清单：窗口从流式中断处起（doneTo 以上已抄完，不重复
	// 造出一段左右各有边界的欠账）。 ----
	e.syncByPages(ctx, client, site, now, cursor, chunkFrom, end, ingestRow, &inserted)
}

// syncByPages 分页清单抄窗口 [start, end]（新在前，KeyLogPagesMax 页到顶
// 就收口）：欠账追账与新数据的流式回退共用。start 由调用方给：追账轮 =
// 窗口底（24h 回看），流式回退轮 = 流式中断处。
func (e *KeyLogSync) syncByPages(ctx context.Context, client *newapi.Client, site *models.Site, now int64,
	cursor models.KeyLogCursor, start, end int64, ingestRow func(newapi.LogRow) int64, inserted *int64) {
	backlog := cursor.BacklogFrom
	// 流式已完成的段边界：追账轮没有流式进度记 0；回退轮的调用方把窗口
	// 起点设在流式中断处（已抄段 [窗口底, start) 全部入库），折进游标取
	// 大——分页中途报错时流式已抄的段不白抄。
	doneTo := int64(0)
	if backlog == 0 {
		doneTo = start
	}
	pageOldest := int64(0) // 本轮分页读到的最早时刻（欠账低水位的候选）
	more := false
	for page := 1; page <= models.KeyLogPagesMax; page++ {
		rows, total, err := client.LogPage(ctx, newapi.LogQuery{
			Type: newapi.LogTypeUnknown, Start: start, End: end,
			Page: page, PageSize: models.KeyLogPageSize,
		})
		ReportLogSite(site.Id, err == nil, time.Unix(now, 0))
		if err != nil {
			e.recordCursor(ctx, site.Id, max64(cursor.CursorAt, doneTo), cursor.BacklogFrom, *inserted, MaskClientErr(err), now)
			return
		}
		if len(rows) == 0 {
			more = false
			break
		}
		for i := range rows {
			if rows[i].CreatedAt > 0 && (pageOldest == 0 || rows[i].CreatedAt < pageOldest) {
				pageOldest = rows[i].CreatedAt
			}
			*inserted += ingestRow(rows[i])
		}
		// 窗口读完了（total 在页界内或本页不满页）：欠账清零；还有页没读：
		// 欠账低水位压到本轮最早读到的时刻——下一轮从它−重叠接着追。
		// total 未知（-1，裸数组部署）只认不满页——拿页长顶 total 会让首
		// 满页就被判成窗口读完，100 行后的行永远丢在窗口里。
		if (total >= 0 && int64(page)*models.KeyLogPageSize >= total) || len(rows) < models.KeyLogPageSize {
			more = false
			break
		}
		more = true
	}
	// 状态收口：无欠账 = CursorAt 推进到本轮时钟；有欠账 = BacklogFrom 压
	// 到最早读到的时刻（无欠账的轮先立欠账——旧段留给后续轮追）。
	newCursor := cursor.CursorAt
	newBacklog := int64(0)
	if backlog > 0 {
		// 追账轮：新数据上界不动
		if more && pageOldest > 0 {
			newBacklog = pageOldest
		}
	} else {
		newCursor = end
		if more && pageOldest > 0 {
			newBacklog = pageOldest
		}
	}
	e.recordCursor(ctx, site.Id, max64(newCursor, doneTo), newBacklog, *inserted, "", now)
}

// insertRow 入一行；幂等主键撞上即静默跳过（overlap 重读的必然）。返回
// 实际入库行数（0/1）。
func (e *KeyLogSync) insertRow(ctx context.Context, siteId int, r *newapi.LogRow,
	o keyLogOwner, keyOwner map[int]int) int64 {
	row := models.KeyRequestLog{
		SiteId:           int64(siteId),
		LogId:            r.ID,
		CreatedAt:        r.CreatedAt,
		SupplyKeyId:      o.supplyKeyId,
		ChannelRowId:     o.channelRowId,
		NewapiChannelId:  r.ChannelID,
		OwnerUserId:      keyOwner[o.supplyKeyId],
		ModelName:        clipModelName(r.ModelName),
		PromptTokens:     r.PromptTokens,
		CompletionTokens: r.CompletionTokens,
		Quota:            r.Quota,
		UseTime:          r.UseTime,
	}
	// MySQL 的 OnConflict DoNothing 渲染成 INSERT IGNORE——把截断等一切
	// 错误吞成警告静默丢行；换成原值自写的 ON DUPLICATE KEY UPDATE：重复
	// 照旧静默（影响行数 0），其余错误照常上抛。其余方言（测试 sqlite）
	// 的 DoNothing 本就是 ON CONFLICT DO NOTHING，无此问题。
	onConflict := clause.OnConflict{DoNothing: true}
	if e.Orm.Dialector.Name() == "mysql" {
		onConflict = clause.OnConflict{
			Columns:   []clause.Column{{Name: "site_id"}, {Name: "log_id"}, {Name: "created_at"}},
			DoUpdates: clause.Assignments(map[string]interface{}{"log_id": gorm.Expr("log_id")}),
		}
	}
	res := e.Orm.WithContext(ctx).Clauses(onConflict).Create(&row)
	if res.Error != nil {
		e.errorf("nasub key log insert site=%d log=%d: %s", siteId, r.ID, res.Error)
		return 0
	}
	return res.RowsAffected
}

// insertErrorRow 入一行请求错误（与消费日志同一份幂等键与去重口径）：
// Content 先打码再收列宽——站点文案可能引用密钥，落库前过 MaskKeys。
// 返回实际入库行数（0/1）。
func (e *KeyLogSync) insertErrorRow(ctx context.Context, siteId int, r *newapi.LogRow,
	o keyLogOwner, keyOwner map[int]int) int64 {
	row := models.KeyErrorLog{
		SiteId:          int64(siteId),
		LogId:           r.ID,
		CreatedAt:       r.CreatedAt,
		SupplyKeyId:     o.supplyKeyId,
		ChannelRowId:    o.channelRowId,
		NewapiChannelId: r.ChannelID,
		OwnerUserId:     keyOwner[o.supplyKeyId],
		ModelName:       clipModelName(r.ModelName),
		Content:         clipErr(newapi.MaskKeys(r.Content)),
		UseTime:         r.UseTime,
	}
	onConflict := clause.OnConflict{DoNothing: true}
	if e.Orm.Dialector.Name() == "mysql" {
		onConflict = clause.OnConflict{
			Columns:   []clause.Column{{Name: "site_id"}, {Name: "log_id"}, {Name: "created_at"}},
			DoUpdates: clause.Assignments(map[string]interface{}{"log_id": gorm.Expr("log_id")}),
		}
	}
	res := e.Orm.WithContext(ctx).Clauses(onConflict).Create(&row)
	if res.Error != nil {
		e.errorf("nasub key error log insert site=%d log=%d: %s", siteId, r.ID, res.Error)
		return 0
	}
	return res.RowsAffected
}

// loadCursor 读站点游标；没有行 = 从未同步（CursorAt 0，调用方按回看窗算）。
func (e *KeyLogSync) loadCursor(ctx context.Context, siteId int) models.KeyLogCursor {
	var row models.KeyLogCursor
	if err := e.Orm.WithContext(ctx).First(&row, "site_id = ?", siteId).Error; err != nil {
		return models.KeyLogCursor{SiteId: int64(siteId)}
	}
	return row
}

// recordCursor 游标回写（upsert）：状态与数据同行落库，崩溃重读不跳段。
func (e *KeyLogSync) recordCursor(ctx context.Context, siteId int, cursorAt, backlogFrom, rows int64, lastErr string, now int64) {
	row := models.KeyLogCursor{
		SiteId: int64(siteId), CursorAt: cursorAt, BacklogFrom: backlogFrom,
		LastRunAt: now, LastRows: rows, LastError: clipErr(lastErr),
	}
	if err := e.Orm.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "site_id"}},
		DoUpdates: clause.Assignments(map[string]interface{}{
			"cursor_at": cursorAt, "backlog_from": backlogFrom,
			"last_run_at": now, "last_rows": rows, "last_error": clipErr(lastErr),
		}),
	}).Create(&row).Error; err != nil {
		e.errorf("nasub key log cursor site=%d: %s", siteId, err)
	}
}

// prune 删过期段（保留期外整段丢弃——日志只插不改，没有软删）。消费明细
// 与错误明细同窗同保留期，一起清。MySQL 分批删（无界 DELETE 是小时级长
// 事务）；其余方言（测试 sqlite）一条删完。
func (e *KeyLogSync) prune(ctx context.Context, now int64) {
	cutoff := now - models.KeyLogRetentionSec
	if e.Orm.Dialector.Name() != "mysql" {
		if err := e.Orm.WithContext(ctx).
			Where("created_at < ?", cutoff).
			Delete(&models.KeyRequestLog{}).Error; err != nil {
			e.errorf("nasub key log prune: %s", err)
		}
		if err := e.Orm.WithContext(ctx).
			Where("created_at < ?", cutoff).
			Delete(&models.KeyErrorLog{}).Error; err != nil {
			e.errorf("nasub key error log prune: %s", err)
		}
		return
	}
	for _, model := range []interface{}{&models.KeyRequestLog{}, &models.KeyErrorLog{}} {
		for {
			res := e.Orm.WithContext(ctx).
				Where("created_at < ?", cutoff).
				Limit(models.KeyLogPruneBatch).
				Delete(model)
			if res.Error != nil {
				e.errorf("nasub key log prune: %s", res.Error)
				break
			}
			if res.RowsAffected < models.KeyLogPruneBatch {
				break
			}
		}
	}
}

func (e *KeyLogSync) now() int64 {
	if e.nowf != nil {
		return e.nowf()
	}
	return time.Now().Unix()
}

// errorf 日志兜底：worker 裸构造的实例可能没接 Log（不走 MakeService）——
// 兜回包级 logger，别让「记日志」自己成为新的崩溃点。
func (e *KeyLogSync) errorf(template string, args ...interface{}) {
	if e.Log != nil {
		e.Log.Errorf(template, args...)
		return
	}
	plog.Errorf(template, args...)
}

// max64 两数取大（游标单调的护栏：迟到的旧状态不得把游标写回去）。
func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// contentHash 无 id 行的幂等键顶替：FNV-32 覆盖时间+用量+模型+内容，取负
// （严格 < 0，与站点的正 id 永不相撞；+1 防 Sum32==0 的 0 值）。碰撞只在
// 「同一秒、同模型、同用量、同内容」里可能，丢的是一份重复请求的统计——
// 可接受的近似。
func contentHash(r *newapi.LogRow) int64 {
	h := fnv.New32a()
	buf := []byte{
		byte(r.CreatedAt >> 24), byte(r.CreatedAt >> 16), byte(r.CreatedAt >> 8), byte(r.CreatedAt),
		byte(r.PromptTokens >> 24), byte(r.PromptTokens >> 16), byte(r.PromptTokens >> 8), byte(r.PromptTokens),
		byte(r.CompletionTokens >> 24), byte(r.CompletionTokens >> 16), byte(r.CompletionTokens >> 8), byte(r.CompletionTokens),
		byte(r.Quota >> 24), byte(r.Quota >> 16), byte(r.Quota >> 8), byte(r.Quota),
	}
	h.Write(buf)
	h.Write([]byte(r.ModelName))
	h.Write([]byte(r.Content))
	return -(int64(h.Sum32()) + 1)
}

// clipModelName 模型名收列宽（128 字符列）。
func clipModelName(s string) string {
	r := []rune(s)
	if len(r) > 128 {
		return string(r[:128])
	}
	return s
}
