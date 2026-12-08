package worker

import (
	"context"
	"log"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/newapi"
)

// 每日出账的节奏：每天 UTC 00:05 跑一轮，给有增量的上传批次落前一天的
// 未结算账单（service.FreezeDailyBills——节奏在这里，账目逻辑在 service）。
// 单写者锁保证多副本只有 writer 会跑；一轮的台账（nasub_settle_run）按账单
// 日唯一，幂等由 (supply_id, bill_date) 唯一索引与主表出账水位兜底，错过
// 00:05 的重启在启动轮追上（追赶不做按日插值：一条账单覆盖实际跨度）。
// 窗口硬边界：00:05 的常规轮预算封到当天 UTC 00:30（roundBudget）。sweep
// 与冻结同轮且 sweep 在前：正常量级几分钟读空窗口、冻结紧随，远早于墙收
// 工；积压天 sweep 读到 00:25（墙 − freezeReserve——不再卡老的 3 分钟盒，
// 积压多大都读满窗口），冻结用预留收尾。00:30 后仍未完（数据量真超出容量）
// 按 dailyRetry（2 分钟）当天续跑——绝不推迟到第二天、绝不丢增量，超窗由
// settleDeadlineHits 计数可见。租约易主即证明旧写者已死，running 的台账
// 行被立即接管、从游标继续。

// dailyBillAt is the UTC wall-clock the daily round fires at.
var dailyBillAt = time.Date(0, 1, 1, 0, 5, 0, 0, time.UTC)

// dailyRetry is how soon a failed or cut round is tried again (the round
// resumes from its ledger cursor, so a retry costs only what was not
// committed). Two minutes keeps the day's billing inside its 00:05–00:30
// window even after a few failed attempts.
const dailyRetry = 2 * time.Minute

// settleRetryWarn is how many freeze rounds may fail in a row between two
// WARN lines naming it: the retry itself is quiet by design (one line per
// round), a run of them is a day's bills not getting frozen.
const settleRetryWarn = 5

// dailyDeadline is the UTC wall-clock a day's billing must be done by.
var dailyDeadline = time.Date(0, 1, 1, 0, 30, 0, 0, time.UTC)

// roundBudgetMax is the largest budget a round may take. The scheduled
// 00:05 round never gets more than this anyway: its window to UTC 00:30 is
// exactly 25 minutes.
const roundBudgetMax = 25 * time.Minute

// afterWindowBudget bounds a catch-up round that starts past the day's
// 00:30 wall (a failed or cut round resuming): still bounded so a stalled
// round cannot hold the writer's other jobs hostage, but long enough to
// finish the remaining chunks instead of re-looping forever.
const afterWindowBudget = 10 * time.Minute

// roundBudget answers the time one round starting at now may take: the
// time left to the day's 00:30 UTC wall while the wall is ahead (the
// scheduled 00:05 round therefore ends at 00:30 at the latest), and
// afterWindowBudget once past it.
func roundBudget(now time.Time) time.Duration {
	wall := time.Date(now.Year(), now.Month(), now.Day(),
		dailyDeadline.Hour(), dailyDeadline.Minute(), 0, 0, time.UTC)
	if now.Before(wall) {
		return wall.Sub(now)
	}
	return afterWindowBudget
}

// nextDailyBill answers the next UTC 00:05 strictly after now.
func nextDailyBill(now time.Time) time.Time {
	next := time.Date(now.Year(), now.Month(), now.Day(),
		dailyBillAt.Hour(), dailyBillAt.Minute(), 0, 0, time.UTC)
	if !next.After(now) {
		next = next.Add(24 * time.Hour)
	}
	return next
}

// nextRoundAt answers when the loop should wake: the scheduled UTC 00:05, or
// sooner while a failed round is waiting for its retry.
func nextRoundAt(now, retryAt time.Time) time.Time {
	next := nextDailyBill(now)
	if !retryAt.IsZero() && retryAt.Before(next) {
		return retryAt
	}
	return next
}

// dailyLoop runs one freeze round a day at UTC 00:05; the first round fires
// immediately so a restarted writer catches up instead of waiting a day. A
// round that fails is retried every dailyRetry until it goes through. The
// sweeps of the recently closed bill checks (below) run once per day, ahead
// of the day's first round, so the freeze reads the final figures.
func dailyLoop(ctx context.Context, orm *gorm.DB, pusher *Pusher) {
	var retryAt time.Time
	var sweeps daySweeps
	failed := 0 // freeze rounds failed in a row
	round := func() {
		startedAt := time.Now()
		rctx, cancel := context.WithTimeout(ctx, roundBudget(startedAt))
		defer cancel()
		if sweeps.due(startedAt) {
			if !sweepBeforeFreeze(rctx, orm, pusher) {
				retryAt = time.Now().Add(dailyRetry)
				return
			}
			sweeps.done(startedAt)
		}
		n, err := service.FreezeDailyBills(rctx, orm)
		if err != nil {
			if rctx.Err() == context.DeadlineExceeded {
				settleDeadlineHits.Inc()
				log.Printf("WARN nasub daily bills: round cut at its %s wall after %s, the ledger cursor resumes it in %s",
					dailyDeadline.Format("15:04"), time.Since(startedAt).Round(time.Second), dailyRetry)
			}
			log.Printf("nasub daily bills: %v (retrying in %s)", err, dailyRetry)
			// 重试不设上限（当天账当天尽力），所以「重试了多少轮」得是看得见的
			// 数字：计数器常驻，连着失败每 settleRetryWarn 轮点一次名。
			failed++
			settleRetries.Inc()
			if failed%settleRetryWarn == 0 {
				log.Printf("WARN nasub daily bills: %d rounds have failed in a row — the day's bills are not frozen yet", failed)
			}
			retryAt = time.Now().Add(dailyRetry)
			return
		}
		failed, retryAt = 0, time.Time{}
		if n > 0 {
			log.Printf("nasub daily bills: %d rows frozen", n)
		}
		// 漂移对账（补偿闭环的检测端，service.BillDrift）：冻结成功后读一次
		// 读数-账面缺口，仪表常驻、有缺口才告警。只读一查，跟随本轮剩余预算。
		if batches, quota, usd, derr := service.BillDrift(rctx, orm); derr != nil {
			log.Printf("nasub bill drift: %v", derr)
		} else {
			billDriftBatches.Set(float64(batches))
			billDriftQuota.Set(quota)
			if quota > 0 {
				log.Printf("WARN nasub bill drift: %d batches below their billing watermark, %.6f quota (≈$%.4f) unbilled pending recovery",
					batches, quota, usd)
			}
		}
	}
	round() // catch up before the first wait
	for ctx.Err() == nil {
		sleepCtx(ctx, time.Until(nextRoundAt(time.Now(), retryAt)))
		if ctx.Err() != nil {
			return
		}
		round()
	}
}

// daySweeps remembers the UTC day whose closed checks were swept. A freeze
// that keeps failing — a deterministic conflict, a round cut at its wall —
// is retried every two minutes, and each retry used to sweep again: the
// rows a sweep reads are due again by then, so the whole 48-hour window was
// asked of the sites once per retry, for figures the next day's sweep folds
// in anyway, out of the read budget the targeted and realtime reads need.
type daySweeps struct{ day string }

// due reports whether the round starting at now still owes the day its sweep.
func (d *daySweeps) due(now time.Time) bool { return d.day != now.Format("2006-01-02") }

// done marks the day of now as swept.
func (d *daySweeps) done(now time.Time) { d.day = now.Format("2006-01-02") }

// sweepBeforeFreeze runs the passes the freeze reads the final figures
// through and answers whether they went through. 核对行补登记先行：sweep 只
// 扫已有的核对行，applyStatus「先改缓存后登记」的崩溃洞要在这里补上，晚到
// 的尾款才进得了快照列。DB-only，失败按出账失败的同一节奏重试。
func sweepBeforeFreeze(ctx context.Context, orm *gorm.DB, pusher *Pusher) bool {
	n, err := channels.BackfillDisabledBillChecks(ctx, orm, billSweepWindow)
	if err != nil {
		log.Printf("nasub daily bills: backfill bill checks: %v (retrying in %s)", err, dailyRetry)
		return false
	}
	if n > 0 {
		log.Printf("nasub daily bills: backfilled %d bill check rows", n)
	}
	if pusher != nil {
		pusher.sweepRecentBillChecks(ctx)
		// 终身兜底（3 天一次的节奏，见 sweepLifetimeBillChecks）：48h 窗外的
		// 迟到尾款唯一还在动的自动路径。
		pusher.sweepLifetimeBillChecks(ctx)
	}
	return true
}

// billSweepWindow 是兜底复核窗口：账单核对关闭后 48h 内，每日冻结前把站点
// log-stat 的最新值重读一遍并只向前折叠——20 分钟观察窗用尽之后的迟到入账
// （长流式请求在禁用后很久才结算）在当日冻结前落到缓存，账单自然吸收。
// 读失败/站点不可达静默跳过：明天再来，快照列不会因失败而回退。
const billSweepWindow = 48 * time.Hour

// billSweepPage 是一页候选的条数：整趟按「最久没复核」翻页，能读的读空为
// 止。旧实现一条 100 的硬上限，持续高停用量的日子里排在第 101 位之后
// 的迟到入账永远不会被补读——账单少记且无任何信号。
const billSweepPage = 100

// freezeReserve 是 sweep 必须给随后的冻结留出的整轮余量：sweep 读到墙根会
// 把冻结挤进重试轮，白白多绕一天。
const freezeReserve = 5 * time.Minute

// billSweepBudget 是一趟 sweep 时间盒的保底值。盒的本体是「整轮剩余预算 −
// freezeReserve」——常规轮里 sweep 因此一直读到 00:25，积压多大都当天读空
// 窗口，不再被 3 分钟截住把尾巴留给明天。保底只服务于过墙后的短补跑轮：
// 那种轮剩余小，按剩余算不出有意义的盒。
const billSweepBudget = 3 * time.Minute

// sweepBox answers the context one sweep pass runs under: the round's
// remaining budget minus freezeReserve, floored at billSweepBudget while
// the remaining budget covers it — 常规轮里 sweep 因此一直读到 00:25（墙
// 00:30 − 预留 5 分钟），积压多大都当天读空窗口；过墙的短补跑轮退到保底
// 盒。没有 deadline 的裸上下文（测试）原样放行。
func sweepBox(ctx context.Context) (context.Context, context.CancelFunc) {
	deadline, ok := ctx.Deadline()
	if !ok {
		return context.WithCancel(ctx)
	}
	remaining := time.Until(deadline)
	box := remaining - freezeReserve
	if remaining < billSweepBudget {
		box = remaining // 剩余不足保底：整个剩余给 sweep（与裸装配同口径）
	} else if box < billSweepBudget {
		box = billSweepBudget
	}
	if box < 0 {
		box = 0
	}
	return context.WithTimeout(ctx, box)
}

// billSweepLag is how much older than the rows that were read a row the sweep
// had to leave behind is stamped: the next run reaches it first. Stamped
// alike, a run that every day reads as many rows as its budget allows would
// read the same front rows every day and the ones behind them never.
const billSweepLag = channels.BillCheckEvery / 2

// sweepRecentBillChecks re-reads the watched bills closed inside the window
// and folds the current figures forward (WriteWatchedBill is only-forward, so
// a sweep can never regress a snapshot). 禁用渠道的常规刷新在观察窗后被
// StaleDisabledIDs 跳过——这里是它们的账面数字唯一仍在动的自动路径。
//
// 顺序是最久没复核的先来（SweepableBillChecks）：读过的行盖上这次的时
// 刻，排到队尾。窗口里的行比一趟的时间盒读得完的多时，每一趟接上一趟
// 往后读，没有哪一行等到滚出窗口也没轮到。
func (p *Pusher) sweepRecentBillChecks(ctx context.Context) {
	ctx, cancel := sweepBox(ctx)
	defer cancel()
	now := time.Now()
	// 资格线只取一次：这一趟里盖的戳都晚于它，同一趟不会把读过的行再读一遍。
	sweptBefore := now.Add(-channels.BillCheckEvery)
	p.sweepBillChecks(ctx, "", func(ctx context.Context) []models.BillCheck {
		return channels.SweepableBillChecks(ctx, p.DB, now.Add(-billSweepWindow).Unix(), sweptBefore, billSweepPage)
	})
}

// sweepBillChecks is one bounded sweep pass — the body the recent-window pass
// and the lifetime pass share. It pages the candidates page answers (least
// recently swept first, one page after another until the box ends), re-reads
// each row's bill on its site and folds the figure forward, then stamps what
// it got through (markSwept). name tells the passes apart in the logs.
//
// 每一笔都走统一读预算（站点限速、代理出口、429 冷却一并生效——原来直打
// 站点，绕过了自己的护栏契约）。预算没回来的池**只跳过它自己的行**：一个
// 池干涸就整趟中止会让别的池一条都扫不到。被跳过的行盖了戳、明天仍在窗口
// 内，计入 nasub_bill_sweep_left_total 让缺口可见。无预算的裸装配（测试）
// 与读路径的兜底一致：放行。
func (p *Pusher) sweepBillChecks(ctx context.Context, name string, page func(ctx context.Context) []models.BillCheck) {
	// 日志前缀沿用旧的：recent 不带后缀，终身兜底带 (lifetime)。
	sweep := "nasub bill sweep"
	if name != "" {
		sweep = "nasub bill sweep(" + name + ")"
	}
	gated := p.Budget != nil || p.stateRate.limit > 0
	dry := map[int64]bool{} // 本趟预算没回来的池：余下的行不再逐行去等
	swept, total, left := 0, 0, 0
	for ctx.Err() == nil {
		rows := page(ctx)
		if len(rows) == 0 {
			break
		}
		total += len(rows)
		read := make([]int, 0, len(rows))     // 这一页读到了的
		deferred := make([]int, 0, len(rows)) // 这一页没读成的（池不可用或预算没回来、读失败）
		for _, row := range rows {
			if ctx.Err() != nil {
				break
			}
			pool := poolOf(p.Pools(), row.PoolId)
			if pool == nil || pool.Reason != "" || pool.API == nil || dry[pool.ID] {
				left++
				billSweepLeft.WithLabelValues(poolLabel(row.PoolId)).Inc()
				deferred = append(deferred, row.Id)
				continue
			}
			rctx, slot := ctx, 0
			if gated {
				var ok bool
				rctx, slot, ok = p.takeReadWait(ctx, pool.ID, smoothWaitCap)
				if !ok {
					dry[pool.ID] = true
					left++
					billSweepLeft.WithLabelValues(poolLabel(pool.ID)).Inc()
					deferred = append(deferred, row.Id)
					continue
				}
			}
			stat, err := pool.API.LogStat(rctx, row.NewApiId, newapi.LogQuery{})
			if err != nil {
				p.noteUpstreamErr(pool.ID, slot, err)
				deferred = append(deferred, row.Id)
				continue
			}
			read = append(read, row.Id)
			if channels.WriteWatchedBill(ctx, p.DB, p.Pools(), row.PoolId, row.ChannelId, stat.Quota, p.Fence) {
				p.invalidateSnap(row.ChannelId)
				swept++
			}
		}
		p.markSwept(ctx, read, deferred)
	}
	if ctx.Err() != nil {
		log.Printf("WARN %s: cut at the time box after %d rows", sweep, total)
	}
	log.Printf("%s: %d/%d watched bills refreshed, %d left", sweep, swept, total, left)
}

// ── 终身兜底 sweep：48h 窗外迟到的尾款 ─────────────────────────────
//
// 每日 sweep 只复核 48h 窗口内关闭的核对行；更晚的迟到入账（长流式请求在
// 禁用后数天才结算）落在窗外，而停用渠道的常规刷新被 StaleDisabledIDs 跳
// 过——那里曾是「少收且无信号」的唯一路径。终身兜底按 3 天一次的节奏重读
// 3 天没被任何 sweep 复核过的关闭行（读数只向前，无增长只是空转一行），
// 最久未复核优先、时间盒有界——行数随年月增长也自收敛。放在 recent sweep
// 之后：48h 窗内的直接影响当日账单，窗外的兜底其次；墙根（冻结预留）不够
// 时本轮跳过，下一轮节奏仍在。

// lifetimeSweepEvery 是终身兜底的节奏线：关闭的核对行 3 天没被任何 sweep
// 盖过戳的，本轮重读。
const lifetimeSweepEvery = 3 * 24 * time.Hour

// lifetimeSweepPage 是一页候选的条数。
const lifetimeSweepPage = 100

// sweepLifetimeBillChecks runs one bounded lifetime pass. 盒从本轮剩余里取
// 固定 billSweepBudget，且只在冻结预留之外还有富余时才跑——recent 与冻结
// 优先于兜底。
func (p *Pusher) sweepLifetimeBillChecks(ctx context.Context) {
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= freezeReserve+billSweepBudget {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, billSweepBudget)
	defer cancel()
	dueBefore := time.Now().Add(-lifetimeSweepEvery).Unix()
	p.sweepBillChecks(ctx, "lifetime", func(ctx context.Context) []models.BillCheck {
		return channels.LifetimeBillChecks(ctx, p.DB, dueBefore, lifetimeSweepPage)
	})
}

// markSwept stamps the rows this run got through — read ones as swept now,
// deferred ones as swept billSweepLag earlier — cut short or not: the next
// run starts behind them, so a run cut at its time box every day still
// advances through the window, and rows it never reached stay at the front.
// Both stamps land after this run's eligibility line, so nothing this run
// touched comes back within it. The stamp is written outside the round's
// cancellation on purpose.
func (p *Pusher) markSwept(ctx context.Context, read, deferred []int) {
	if len(read) == 0 && len(deferred) == 0 {
		return
	}
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	now := time.Now()
	if err := channels.MarkBillChecksSwept(sctx, p.DB, read, now.Unix()); err != nil {
		log.Printf("nasub bill sweep: stamp %d rows as swept: %v", len(read), err)
	}
	if err := channels.MarkBillChecksSwept(sctx, p.DB, deferred, now.Add(-billSweepLag).Unix()); err != nil {
		log.Printf("nasub bill sweep: stamp %d deferred rows: %v", len(deferred), err)
	}
}
