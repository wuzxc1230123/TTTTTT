package worker

import (
	"context"
	"log"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/service"
)

// 每日出账的节奏：每天 UTC 00:05 跑一轮，给有增量的上传批次落前一天的
// 未结算账单（service.FreezeDailyBills——节奏在这里，账目逻辑在 service）。
// 单写者锁保证多副本只有 writer 会跑；一轮的台账（nasub_settle_run）按账单
// 日唯一，幂等由 (supply_id, bill_date) 唯一索引与主表出账水位兜底，错过
// 00:05 的重启在启动轮追上（追赶不做按日插值：一条账单覆盖实际跨度）。
// 失败不再等第二天：主站点单位未就绪、库抖动这类失败按 dailyRetry 重试，
// 从台账游标续跑。

// dailyBillAt is the UTC wall-clock the daily round fires at.
var dailyBillAt = time.Date(0, 1, 1, 0, 5, 0, 0, time.UTC)

// dailyRetry is how soon a failed round is tried again (the round resumes
// from its ledger cursor, so a retry costs only what was not committed).
const dailyRetry = 10 * time.Minute

// roundTimeout bounds one round: a large deployment freezes in chunks, and
// one that stalls must not hold the writer's other jobs hostage.
const roundTimeout = 30 * time.Minute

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
// round that fails is retried every dailyRetry until it goes through.
func dailyLoop(ctx context.Context, orm *gorm.DB) {
	var retryAt time.Time
	round := func() {
		rctx, cancel := context.WithTimeout(ctx, roundTimeout)
		defer cancel()
		n, err := service.FreezeDailyBills(rctx, orm)
		if err != nil {
			log.Printf("nasub daily bills: %v (retrying in %s)", err, dailyRetry)
			retryAt = time.Now().Add(dailyRetry)
			return
		}
		retryAt = time.Time{}
		if n > 0 {
			log.Printf("nasub daily bills: %d rows frozen", n)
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
