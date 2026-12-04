package worker

import (
	"context"
	"log"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/service"
)

// 每日结算记录（nasub_settle_bill）的定时冻结：每天 UTC 00:05 跑一轮，
// 把前一天的渠道增量落成未结算账单（service.FreezeDailyBills——节奏在这
// 里，账目逻辑在 service）。单写者锁保证多副本只有 writer 会跑；幂等由
// (channel_id, bill_date) 唯一索引与账单链兜底，错过 00:05 的重启在启动
// 轮追上（追赶不做按日插值：一条账单覆盖实际跨度，诚实优先）。

// dailyBillAt is the UTC wall-clock the daily round fires at.
var dailyBillAt = time.Date(0, 1, 1, 0, 5, 0, 0, time.UTC)

// nextDailyBill answers the next UTC 00:05 strictly after now.
func nextDailyBill(now time.Time) time.Time {
	next := time.Date(now.Year(), now.Month(), now.Day(),
		dailyBillAt.Hour(), dailyBillAt.Minute(), 0, 0, time.UTC)
	if !next.After(now) {
		next = next.Add(24 * time.Hour)
	}
	return next
}

// dailyLoop runs one freeze round a day at UTC 00:05; the first round fires
// immediately so a restarted writer catches up instead of waiting a day.
func dailyLoop(ctx context.Context, orm *gorm.DB) {
	round := func() {
		rctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		n, err := service.FreezeDailyBills(rctx, orm)
		if err != nil {
			log.Printf("nasub daily bills: %v", err)
			return
		}
		if n > 0 {
			log.Printf("nasub daily bills: %d rows frozen", n)
		}
	}
	round() // catch up before the first wait
	for ctx.Err() == nil {
		sleepCtx(ctx, time.Until(nextDailyBill(time.Now())))
		if ctx.Err() != nil {
			return
		}
		round()
	}
}
