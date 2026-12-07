package audit

import (
	"github.com/prometheus/client_golang/prometheus"
)

// auditWriteFailures counts domain-audit rows that failed to land. The write
// is best-effort by contract — the event already happened, and losing the row
// must not fail the action — so this counter is the only signal that rows
// went missing; sustained growth means the audit trail is bleeding and
// someone should read the server log for the write errors.
var auditWriteFailures = prometheus.NewCounter(prometheus.CounterOpts{
	Name: "nasub_audit_write_failures_total",
	Help: "domain audit rows that failed to land (best-effort writes)",
})

func init() {
	prometheus.MustRegister(auditWriteFailures)
}
