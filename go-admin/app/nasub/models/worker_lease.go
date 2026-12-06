package models

// WorkerLease is the nasub worker's single-row (id = 1) fencing lease. The
// advisory lock (worker/lock.go) elects one writer, but a lock holder that
// stalls past its connection's death (GC pause, network partition) keeps
// running while a new writer takes over — the classic split-brain window of
// lock systems (Kleppmann, "How to do distributed locking"). The lease closes
// it: the writer identity is a fencing token, and every state-changing sync
// write is preceded by an atomic CAS on this row that only the current
// holder passes. Storage: one row, one PK, so the CAS is a single-row UPDATE
// and DB row locking serializes contenders with no advisory lock involved.
type WorkerLease struct {
	ID         uint8  `gorm:"primaryKey"` // always 1
	WriterID   string `gorm:"size:64"`    // random hex per Claim — the fencing token
	LeaseUntil int64  // Unix seconds; 0 = released / never claimed
}

func (*WorkerLease) TableName() string { return "nasub_worker_lease" }
