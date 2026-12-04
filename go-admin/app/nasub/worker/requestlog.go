package worker

import (
	"context"
	"log"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/requestlog"
)

// The request log's retention rhythm. The sync itself (and the hour rollup
// after it) runs on the pusher's ten-minute pass; this loop only keeps the
// tables inside the retention, once an hour — whether or not the sync is on,
// since data written before it was switched off still has to age out. One
// round is bounded, so a stuck database cannot hold the writer's other jobs.
const (
	requestLogMaintainEvery = time.Hour
	requestLogTaskTimeout   = 2 * time.Minute
)

// prepareRequestLog puts the detail table's day partitions in place before
// the first row is written: after a long downtime the days ahead may have no
// partition yet, and an insert into a missing one is refused.
func prepareRequestLog(ctx context.Context, orm *gorm.DB, tune runtime.Tunables) {
	pctx, cancel := context.WithTimeout(ctx, requestLogTaskTimeout)
	defer cancel()
	if _, err := requestlog.Maintain(pctx, orm, tune.RequestLogKeep, time.Now().Unix()); err != nil {
		log.Printf("nasub worker: request log partitions: %v", err)
	}
}

// requestLogMaintainLoop drops what fell past the retention, once an hour.
func requestLogMaintainLoop(ctx context.Context, orm *gorm.DB) {
	t := time.NewTimer(requestLogMaintainEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			t.Reset(requestLogMaintainEvery)
		}
		rctx, cancel := context.WithTimeout(ctx, requestLogTaskTimeout)
		rep, err := requestlog.Maintain(rctx, orm, runtime.Tune().RequestLogKeep, time.Now().Unix())
		cancel()
		if err != nil {
			log.Printf("nasub worker: request log retention: %v", err)
		} else if rep.PartitionsDropped > 0 || rep.RowsDeleted > 0 {
			log.Printf("nasub worker: request log retention: %d day partitions dropped, %d rows deleted",
				rep.PartitionsDropped, rep.RowsDeleted)
		}
	}
}
