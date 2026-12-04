package worker

import (
	"context"
	"encoding/json"
	"log"
	"time"

	"github.com/hibiken/asynq"
	"gorm.io/gorm"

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
			log.Printf("asynq bill check channel %d pool %d: %s", payload.ChannelID, payload.PoolID, logged(err))
		}
		if !closed && retryAfter > 0 {
			if qerr := q.EnqueueBillCheck(tctx, payload, retryAfter); qerr != nil {
				log.Printf("asynq bill check re-enqueue channel %d: %v", payload.ChannelID, qerr)
			}
		}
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
		}
	}
	if seeded > 0 {
		log.Printf("nasub worker: seeded %d open bill checks into Asynq", seeded)
	}
}
