// Package accountstate remembers, per account, what the last readable status
// check concluded — for the moments the database cannot be asked.
package accountstate

import (
	"sync"
	"time"
)

// memory is how long a remembered "active" answers for its account. An
// account that keeps making requests is re-read every time (ActiveGuard asks
// the database on each request, so disabling one takes effect at once), so
// its mark is always fresh; the bound only retires the marks of accounts that
// went quiet. A remembered "disabled" does not age out: it changes only when
// a readable check says otherwise.
const memory = 10 * time.Minute

// ceiling caps the table: past it the quiet "active" marks are dropped.
const ceiling = 4096

type mark struct {
	active bool
	at     time.Time
}

var (
	mu   sync.Mutex
	seen = map[int]mark{}
	now  = time.Now
)

// Remember records that userID was found active — or not — just now. The
// status flip calls it too: an account disabled through this process is known
// disabled here before its holder sends another request.
func Remember(userID int, active bool) {
	mu.Lock()
	defer mu.Unlock()
	at := now()
	if len(seen) >= ceiling {
		for id, m := range seen {
			if m.active && at.Sub(m.at) > memory {
				delete(seen, id)
			}
		}
	}
	seen[userID] = mark{active: active, at: at}
}

// Last answers the conclusion remembered for userID; ok is false when there
// is none — never seen, or an "active" that went quiet past memory.
func Last(userID int) (active, ok bool) {
	mu.Lock()
	defer mu.Unlock()
	m, has := seen[userID]
	if !has || (m.active && now().Sub(m.at) > memory) {
		return false, false
	}
	return m.active, true
}
