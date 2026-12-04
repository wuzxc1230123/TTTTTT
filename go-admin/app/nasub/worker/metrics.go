package worker

import (
	"github.com/prometheus/client_golang/prometheus"
)

// The module's runtime metrics (design doc §4.7/B3). Registered once; the
// endpoint they appear on is the framework's, not something this module adds.
// /ready deliberately does not include any of this (R9): a backend outage
// must not get a healthy replica restarted out of the rotation.
var (
	placementPending = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "nasub_placement_pending", Help: "channel placements by state (pending/pushing/created/failed)",
	}, []string{"state"})
	pushFailures = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "nasub_push_failures_total", Help: "push jobs given up on (state failed)",
	})
	poolUp = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "nasub_pool_up", Help: "1 while a pool answers, 0 while its Reason is set",
	}, []string{"pool"})
	requestLogSynced = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "nasub_request_log_synced_total", Help: "request log rows stored by the sync, by pool",
	}, []string{"pool"})
	requestLogLag = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "nasub_request_log_lag_seconds", Help: "how far a pool's request-log sync is behind now",
	}, []string{"pool"})
)

func init() {
	prometheus.MustRegister(placementPending, pushFailures, poolUp, requestLogSynced, requestLogLag)
}

// setPlacementCounts is the Pusher's once-a-round queue depth.
func setPlacementCounts(rows []struct {
	State string
	N     int64
}) {
	placementPending.Reset()
	for _, r := range rows {
		placementPending.WithLabelValues(r.State).Set(float64(r.N))
		// pushFailures ticks where a create is given up on (pusher.run).

	}
}
