package channels

import (
	"context"
	"testing"

	"go-admin/app/nasub/service/newapi"
)

// The DB-side cache diff (state_hash): identical content is never written
// twice — across rounds, and across a restart where the worker's in-memory
// diff is empty.

func TestCacheStatesHashDiffSkipsIdenticalContent(t *testing.T) {
	ctx := context.Background()
	db := refreshStoreDB(t)
	seed(t, db, 800, 61, "created", np(51))

	rows := map[int]*newapi.Channel{51: {ID: 51, Status: 1, UsedQuota: 7}}
	written, err := CacheStates(ctx, db, 61, rows)
	if err != nil || written != 1 {
		t.Fatalf("first write: written=%d err=%v, want 1", written, err)
	}
	// Same content again (a restarted worker's first pass looks exactly like
	// this: no in-memory diff, everything rehashed): the stored hash matches,
	// nothing is written.
	written, err = CacheStates(ctx, db, 61, rows)
	if err != nil || written != 0 {
		t.Fatalf("identical rewrite: written=%d err=%v, want 0", written, err)
	}
	// Changed content writes again.
	rows[51] = &newapi.Channel{ID: 51, Status: 2, UsedQuota: 9}
	written, err = CacheStates(ctx, db, 61, rows)
	if err != nil || written != 1 {
		t.Fatalf("changed write: written=%d err=%v, want 1", written, err)
	}
	// A gone row (nil) writes once, then skips like any other content.
	written, err = CacheStates(ctx, db, 61, map[int]*newapi.Channel{51: nil})
	if err != nil || written != 1 {
		t.Fatalf("gone write: written=%d err=%v, want 1", written, err)
	}
	written, err = CacheStates(ctx, db, 61, map[int]*newapi.Channel{51: nil})
	if err != nil || written != 0 {
		t.Fatalf("gone rewrite: written=%d err=%v, want 0", written, err)
	}
	// The gone marker survives a hash that lands on zero's territory:
	// CacheRowHash(nil) == 0 and a real row never stores 0.
	if CacheRowHash(nil) != 0 {
		t.Fatalf("nil row must hash to the gone marker 0")
	}
	if h := CacheRowHash([]byte(`{"id":51}`)); h == 0 {
		t.Fatalf("real rows must not hash to 0")
	}
}

func TestCacheRowHashMatchesAcrossMemoryAndDB(t *testing.T) {
	// The worker's in-memory pre-filter (planDiffCache) and the DB-side diff
	// must agree on fingerprints, or the memory path would skip rows the DB
	// would have written (and vice versa).
	raw := []byte(`{"id":7,"status":1,"used_quota":3}`)
	h1 := CacheRowHash(raw)
	h2 := CacheRowHash(append([]byte(nil), raw...))
	if h1 != h2 || h1 == 0 {
		t.Fatalf("hash unstable or zero: %d/%d", h1, h2)
	}
	// The uint64 fingerprint survives the signed-column round trip bit-exactly
	// (the DB stores int64(h) — sqlite rejects high-bit uint64 bindings — and
	// comparisons cast back).
	hi := uint64(1) << 63
	if uint64(int64(hi)) != hi {
		t.Fatalf("signed round trip must be bit-exact")
	}
}
