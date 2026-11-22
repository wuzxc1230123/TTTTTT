package logstore

import (
	"strings"
	"testing"
	"time"

	"go-admin/app/nasub/service/newapi"
)

// The pure helpers of the store, checked without a MongoDB: what a synced
// document keeps, masks and derives of a log. The SQL-alignment cases of the
// source project needed a live database (TEST_MONGO_URI / TEST_PG_DSN) and
// arrive with the reader's stage.

func TestFingerprintTracksWhatALogSays(t *testing.T) {
	base := newapi.Log{ID: 7, CreatedAt: 100, Type: 2, ChannelID: 3, ModelName: "gpt", Quota: 5,
		PromptTokens: 1, CompletionTokens: 2, RequestID: "r", UserID: 9, TokenID: 4}
	if Fingerprint(base) != Fingerprint(base) {
		t.Error("same log, two fingerprints")
	}
	changed := base
	changed.Quota = 6
	if Fingerprint(base) == Fingerprint(changed) {
		t.Error("a different quota kept the fingerprint")
	}
	unchanged := base
	unchanged.ID = 8 // the id itself is not what the log says
	if Fingerprint(base) != Fingerprint(unchanged) {
		t.Error("the id alone changed the fingerprint")
	}
}

func TestOtherIntReadsWhatTheSQLOfOtherReads(t *testing.T) {
	other := `{"cache_tokens":123,"cache_write_tokens":45}`
	if got := otherInt(otherCacheRead, other); got != 123 {
		t.Errorf("cache_read = %d, want 123", got)
	}
	if got := otherInt(otherCacheWrite, other); got != 45 {
		t.Errorf("cache_write = %d, want 45", got)
	}
	if got := otherInt(otherCacheRead, `{"other":"x"}`); got != 0 {
		t.Errorf("absent field = %d, want 0", got)
	}
}

func TestToDocMasksAndDerives(t *testing.T) {
	l := newapi.Log{ID: 5, CreatedAt: 1700000000, Type: 2, ChannelID: 1, Quota: 3,
		Content: "failed with sk-abcdefgh12345678",
		Other:   `{"cache_tokens":7,"admin_info":"x"}`}
	d := toDoc(9, l, time.Unix(1, 0))

	if strings.Contains(d.Content, "sk-abcdefgh") {
		t.Errorf("content not masked: %s", d.Content)
	}
	if d.CacheRead != 7 {
		t.Errorf("cache_read = %d, want 7", d.CacheRead)
	}
	if !d.TS.Equal(time.Unix(1700000000, 0)) {
		t.Errorf("ts = %v", d.TS)
	}
	back := d.log()
	if back.ID != 5 || back.Quota != 3 || back.ModelName != l.ModelName {
		t.Errorf("round trip lost fields: %+v", back)
	}
	if !stored(2) || !stored(5) || !stored(6) || stored(1) {
		t.Error("stored() must keep types 2, 5 and 6 only")
	}
}
