package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"time"

	plog "github.com/go-admin-team/go-admin-core/v2/logger"
	"github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/platform"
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
//
// 落库走攒批：行先按类型分桶进缓冲，缓冲满或段/轮收尾整批
// CreateInBatches 一次往返写完——行级 insert 的逐行 DB 往返是这条链路
// 唯一的吞吐上限，攒批把它抬掉；防丢口径不变且更强：先落盘再推进度
// （游标只推过已落库的行），崩溃丢的只是未落盘缓冲，下一轮从游标−重
// 叠重读，幂等主键去重——防丢的代价全部转嫁为可控的落盘延迟。
type KeyLogSync struct {
	service.Service
	// nowf 让测试把时钟拨快拨慢（nil = 真实时间）。
	nowf          func() int64
	lease         *syncinfra.Lease
	lastPruneHour int64
}

// KeyLogFinalDrainSec leaves the settlement closeout window after the last
// channel is confirmed dead, so the final request-log tail is imported before
// the site leaves the sync fleet.
const KeyLogFinalDrainSec = models.SettlementDelaySec

// keyLogStreamBudget 是单站点单轮花在流式导出上的时间预算：预算用完余段
// 下轮接着抄（进度已在游标里），密集站点的一段拖不死整轮 tick。段段过闸
// 后每段至少隔 1s（守门最小间隔），预算要盖得住一轮回看窗的段数
// （24h 回看 = 25 段 ≈ 25s）再留点余量——30s 仍小于 180s 的轮拍。
const keyLogStreamBudget = 30 * time.Second

// keyLogBatchRows 攒批落库的行数上限：行级 insert 每行一次 DB 往返是日志
// 同步的吞吐上限，攒到数整批 CreateInBatches 一次往返写完——防丢语义不
// 变（先落盘再推游标，见 batchFlush），吞吐上限转成可控制的落盘延迟。
const keyLogBatchRows = 500

// keyLogOwner 是站点渠道 id 到渠道子表行的归属：入库时抄给日志行的快照。
type keyLogOwner struct {
	supplyKeyId  int
	channelRowId int
}

// logRowBatch 一轮的行缓冲：流抄/翻页的行按类型分桶（消费与错误两张
// 表），归属在入桶时解析、密钥提交者在落库时查。缓冲满就地整批落库，
// 段/轮收尾由各收口先 flush 再推游标。
type logRowBatch struct {
	siteId   int
	keyOwner map[int]int
	consume  []ownedLogRow
	errors   []ownedLogRow
	inserted int64
	fails    *rowFailures
}

// ownedLogRow 一行待落库的站点日志与它的归属。
type ownedLogRow struct {
	row   newapi.LogRow
	owner keyLogOwner
}

// Start runs sync rounds on the ticker; the first round answers immediately
// so a restart picks up where the cursor left off. In its own goroutine.
func (e *KeyLogSync) Start() {
	e.StartContext(context.Background())
}

// StartContext drives sync rounds until the host is shutting down.
func (e *KeyLogSync) StartContext(ctx context.Context) {
	host, _ := os.Hostname()
	e.lease = syncinfra.NewLease(e.Orm, fmt.Sprintf("%s:%d:keylogs:%d", host, os.Getpid(), time.Now().UnixNano()), syncinfra.LeaseSlotKeyLog)
	ticker := time.NewTicker(models.KeyLogRoundEverySec * time.Second)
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
	if e.lease != nil {
		var stop context.CancelFunc
		ctx, stop = e.lease.KeepAlive(ctx)
		defer stop()
	}
	sites := e.sitesWithChannels(ctx)
	for i := range sites {
		// 单写者按站点续租：一轮再长也在 TTL 内续着；租约易主即止——
		// 余下站点归新持有者的下一轮
		if e.lease != nil && !e.lease.Renew(e.now()) {
			return n
		}
		e.SyncSite(ctx, &sites[i], now)
		n++
	}
	// Retention cleanup runs once per process-observed hour. Restarting during
	// the hour may repeat the bounded cleanup safely.
	pruneHour := now / 3600
	if e.lastPruneHour != pruneHour {
		e.prune(ctx, now)
		e.lastPruneHour = pruneHour
	}
	return n
}

// sitesWithChannels includes disabled sites while any owned channel can still
// produce usage. Once every channel is terminal, the site remains in the fleet
// through its persisted final-drain checkpoint.
func (e *KeyLogSync) sitesWithChannels(ctx context.Context) []models.Site {
	var sites []models.Site
	if err := e.Orm.WithContext(ctx).
		Where("id IN (SELECT DISTINCT site_id FROM nasub_supply_key_channel WHERE newapi_channel_id IS NOT NULL)").
		Order("id ASC").Find(&sites).Error; err != nil {
		e.errorf("nasub key log sites: %s", err)
		return nil
	}
	active := make([]models.Site, 0, len(sites))
	for i := range sites {
		// 模块门控（2026-12-12）：未勾「日志读取」的站点不进同步舰队——
		// 日志 API 不在该站点的启用范围（勾选即能力面），游标与欠账保持
		// 原状，重新勾选后从既有游标续跑。
		if !models.ParseSiteModules(sites[i].Modules)[models.SiteModuleLogRead] {
			continue
		}
		var live int64
		if err := e.Orm.WithContext(ctx).Model(&models.SupplyKeyChannel{}).
			Where("site_id = ? AND newapi_channel_id IS NOT NULL AND abandoned = false AND remote_deleted = false AND state_read_status <> ?",
				sites[i].Id, models.StateReadDead).Count(&live).Error; err != nil {
			e.errorf("nasub key log live channels site=%d: %s", sites[i].Id, err)
			continue
		}
		if live > 0 {
			active = append(active, sites[i])
			continue
		}
		var cursor models.KeyLogCursor
		findErr := e.Orm.WithContext(ctx).First(&cursor, "site_id = ?", sites[i].Id).Error
		if errors.Is(findErr, gorm.ErrRecordNotFound) {
			active = append(active, sites[i])
			continue
		}
		if findErr != nil {
			e.errorf("nasub key log cursor site=%d: %s", sites[i].Id, findErr)
			continue
		}
		if cursor.StopAfter == 0 || cursor.CursorAt < cursor.StopAfter || cursor.BacklogFrom > 0 || cursor.NextPage > 0 || cursor.StoppedAt == 0 {
			active = append(active, sites[i])
		}
	}
	return active
}

// SyncSite 抄一个站点的增量窗口：无欠账读新段（[CursorAt−重叠, 本轮时钟]，
// 首轮从 24h 前起），有欠账先追旧段（[BacklogFrom−重叠, BacklogFrom]，窗
// 口向下宽出 24h 回看——稀疏欠账一轮追完）。无欠账的轮优先流式导出：按
// KeyLogStreamChunkSec 切段逐段抄（单连接 60s 封顶、一轮带时间预算，段间
// 进度实时落游标），部署不支持或答数对不上回退分页清单；有欠账的轮直接
// 分页清单（KeyLogPagesMax 页到顶就压欠账水位，下一轮接着追）——欠账的
// 低水位语义与流式分段的新数据游标是两个方向的边界，不混用。
func (e *KeyLogSync) SyncSite(ctx context.Context, site *models.Site, now int64) {
	box, err := requireMasterBox()
	if err != nil {
		return // 全局配置问题：每轮同样的日志不值得逐站点刷屏
	}
	// Seed only the key. A read failure must never be mistaken for a new site,
	// because that would replace an established cursor with a 24-hour window.
	if err := e.Orm.WithContext(ctx).Clauses(cursorOnConflict(e.Orm)).
		Create(&models.KeyLogCursor{SiteId: int64(site.Id)}).Error; err != nil {
		e.errorf("nasub key log cursor bootstrap site=%d: %s", site.Id, err)
		return
	}
	cursor, err := e.loadCursor(ctx, site.Id)
	if err != nil {
		e.errorf("nasub key log cursor read site=%d: %s", site.Id, err)
		return
	}
	activeChannels, terminalAt, err := e.logChannelWatermark(ctx, site.Id)
	if err != nil {
		e.recordCursor(ctx, site.Id, cursor.CursorAt, cursor.BacklogFrom, 0, "读渠道状态失败: "+err.Error(), now)
		return
	}
	if activeChannels > 0 {
		if cursor.StopAfter != 0 || cursor.StoppedAt != 0 {
			cursor.StopAfter, cursor.StoppedAt = 0, 0
			if err := e.Orm.WithContext(ctx).Model(&models.KeyLogCursor{}).Where("site_id = ?", site.Id).
				Updates(map[string]interface{}{"stop_after": 0, "stopped_at": 0}).Error; err != nil {
				// 清失败只记日志：下一轮 activeChannels>0 条件仍成立会重试，
				// 但不能无声——站点该恢复同步却每轮白抄时要有迹可循。
				e.errorf("nasub key log stop reset site=%d: %s", site.Id, err)
			}
		}
	} else {
		if cursor.StopAfter == 0 {
			if terminalAt <= 0 {
				terminalAt = now
			}
			cursor.StopAfter = terminalAt + KeyLogFinalDrainSec
			if err := e.Orm.WithContext(ctx).Model(&models.KeyLogCursor{}).Where("site_id = ?", site.Id).
				Update("stop_after", cursor.StopAfter).Error; err != nil {
				e.errorf("nasub key log stop checkpoint site=%d: %s", site.Id, err)
				return
			}
		}
		if now >= cursor.StopAfter && cursor.CursorAt >= cursor.StopAfter && cursor.BacklogFrom == 0 && cursor.NextPage == 0 {
			if cursor.StoppedAt == 0 {
				if err := e.Orm.WithContext(ctx).Model(&models.KeyLogCursor{}).Where("site_id = ?", site.Id).
					Update("stopped_at", now).Error; err != nil {
					// 落痕失败只记日志：本轮先退出，下一轮条件仍成立会补写。
					e.errorf("nasub key log stopped stamp site=%d: %s", site.Id, err)
				}
			}
			return
		}
	}
	// 限流/熔断让路也要落心跳：LastRunAt 停摆会被当成同步死亡（没有归属
	// 渠道的分支同款约定）——让路是「活着但歇着」，错误落痕让 UI 分得清。
	if !AllowLogSite(site.Id, time.Unix(now, 0)) {
		e.recordCursor(ctx, site.Id, cursor.CursorAt, cursor.BacklogFrom, 0, "限流/熔断让路，本轮跳过", now)
		return
	}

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
	if cursor.StopAfter > 0 && end > cursor.StopAfter {
		end = cursor.StopAfter
	}
	backlog := cursor.BacklogFrom
	if backlog > 0 {
		end = backlog
	}
	start := cursor.CursorAt
	if backlog > 0 || start <= 0 {
		start = end - models.KeyLogBackfillSec
	}
	start -= models.KeyLogOverlapSec
	if cursor.NextPage > 0 {
		start, end = cursor.PageStart, cursor.PageEnd
	}
	// 入库失败的落痕载体：丢行跟着游标走（见 rowFailures，批粒度计数）。
	fails := &rowFailures{}

	// 攒批入库器：行先按类型分桶进缓冲（见 logRowBatch），缓冲满就地整批
	// 落库，段/轮收尾由各收口先 flush 再推游标——先落盘再推进度。
	b := &logRowBatch{siteId: site.Id, keyOwner: keyOwner, fails: fails}

	// ingestRow 把一行路由进缓冲（类型分Route + 归属/时间复核 + 无 id 哈
	// 希顶替），返回落库错误（缓冲满的就地 flush）。消费（type=2）落用量
	// 明细，错误（type=5）落错误表——成功率的分母；其余类型（充值/管理/
	// 系统/退款）既不是用量也不是请求失败，丢弃。流式分段与分页两条路共
	// 用；实际入库行数记在 b.inserted，各收口收账。
	ingestRow := func(r newapi.LogRow) error {
		// 类型分Route：窗口查询带了 type=0（全类型），不复核的话，充值/
		// 管理行会冒充用量入库
		o, ok := owned[r.ChannelID]
		if !ok || r.CreatedAt <= 0 {
			return nil // 无归因或时间损坏的行：不入库
		}
		if r.ID <= 0 {
			// 无 id 的部署：content 哈希顶替幂等键（负数，与站点的正 id
			// 永不相撞）
			r.ID = contentHash(&r)
		}
		switch r.Type {
		case models.KeyLogConsume:
			b.consume = append(b.consume, ownedLogRow{row: r, owner: o})
		case models.KeyLogError:
			b.errors = append(b.errors, ownedLogRow{row: r, owner: o})
		default:
			return nil
		}
		if len(b.consume) >= keyLogBatchRows || len(b.errors) >= keyLogBatchRows {
			return e.batchFlush(ctx, b)
		}
		return nil
	}

	// ---- 欠账轮：直接分页清单（低水位追账见 syncByPages 收口）。 ----
	if backlog > 0 || cursor.NextPage > 0 {
		// 追账轮顺带抄新：旧段在追，新段整轮不碰会让密钥页明细滞后整个追
		// 账期——给新窗口也吃至多两页（只 ingest 不动游标：新窗口的正常收
		// 口仍归无欠账轮，重叠重读靠幂等主键去重）。翻页出错时缓冲里已抄
		// 的新行一并舍弃——游标没动，下一轮重读捞回，防丢代价=一轮延迟。
		if cursor.CursorAt > 0 {
			if err := e.pullNewWhileBacklog(ctx, client, cursor.CursorAt-models.KeyLogOverlapSec, now, ingestRow); err != nil {
				e.recordCursor(ctx, site.Id, cursor.CursorAt, cursor.BacklogFrom, b.inserted, composeCursorErr(fails, MaskClientErr(err)), now)
				return
			}
		}
		e.syncByPages(ctx, client, site, now, cursor, start, end, ingestRow, b)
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
	chunks := 0         // 本轮已发的段数：第一段吃轮首那次守门放行，其余段段过闸
	var lastChunkAt time.Time
	for chunkFrom < end {
		if time.Now().After(budget) {
			break // 本站点本轮预算用完：余段下轮接着抄（进度已在游标里）
		}
		// 段段过闸（首段免——轮首 allow 已放行）：整窗几十段的轮次曾在一秒
		// 内全数打出去，把「至少间隔 1s」的守门语义整个绕过。跳闸判堵用舰
		// 队时钟（可注入、测试冻结时钟不误伤），间隔用真实节奏睡够——睡不
		// 出空隙（熔断）或预算不够等到下一段，都收口，余段下轮接着来。
		if chunks > 0 {
			if LogSiteTripped(site.Id, time.Unix(now, 0)) {
				break
			}
			if gap := siteMinCallInterval - time.Since(lastChunkAt); gap > 0 {
				if time.Until(budget) < gap {
					break
				}
				time.Sleep(gap)
			}
		}
		chunkTo := chunkFrom + models.KeyLogStreamChunkSec
		if chunkTo > end {
			chunkTo = end
		}
		// 段级预算：单段连接本有 60s 封顶，会把轮预算击穿成 60s——段的
		// deadline 收到预算边界，挂死的段死在预算上，余段下轮接着来。
		if !e.renewLease() {
			return
		}
		callCtx, callCancel := context.WithTimeout(ctx, time.Until(budget))
		stat, serr := client.StreamLogs(callCtx, chunkFrom, chunkTo, func(r newapi.LogRow) error {
			return ingestRow(r) // 行进缓冲，缓冲满就地整批落库
		})
		callCancel()
		chunks++
		lastChunkAt = time.Now()
		if serr == nil && stat.Reported >= 0 && stat.Reported != stat.Lines {
			// 站点自称 N 行、实收 M 行：流被截/行被丢——本段不算数，回退
			// 分页清单把窗口重抄一遍（幂等键兜住已入库的行）。段内已抄到
			// 的行是真的，先落盘再回退。
			if err := e.batchFlush(ctx, b); err != nil {
				e.recordCursor(ctx, site.Id, max64(cursor.CursorAt, doneTo), cursor.BacklogFrom, b.inserted, composeCursorErr(fails, MaskClientErr(err)), now)
				return
			}
			fallToPage = true
			break
		}
		if serr == nil {
			// 先落批再推段界（先落盘再推进度）：没落成的段不算完成——崩溃
			// 丢的只是未落盘缓冲，下一轮从游标−重叠重读幂等去重
			if err := e.batchFlush(ctx, b); err != nil {
				ReportLogSite(site.Id, false, time.Unix(now, 0))
				e.recordCursor(ctx, site.Id, max64(cursor.CursorAt, doneTo), cursor.BacklogFrom, b.inserted, composeCursorErr(fails, MaskClientErr(err)), now)
				return
			}
			ReportLogSite(site.Id, true, time.Unix(now, 0)) // 段段 report：熔断看到真实节奏
			doneTo = chunkTo
			chunkFrom = chunkTo // 下一段从同一秒起：边界行两段各见一次，幂等去重
			continue
		}
		if errors.Is(serr, newapi.ErrExportUnsupported) {
			fallToPage = true
			break
		}
		// 其他失败（超时/5xx/断流）：已抄段不白抄——游标推到已完成段边
		// 界，段内已缓冲的行也先落盘（下一轮重叠重读幂等去重），落盘失败
		// 并入错误落痕。限流（429，带 RetryAfter）不算故障：不烧熔断信誉
		// （report true 复位计数），本轮收口，下一轮 180s 拍再试——限流是
		// 「太快了」，不是「站点坏了」。
		ReportLogSite(site.Id, rateLimitedErr(serr), time.Unix(now, 0))
		base := MaskClientErr(serr)
		if err := e.batchFlush(ctx, b); err != nil {
			if base == "" {
				base = MaskClientErr(err)
			} else {
				base += "; " + MaskClientErr(err)
			}
		}
		e.recordCursor(ctx, site.Id, max64(cursor.CursorAt, doneTo), cursor.BacklogFrom, b.inserted, composeCursorErr(fails, base), now)
		return
	}
	if !fallToPage {
		ReportLogSite(site.Id, true, time.Unix(now, 0))
		// 轮收尾先落批再推游标（先落盘再推进度）：正常走完的段在段界已
		// 落过，这里是预算/跳闸收口的兜底——游标只推过已落库的行
		if err := e.batchFlush(ctx, b); err != nil {
			e.recordCursor(ctx, site.Id, max64(cursor.CursorAt, doneTo), cursor.BacklogFrom, b.inserted, composeCursorErr(fails, MaskClientErr(err)), now)
			return
		}
		if chunkFrom >= end {
			// 全窗口抄完：游标推到窗口顶、欠账清零
			e.recordCursor(ctx, site.Id, max64(cursor.CursorAt, end), 0, b.inserted, composeCursorErr(fails, ""), now)
			return
		}
		// 预算内没抄完：游标推到已完成段边界，余段下一轮接着抄
		e.recordCursor(ctx, site.Id, max64(cursor.CursorAt, doneTo), cursor.BacklogFrom, b.inserted, composeCursorErr(fails, ""), now)
		return
	}

	// ---- 回退分页清单：窗口从流式中断处起（doneTo 以上已抄完，不重复
	// 造出一段左右各有边界的欠账；截流段已缓冲的行在上面已落盘）。 ----
	e.syncByPages(ctx, client, site, now, cursor, chunkFrom, end, ingestRow, b)
}

// backlogNewPages 是欠账轮顺带抄新的页数上限（每页 KeyLogPageSize 行）：
// 追账是欠账轮的主任务，新窗口每轮只吃一两页。
const backlogNewPages = 2

// pullNewWhileBacklog 欠账轮的新窗口顺带抄：[from, to] 只 ingest 不动游标
// ——「新数据抄到哪」的游标语义归无欠账轮收口，这里抄过的行下一轮重叠窗
// 重读由幂等主键去重；翻页出错即止（新窗口本轮抄不动就算了，别跟追账抢
// 预算，缓冲里已抄的新行随错误一并舍弃——下一轮重读捞回）。
func (e *KeyLogSync) pullNewWhileBacklog(ctx context.Context, client platform.SiteAPI,
	from, to int64, ingestRow func(newapi.LogRow) error) error {
	for page := 1; page <= backlogNewPages; page++ {
		if !e.renewLease() {
			return syncinfra.ErrLeaseLost
		}
		rows, total, err := client.LogPage(ctx, newapi.LogQuery{
			Type: newapi.LogTypeUnknown, Start: from, End: to,
			Page: page, PageSize: models.KeyLogPageSize,
		})
		if err != nil {
			return err
		}
		for i := range rows {
			if err := ingestRow(rows[i]); err != nil {
				return err
			}
		}
		if len(rows) < models.KeyLogPageSize || (total >= 0 && int64(page)*models.KeyLogPageSize >= total) {
			return nil
		}
	}
	return nil
}

// syncByPages 分页清单抄窗口 [start, end]（新在前，KeyLogPagesMax 页到顶
// 就收口）：欠账追账与新数据的流式回退共用。start 由调用方给：追账轮 =
// 窗口底（24h 回看），流式回退轮 = 流式中断处。
func (e *KeyLogSync) syncByPages(ctx context.Context, client platform.SiteAPI, site *models.Site, now int64,
	cursor models.KeyLogCursor, start, end int64, ingestRow func(newapi.LogRow) error, b *logRowBatch) {
	backlog := cursor.BacklogFrom
	fails := b.fails
	// 流式已完成的段边界：追账轮没有流式进度记 0；回退轮的调用方把窗口
	// 起点设在流式中断处（已抄段 [窗口底, start) 全部入库），折进游标取
	// 大——分页中途报错时流式已抄的段不白抄。
	doneTo := int64(0)
	if backlog == 0 {
		doneTo = start
	}
	pageOldest := int64(0) // 本轮分页读到的最早时刻（欠账低水位的候选）
	more := false
	firstPage := max(1, cursor.NextPage)
	nextPage := firstPage
	for page := firstPage; page < firstPage+models.KeyLogPagesMax; page++ {
		if !e.renewLease() {
			e.recordCursor(ctx, site.Id, max64(cursor.CursorAt, doneTo), cursor.BacklogFrom, b.inserted,
				composeCursorErr(fails, syncinfra.ErrLeaseLost.Error()), now)
			return
		}
		rows, total, err := client.LogPage(ctx, newapi.LogQuery{
			Type: newapi.LogTypeUnknown, Start: start, End: end,
			Page: page, PageSize: models.KeyLogPageSize,
		})
		ReportLogSite(site.Id, err == nil || rateLimitedErr(err), time.Unix(now, 0))
		if err != nil {
			e.recordCursor(ctx, site.Id, max64(cursor.CursorAt, doneTo), cursor.BacklogFrom, b.inserted, composeCursorErr(fails, MaskClientErr(err)), now)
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
			if ingestErr := ingestRow(rows[i]); ingestErr != nil {
				e.recordCursor(ctx, site.Id, max64(cursor.CursorAt, doneTo), cursor.BacklogFrom, b.inserted,
					composeCursorErr(fails, MaskClientErr(ingestErr)), now)
				return
			}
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
		nextPage = page + 1
	}
	// 页窗收尾先落批再收口（先落盘再推进度）：落库失败按错误收口——游标
	// 停在本轮已确认的边界，已读未落库的行下一轮从游标−重叠重读。
	if err := e.batchFlush(ctx, b); err != nil {
		e.recordCursor(ctx, site.Id, max64(cursor.CursorAt, doneTo), cursor.BacklogFrom, b.inserted,
			composeCursorErr(fails, MaskClientErr(err)), now)
		return
	}
	// 状态收口：无欠账 = CursorAt 推进到本轮时钟；有欠账 = BacklogFrom 压
	// 到最早读到的时刻（无欠账的轮先立欠账——旧段留给后续轮追）。
	newCursor := cursor.CursorAt
	newBacklog := int64(0)
	if backlog > 0 {
		// 追账轮：新数据上界不动
		if more {
			if pageOldest > 0 {
				newBacklog = pageOldest
			} else {
				// 整轮没有一条可信时间戳（CreatedAt<=0 的损坏行）：欠账原
				// 地不动，下一轮同窗重读由幂等主键去重——清零会让更旧的页
				// 永远没人追（静默丢数据）。
				newBacklog = cursor.BacklogFrom
			}
		}
	} else {
		newCursor = end
		if more {
			if pageOldest > 0 {
				newBacklog = pageOldest
			} else {
				// 同上：还有更旧的页没读完、又没有可信时间戳可压水位——
				// 退回本轮窗口下沿立欠账，下一轮从那里接着追。
				newBacklog = start
			}
		}
	}
	progress := models.KeyLogCursor{}
	if more {
		progress.PageStart, progress.PageEnd, progress.NextPage = start, end, nextPage
	} else {
		// 窗口读完：显式清翻页断点（0 值也要写库）——断点残留会把下一轮
		// 钉回旧分页窗（start/end 复用 PageStart/PageEnd），无欠账收口把
		// CursorAt 回退到 page_end 并永久卡死，新数据只剩顺带抄新的两页
		// 在救（每轮最新 200 行，其余永久漏）。
		progress.PageStart, progress.PageEnd, progress.NextPage = 0, 0, 0
	}
	e.recordCursor(ctx, site.Id, max64(newCursor, doneTo), newBacklog, b.inserted, composeCursorErr(fails, ""), now, progress)
}

// batchFlush 把缓冲整批落库：两张表各自一次 CreateInBatches（一次 DB 往
// 返写整批），失败计入 rowFailures（批粒度落痕）、错误上抛由调用方按窗
// 口错误收口——游标停在没落成这批之前的边界，行下一轮从游标−重叠重读。
// 落库成功的行数累计进 b.inserted（各收口收账）；失败后缓冲清空，重读
// 时幂等主键兜住已入库的行。
func (e *KeyLogSync) batchFlush(ctx context.Context, b *logRowBatch) error {
	var firstErr error
	if len(b.consume) > 0 {
		n, err := e.insertConsumeRows(ctx, b)
		if err != nil {
			b.fails.addBatch(int64(len(b.consume)), err)
			firstErr = err
		}
		b.inserted += n
		b.consume = b.consume[:0]
	}
	if len(b.errors) > 0 {
		n, err := e.insertErrorRows(ctx, b)
		if err != nil {
			b.fails.addBatch(int64(len(b.errors)), err)
			if firstErr == nil {
				firstErr = err
			}
		}
		b.inserted += n
		b.errors = b.errors[:0]
	}
	return firstErr
}

// keyLogOnConflict 幂等冲突子句：MySQL 的 OnConflict DoNothing 渲染成
// INSERT IGNORE——把截断等一切错误吞成警告静默丢行；换成原值自写的
// ON DUPLICATE KEY UPDATE：重复照旧静默（影响行数 0），其余错误照常上
// 抛。其余方言（测试 sqlite）的 DoNothing 本就是 ON CONFLICT DO
// NOTHING，无此问题。逐行版与整批版共用同一份口径。
func keyLogOnConflict(orm *gorm.DB) clause.OnConflict {
	if orm.Dialector.Name() == "mysql" {
		return clause.OnConflict{
			Columns:   []clause.Column{{Name: "site_id"}, {Name: "log_id"}, {Name: "created_at"}},
			DoUpdates: clause.Assignments(map[string]interface{}{"log_id": gorm.Expr("log_id")}),
		}
	}
	return clause.OnConflict{DoNothing: true}
}

// cursorOnConflict 游标播种（只插主键行）的幂等冲突子句：与 keyLogOnConflict
// 同一理由——MySQL 的 DoNothing 渲染成 INSERT IGNORE，会把截断等一切错误
// 吞成警告静默丢错；换成原值自写的 ON DUPLICATE KEY UPDATE，重复照旧静默，
// 其余错误照常上抛。行里只有主键 + 默认值，风险本来就低，这里统一口径。
func cursorOnConflict(orm *gorm.DB) clause.OnConflict {
	if orm.Dialector.Name() == "mysql" {
		return clause.OnConflict{
			Columns:   []clause.Column{{Name: "site_id"}},
			DoUpdates: clause.Assignments(map[string]interface{}{"site_id": gorm.Expr("site_id")}),
		}
	}
	return clause.OnConflict{DoNothing: true}
}

// insertConsumeRows 消费明细整批入库：行内字段与逐行版完全一致（幂等键
// site_id+log_id+created_at）。返回实际入库行数（重复跳过不计）与错误
// ——错误与「重复跳过」是两回事：前者由调用方累计进游标落痕，后者是去
// 重的常态。
func (e *KeyLogSync) insertConsumeRows(ctx context.Context, b *logRowBatch) (int64, error) {
	rows := make([]models.KeyRequestLog, len(b.consume))
	for i := range b.consume {
		r := &b.consume[i].row
		o := b.consume[i].owner
		rows[i] = models.KeyRequestLog{
			SiteId:           int64(b.siteId),
			LogId:            r.ID,
			CreatedAt:        r.CreatedAt,
			IngestedAt:       e.now(),
			SupplyKeyId:      o.supplyKeyId,
			ChannelRowId:     o.channelRowId,
			NewapiChannelId:  r.ChannelID,
			OwnerUserId:      b.keyOwner[o.supplyKeyId],
			ModelName:        clipModelName(r.ModelName),
			PromptTokens:     r.PromptTokens,
			CompletionTokens: r.CompletionTokens,
			Quota:            r.Quota,
			UseTime:          r.UseTime,
		}
	}
	res := e.Orm.WithContext(ctx).Clauses(keyLogOnConflict(e.Orm)).
		CreateInBatches(&rows, keyLogBatchRows)
	if res.Error != nil {
		e.errorf("nasub key log batch insert site=%d rows=%d: %s", b.siteId, len(rows), res.Error)
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// insertErrorRows 请求错误整批入库（与消费日志同一份幂等键与去重口径）：
// Content 先打码再收列宽——站点文案可能引用密钥，落库前过 MaskKeys。
// 返回实际入库行数（重复跳过不计）与错误。
func (e *KeyLogSync) insertErrorRows(ctx context.Context, b *logRowBatch) (int64, error) {
	rows := make([]models.KeyErrorLog, len(b.errors))
	for i := range b.errors {
		r := &b.errors[i].row
		o := b.errors[i].owner
		rows[i] = models.KeyErrorLog{
			SiteId:          int64(b.siteId),
			LogId:           r.ID,
			CreatedAt:       r.CreatedAt,
			IngestedAt:      e.now(),
			SupplyKeyId:     o.supplyKeyId,
			ChannelRowId:    o.channelRowId,
			NewapiChannelId: r.ChannelID,
			OwnerUserId:     b.keyOwner[o.supplyKeyId],
			ModelName:       clipModelName(r.ModelName),
			Content:         clipErr(newapi.MaskKeys(r.Content)),
			UseTime:         r.UseTime,
		}
	}
	res := e.Orm.WithContext(ctx).Clauses(keyLogOnConflict(e.Orm)).
		CreateInBatches(&rows, keyLogBatchRows)
	if res.Error != nil {
		e.errorf("nasub key error log batch insert site=%d rows=%d: %s", b.siteId, len(rows), res.Error)
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// rowFailures 累计一轮里的入库失败（攒批后按批粒度计数——一整批一起
// 落库，失败也是一整批一起失败）。insert 的错误（DB 抖动/死锁/约束）曾
// 只进进程日志——游标无痕越过丢失行，账面永久短一块（对账窗外连 diff
// 都不会有）。计数与首错跟着游标落 last_error，丢行从无痕变成看得见；
// 捞回用站点日志回补（从失败批的时刻压水位重读，幂等键兜住已入库的
// 行）。游标照常推进：失败批大多是瞬时的 DB 故障，靠重读与回补收口，
// 而不是让一批坏数据把整支舰队卡死。
type rowFailures struct {
	count int64
	first error
}

// addBatch 批粒度落痕：整批落库失败时按批行数计数（首错同记）。
func (f *rowFailures) addBatch(rows int64, err error) {
	if f == nil || err == nil || rows <= 0 {
		return
	}
	f.count += rows
	if f.first == nil {
		f.first = err
	}
}

// note 组装游标落痕文案；没有失败返回空串（不占 last_error）。
func (f *rowFailures) note() string {
	if f == nil || f.count == 0 {
		return ""
	}
	return fmt.Sprintf("入库失败 %d 行（首错: %v），可用站点日志回补重捞", f.count, f.first)
}

// composeCursorErr 把失败落痕拼进游标的 last_error（base 是本轮既有的窗
// 口级错误，两者都有时分号相连；recordCursor 收口前还有 clipErr 兜列宽）。
func composeCursorErr(f *rowFailures, base string) string {
	note := f.note()
	if note == "" {
		return base
	}
	if base == "" {
		return note
	}
	return base + "; " + note
}

// loadCursor 读站点游标；没有行 = 从未同步（CursorAt 0，调用方按回看窗算）。
func (e *KeyLogSync) loadCursor(ctx context.Context, siteId int) (models.KeyLogCursor, error) {
	var row models.KeyLogCursor
	if err := e.Orm.WithContext(ctx).First(&row, "site_id = ?", siteId).Error; err != nil {
		return models.KeyLogCursor{}, err
	}
	return row, nil
}

// recordCursor 游标回写（upsert）：状态与数据同行落库，崩溃重读不跳段。
func (e *KeyLogSync) recordCursor(ctx context.Context, siteId int, cursorAt, backlogFrom, rows int64, lastErr string, now int64, progress ...models.KeyLogCursor) {
	query := e.Orm.WithContext(ctx).Model(&models.KeyLogCursor{}).Where("site_id = ?", siteId)
	if e.lease != nil {
		query = query.Where("EXISTS (SELECT 1 FROM nasub_worker_lease WHERE id = ? AND holder = ? AND held_until >= ?)",
			e.lease.Slot(), e.lease.Holder(), e.now())
	}
	updates := map[string]interface{}{
		"cursor_at": cursorAt, "backlog_from": backlogFrom,
		"last_run_at": now, "last_rows": rows, "last_error": clipErr(lastErr),
	}
	if len(progress) > 0 {
		updates["page_start"], updates["page_end"], updates["next_page"] = progress[0].PageStart, progress[0].PageEnd, progress[0].NextPage
	}
	res := query.Updates(updates)
	if res.Error != nil {
		e.errorf("nasub key log cursor site=%d: %s", siteId, res.Error)
		return
	}
	if res.RowsAffected == 0 {
		// MySQL may report no changed rows for an idempotent update. Read back
		// both the checkpoint and the live lease before treating it as a loss.
		var current models.KeyLogCursor
		verify := e.Orm.WithContext(ctx).Where("site_id = ? AND cursor_at = ? AND backlog_from = ? AND last_run_at = ? AND last_rows = ? AND last_error = ?",
			siteId, cursorAt, backlogFrom, now, rows, clipErr(lastErr))
		if len(progress) > 0 {
			verify = verify.Where("page_start = ? AND page_end = ? AND next_page = ?", progress[0].PageStart, progress[0].PageEnd, progress[0].NextPage)
		}
		if e.lease != nil {
			verify = verify.Where("EXISTS (SELECT 1 FROM nasub_worker_lease WHERE id = ? AND holder = ? AND held_until >= ?)",
				e.lease.Slot(), e.lease.Holder(), e.now())
		}
		if err := verify.First(&current).Error; err == nil {
			return
		}
		e.errorf("nasub key log cursor site=%d: update was fenced or cursor row disappeared", siteId)
	}
}

func (e *KeyLogSync) renewLease() bool {
	return e.lease == nil || e.lease.Renew(e.now())
}

// prune 删过期段（保留期外整段丢弃——日志只插不改，没有软删）。消费明细
// 与错误明细同窗同保留期，一起清。MySQL 分批删（无界 DELETE 是小时级长
// 事务）；其余方言（测试 sqlite）一条删完。
func (e *KeyLogSync) prune(ctx context.Context, now int64) {
	cutoff := now - models.KeyLogRetentionSec
	if e.Orm.Dialector.Name() != "mysql" {
		if err := e.Orm.WithContext(ctx).
			Where("ingested_at < ?", cutoff).
			Delete(&models.KeyRequestLog{}).Error; err != nil {
			e.errorf("nasub key log prune: %s", err)
		}
		if err := e.Orm.WithContext(ctx).
			Where("ingested_at < ?", cutoff).
			Delete(&models.KeyErrorLog{}).Error; err != nil {
			e.errorf("nasub key error log prune: %s", err)
		}
		return
	}
	for _, model := range []interface{}{&models.KeyRequestLog{}, &models.KeyErrorLog{}} {
		for {
			res := e.Orm.WithContext(ctx).
				Where("ingested_at < ?", cutoff).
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

// logChannelWatermark reports whether any channel can still produce logs and
// the latest terminal transition timestamp used to bound the final drain.
func (e *KeyLogSync) logChannelWatermark(ctx context.Context, siteId int) (int64, int64, error) {
	var rows []models.SupplyKeyChannel
	if err := e.Orm.WithContext(ctx).
		Where("site_id = ? AND newapi_channel_id IS NOT NULL", siteId).
		Find(&rows).Error; err != nil {
		return 0, 0, err
	}
	var live int64
	var terminalAt int64
	for i := range rows {
		row := rows[i]
		if !row.Abandoned && !row.RemoteDeleted && row.StateReadStatus != models.StateReadDead {
			live++
			continue
		}
		at := row.StateReadChangedAt
		if row.UpdatedAt.Unix() > at {
			at = row.UpdatedAt.Unix()
		}
		if at > terminalAt {
			terminalAt = at
		}
	}
	return live, terminalAt, nil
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

// rateLimited 限流无害化判定：站点 429（带 RetryAfter）是「太快了」不是
// 「坏了」——report 按成功计（不烧熔断信誉），重试节奏交给 180s 轮拍与守
// 门最小间隔兜底。
func rateLimitedErr(err error) bool {
	var rle *newapi.RateLimitedError
	return errors.As(err, &rle)
}

// contentHash 无 id 行的幂等键顶替：对站点日志的完整稳定字段做 SHA-256，
// 取低 63 位并映射到负数（与站点正 id 不相撞）。完整字段避免同一秒、同
// 模型、同内容但不同渠道/类型/Token 明细误合并；有限宽度仍保留极低碰撞
// 概率，站点如果能提供原始日志 ID 应优先使用原始 ID。
func contentHash(r *newapi.LogRow) int64 {
	var raw bytes.Buffer
	putInt := func(v int64) {
		var buf [8]byte
		binary.BigEndian.PutUint64(buf[:], uint64(v))
		_, _ = raw.Write(buf[:])
	}
	putString := func(v string) {
		putInt(int64(len(v)))
		_, _ = raw.WriteString(v)
	}
	putInt(r.CreatedAt)
	putInt(int64(r.Type))
	putInt(int64(r.ChannelID))
	putInt(r.Quota)
	putInt(r.PromptTokens)
	putInt(r.CompletionTokens)
	putInt(r.UseTime)
	if r.IsStream {
		putInt(1)
	} else {
		putInt(0)
	}
	putString(r.ModelName)
	putString(r.TokenName)
	putString(r.Content)
	sum := sha256.Sum256(raw.Bytes())
	value := binary.BigEndian.Uint64(sum[:8]) & (uint64(1<<63) - 1)
	return -int64(value) - 1
}

// clipModelName 模型名收列宽（128 字符列）。
func clipModelName(s string) string {
	r := []rune(s)
	if len(r) > 128 {
		return string(r[:128])
	}
	return s
}
