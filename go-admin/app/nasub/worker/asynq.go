package worker

import (
	"context"
	"encoding/json"
	"log"
	"time"

	"github.com/hibiken/asynq"
	"gorm.io/gorm"

	"go-admin/app/nasub/naslog"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/syncinfra"
)

// runAsynq starts the Asynq worker server when Redis is configured and shuts
// it down cleanly when ctx cancels (writer lock lost or process exiting).
// Before accepting tasks it seeds any open MySQL nasub_bill_check rows into
// the high-priority queue so a Redis flush or restart never loses a pending
// disabled-channel bill watch.
func runAsynq(ctx context.Context, orm *gorm.DB, q *syncinfra.Queue, p *Pusher) {
	if q == nil {
		return
	}
	seedOpenBillChecks(ctx, orm, q)

	concurrency := 8
	if p.Egress != nil && p.Egress.Size()*4 > concurrency {
		concurrency = p.Egress.Size() * 4
	}
	srv := q.NewServer(concurrency)
	mux := asynq.NewServeMux()

	mux.HandleFunc(syncinfra.TaskBillCheck, func(tctx context.Context, task *asynq.Task) error {
		var payload syncinfra.BillCheckPayload
		if err := json.Unmarshal(task.Payload(), &payload); err != nil {
			return asynq.SkipRetry
		}
		closed, retryAfter, err := p.CheckOneBill(tctx, payload.PoolID, payload.ChannelID, payload.NewAPIID)
		if err != nil {
			log.Printf("asynq bill check %s: %s", naslog.KV("channel", payload.ChannelID, "pool", payload.PoolID), logged(err))
		}
		billCheckFollowUp(tctx, q, payload, closed, retryAfter)
		return nil
	})

	mux.HandleFunc(syncinfra.TaskPoolSync, func(tctx context.Context, task *asynq.Task) error {
		var payload syncinfra.PoolSyncPayload
		if err := json.Unmarshal(task.Payload(), &payload); err != nil {
			return asynq.SkipRetry
		}
		_ = p.RefreshOne(tctx, payload.PoolID)
		return nil
	})

	go func() {
		<-ctx.Done()
		srv.Shutdown()
	}()

	log.Printf("nasub worker: starting Asynq server (concurrency=%d)", concurrency)
	if err := srv.Run(mux); err != nil && ctx.Err() == nil {
		log.Printf("nasub worker: asynq server exited: %v", err)
	}
}

// billCheckFollowUp schedules a bill-check task's own next read when the
// watch is still open. It goes through RequeueBillCheck, never the task's
// own id: Asynq holds that id until this handler returns, so a follow-up
// under it is refused as a duplicate — and that refusal is silent by
// design. Every chain used to end after its first read, and the reads went
// on only when a regular round happened to find the row due again (a quiet
// pool stretches to half an hour between rounds).
func billCheckFollowUp(ctx context.Context, q *syncinfra.Queue, payload syncinfra.BillCheckPayload, closed bool, retryAfter time.Duration) {
	if closed || retryAfter <= 0 {
		return
	}
	if qerr := q.RequeueBillCheck(ctx, payload, nextBillCheckFire(time.Now(), retryAfter)); qerr != nil {
		log.Printf("asynq bill check re-enqueue %s: %v", naslog.KV("channel", payload.ChannelID), qerr)
	}
}

// nextBillCheckFire is when a follow-up asked `after` from now should run.
// The read's cadence is the watch row's due time; CheckOneBill answers the
// time left until it, which a few milliseconds later no longer lands on the
// whole second. Rounded up to it, two paths asking for the same read get
// the same follow-up id and collapse into one task.
func nextBillCheckFire(now time.Time, after time.Duration) time.Time {
	return now.Add(after + 500*time.Millisecond).Truncate(time.Second)
}

// seedOpenBillChecks re-enqueues unfinished bill-check rows from MySQL into
// Asynq on startup. MySQL holds the authoritative state; Redis is purely the
// scheduler, so flushing Redis loses zero bill checks.
func seedOpenBillChecks(ctx context.Context, orm *gorm.DB, q *syncinfra.Queue) {
	rows := channels.OpenBillChecks(ctx, orm, 2000)
	if len(rows) == 0 {
		return
	}
	now := time.Now().Unix()
	seeded := 0
	for _, r := range rows {
		delay := time.Duration(r.DueAt-now) * time.Second
		if delay < 0 {
			delay = 0
		}
		if err := q.EnqueueBillCheck(ctx, syncinfra.BillCheckPayload{
			PoolID: r.PoolId, ChannelID: r.ChannelId, NewAPIID: r.NewApiId,
		}, delay); err == nil {
			seeded++
		} else {
			// Redis 故障：行还在 MySQL（到期由 DB 侧兜底认领），调度缺口可见。
			log.Printf("nasub worker: seed bill check %s into Asynq: %v", naslog.KV("channel", r.ChannelId), err)
		}
	}
	if seeded > 0 {
		log.Printf("nasub worker: seeded %d open bill checks into Asynq", seeded)
	}
}
