package worker

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/syncinfra"
)

// multiPageAPI simulates multi-page enabled/disabled lists, raw log counts,
// and cost circuit-breaker scenarios for verifying P0/P1 sync fixes.
type multiPageAPI struct {
	newapi.PoolAPI
	enabledTotal  int
	disabledTotal int
	enabledPages  map[int][]newapi.ListedChannel
	disabledPages map[int][]newapi.ListedChannel
	rows          map[int]*newapi.Channel
	tailPages     map[int]newapi.LogTailPage
	stat          newapi.LogStat

	enabledCalls  []int
	disabledCalls []int
	idCalls       int
	tailCalls     int
}

func (f *multiPageAPI) ChannelProbe(ctx context.Context, status int) (int, map[string]int, error) {
	if status == 1 {
		return f.enabledTotal, map[string]int{"1": f.enabledTotal}, nil
	}
	return f.disabledTotal, map[string]int{"0": f.disabledTotal}, nil
}

func (f *multiPageAPI) RecentEnabled(ctx context.Context, page int) ([]newapi.ListedChannel, int, error) {
	f.enabledCalls = append(f.enabledCalls, page)
	return f.enabledPages[page], f.enabledTotal, nil
}

func (f *multiPageAPI) RecentDisabled(ctx context.Context, page int) ([]newapi.ListedChannel, int, error) {
	f.disabledCalls = append(f.disabledCalls, page)
	return f.disabledPages[page], f.disabledTotal, nil
}

func (f *multiPageAPI) Channel(ctx context.Context, id int) (newapi.Channel, error) {
	f.idCalls++
	if c, ok := f.rows[id]; ok && c != nil {
		return *c, nil
	}
	return newapi.Channel{}, newapi.ErrNoChannel
}

func (f *multiPageAPI) LogTailPage(ctx context.Context, start, end int64, page int) (newapi.LogTailPage, error) {
	f.tailCalls++
	return f.tailPages[page], nil
}

func (f *multiPageAPI) LogStat(ctx context.Context, channelID int, q newapi.LogQuery) (newapi.LogStat, error) {
	return f.stat, nil
}

// P0 #4: An in-flight full pass MUST NOT reset back to page 1 when new drift
// arrives mid-pass; it must finish tail pages first and then chain a fresh pass.
func TestInFlightPassDoesNotResetOnDrift(t *testing.T) {
	page1 := make([]newapi.ListedChannel, 100)
	for i := range page1 {
		page1[i] = newapi.ListedChannel{Channel: newapi.Channel{ID: 1 + i, Status: 1, UsedQuota: 10}}
	}
	page2 := []newapi.ListedChannel{{Channel: newapi.Channel{ID: 201, Status: 1, UsedQuota: 999}}}
	api := &multiPageAPI{
		enabledTotal: 101,
		enabledPages: map[int][]newapi.ListedChannel{1: page1, 2: page2},
	}
	pool := &connection.Pool{ID: 91, Name: "p91", QuotaPerUnit: 500000, API: api}
	set := connection.Fixed(pool)
	p := &Pusher{
		DB:     refreshDB(t),
		Pools:  func() *connection.Pools { return set },
		Every:  time.Minute,
		Budget: syncinfra.NewStrictBudget(3, time.Hour), // 2 probe + 1 page -> stops after page 1
		Egress: syncinfra.NewEgressPool(nil),
	}
	seedPlacement(t, p.DB, 601, 91, "created", idPtr(201)) // lives on page 2!

	// Round 1: reads page 1 and stops (pass in flight at page 2).
	if _, err := p.refreshPool(context.Background(), pool, time.Minute); err != nil {
		t.Fatal(err)
	}
	if p.cur(91).pass == nil || p.cur(91).pass.page != 2 {
		t.Fatalf("after round 1 pass = %+v, want page=2", p.cur(91).pass)
	}

	// Simulate churn on the site (drift!) before round 2.
	api.enabledTotal = 102
	p.Budget = syncinfra.NewStrictBudget(10, time.Hour)
	if _, err := p.refreshPool(context.Background(), pool, time.Minute); err != nil {
		t.Fatal(err)
	}
	// Page 2 MUST have been read and channel 601 updated, plus dirtyAgain
	// chained a follow-up pass starting at page 1.
	var ch models.Channel
	if err := p.DB.First(&ch, "id = ?", 601).Error; err != nil {
		t.Fatal(err)
	}
	if ch.CachedUsedQuota == nil || *ch.CachedUsedQuota != 999 {
		t.Fatalf("tail channel 601 quota = %v, want 999 (must not starve on drift)", ch.CachedUsedQuota)
	}
	if p.cur(91).pass == nil || p.cur(91).pass.page != 1 {
		t.Fatalf("dirtyAgain should chain a fresh pass at page 1, got %+v", p.cur(91).pass)
	}
}

// P0 #2: CheckOneBill must keep the watch open when pool unit is unknown,
// AND WriteWatchedBill must update placement.state_json so later snapshots do
// not regress the quota back to an older value.
func TestBillCheckUnknownUnitStaysOpenAndStateJsonUpdated(t *testing.T) {
	api := &multiPageAPI{stat: newapi.LogStat{Quota: 500_000}}
	homePool := &connection.Pool{ID: 1, Name: "home", QuotaPerUnit: 500000, API: api}
	unknownPool := &connection.Pool{ID: 92, Name: "u", QuotaPerUnit: 0, API: api}
	set := connection.Fixed(homePool, unknownPool)
	p := &Pusher{
		DB:     refreshDB(t),
		Pools:  func() *connection.Pools { return set },
		Budget: syncinfra.NewStrictBudget(50, time.Hour),
		Egress: syncinfra.NewEgressPool(nil),
	}
	seedPlacement(t, p.DB, 700, 92, "created", idPtr(44))
	// Seed an older placement state_json with used_quota=100.
	if _, err := channels.CacheStates(context.Background(), p.DB, 92, map[int]*newapi.Channel{
		44: {ID: 44, Status: 2, UsedQuota: 100},
	}); err != nil {
		t.Fatal(err)
	}
	channels.RegisterBillCheck(context.Background(), p.DB, 92, 44, 700, "disabled", "ch700")
	// Pretend settle floor already passed, and that the task fires at the
	// row's due time (a read before it is put off, see checkOneBill).
	due := func() {
		t.Helper()
		p.DB.Model(&models.BillCheck{}).Where("channel_id = ?", 700).
			Updates(map[string]any{"first_seen": time.Now().Add(-time.Hour).Unix(), "stable_read": 2, "last_quota": 500_000,
				"due_at": time.Now().Unix()})
	}
	due()

	// Unit unknown: CheckOneBill MUST NOT close the row!
	closed, _, err := p.CheckOneBill(context.Background(), 92, 700, 44)
	if err != nil {
		t.Fatal(err)
	}
	if closed {
		t.Fatalf("CheckOneBill closed watch while pool QuotaPerUnit was unknown")
	}
	var row models.BillCheck
	p.DB.Where("channel_id = ?", 700).First(&row)
	if row.Done {
		t.Fatalf("DB watch row marked done despite unknown unit")
	}

	// Now unit becomes known: CheckOneBill writes both placement.state_json and snapshot.
	unknownPool.QuotaPerUnit = 500000
	due()
	closed, _, err = p.CheckOneBill(context.Background(), 92, 700, 44)
	if err != nil {
		t.Fatal(err)
	}
	if !closed {
		t.Fatalf("expected CheckOneBill to close once unit is known and stable past floor")
	}
	// Verify placement.state_json was updated to 500_000 so snapshots() will not regress.
	m, err := channels.MappingOne(context.Background(), p.DB, 700, channels.Filter{IncludeDeleted: true})
	if err != nil {
		t.Fatal(err)
	}
	cached, err := channels.CachedRow(m.Placements[0])
	if err != nil || cached == nil || cached.UsedQuota != 500_000 {
		t.Fatalf("placement state_json used_quota = %+v (err=%v), want 500000", cached, err)
	}
}

// P0 #3: Pool A having 50 overdue bill checks must NOT starve Pool B.
func TestDueBillChecksIsolatedByPool(t *testing.T) {
	db := refreshDB(t)
	now := time.Now().Unix()
	for i := 0; i < 60; i++ {
		channels.RegisterBillCheck(context.Background(), db, 10, 1000+i, 2000+i, "disabled", "poolA")
	}
	channels.RegisterBillCheck(context.Background(), db, 20, 99, 3000, "disabled", "poolB")
	db.Model(&models.BillCheck{}).Where("pool_id = ?", 10).Update("due_at", now-100)
	db.Model(&models.BillCheck{}).Where("pool_id = ?", 20).Update("due_at", now-10)

	dueB := channels.DueBillChecksForPool(context.Background(), db, 20, now, 10)
	if len(dueB) != 1 || dueB[0].ChannelId != 3000 {
		t.Fatalf("pool B due checks = %+v, want channel 3000 (must not be starved by pool A)", dueB)
	}
}

// P0 #5: RawCount == 100 with fewer than 100 non-zero channel IDs must NOT end
// the tail window early; heavy traffic triggers cost circuit-breaker to fullPass.
func TestLogTailRawCountAndCostBreaker(t *testing.T) {
	api := &multiPageAPI{
		enabledTotal: 200, // 2 enabled pages
		tailPages: map[int]newapi.LogTailPage{
			// 100 raw rows, only 1 non-zero channel -> must continue to page 2!
			1: {ChannelIDs: []int{11}, RawCount: 100, Total: 150, Oldest: 1050},
			2: {ChannelIDs: []int{12}, RawCount: 50, Total: 150, Oldest: 1010},
		},
		rows: map[int]*newapi.Channel{
			11: {ID: 11, Status: 1, UsedQuota: 10},
			12: {ID: 12, Status: 1, UsedQuota: 20},
		},
	}
	pool := &connection.Pool{ID: 93, Name: "p93", QuotaPerUnit: 500000, API: api}
	set := connection.Fixed(pool)
	p := &Pusher{
		DB:     refreshDB(t),
		Pools:  func() *connection.Pools { return set },
		Budget: syncinfra.NewStrictBudget(100, time.Hour),
		Egress: syncinfra.NewEgressPool(nil),
	}
	p.ensureMaps()
	p.cur(93).probeCount = probeCounts{enabled: 200}
	p.cur(93).tail = 1000
	p.cur(93).tailTop = 1100

	ids, _, complete, fallback, err := p.tailActive(context.Background(), pool, 1000, 1100, 2)
	if err != nil || !complete || fallback {
		t.Fatalf("got complete=%v fallback=%v err=%v", complete, fallback, err)
	}
	if api.tailCalls != 2 || len(ids) != 2 {
		t.Fatalf("tailCalls=%d ids=%v, want 2 pages read and both [11 12]", api.tailCalls, ids)
	}

	// Now simulate heavy traffic: 50,000 logs (500 pages > tailPages & > enabledPages=2).
	api.tailCalls = 0
	api.tailPages[1] = newapi.LogTailPage{ChannelIDs: []int{11}, RawCount: 100, Total: 50000, Oldest: 1099}
	_, _, _, fallback, err = p.tailActive(context.Background(), pool, 1000, 1100, 2)
	if err != nil || !fallback || api.tailCalls != 1 {
		t.Fatalf("cost breaker failed: fallback=%v tailCalls=%d err=%v", fallback, api.tailCalls, err)
	}
}

// P1 Adaptive bulk disabled scan: mass disable (>20 absent ids) uses
// RecentDisabled (status=0) in 1 call instead of 25 individual by-id reads.
func TestMassDisableUsesBulkRecentDisabled(t *testing.T) {
	disabled := make([]newapi.ListedChannel, 25)
	backlog := make([]int, 25)
	for i := range disabled {
		id := 500 + i
		disabled[i] = newapi.ListedChannel{Channel: newapi.Channel{ID: id, Status: 3, UsedQuota: 123}}
		backlog[i] = id
	}
	api := &multiPageAPI{
		disabledTotal: 25,
		disabledPages: map[int][]newapi.ListedChannel{1: disabled},
	}
	pool := &connection.Pool{ID: 94, Name: "p94", QuotaPerUnit: 500000, API: api}
	set := connection.Fixed(pool)
	p := &Pusher{
		DB:     refreshDB(t),
		Pools:  func() *connection.Pools { return set },
		Budget: syncinfra.NewStrictBudget(100, time.Hour),
		Egress: syncinfra.NewEgressPool(nil),
	}
	p.ensureMaps()
	p.cur(94).probeCount = probeCounts{disabled: 25}
	for i, id := range backlog {
		seedPlacement(t, p.DB, 8000+i, 94, "created", idPtr(id))
	}

	left, err := p.drainBacklog(context.Background(), pool, backlog)
	if err != nil || left != 0 {
		t.Fatalf("drainBacklog left=%d err=%v", left, err)
	}
	if len(api.disabledCalls) != 1 || api.idCalls != 0 {
		t.Fatalf("expected 1 bulk disabled call and 0 point reads, got disabledCalls=%v idCalls=%d", api.disabledCalls, api.idCalls)
	}
	var count int64
	p.DB.Model(&models.BillCheck{}).Where("pool_id = ? AND done = ?", 94, false).Count(&count)
	if count != 25 {
		t.Fatalf("registered bill checks = %d, want 25", count)
	}
}

// fastPoolAPI implements optional FastBulkAPI, LogExportAPI, BatchStatusAPI,
// and AuditEventsAPI to verify fast-path acceleration and automatic fallback.
type fastPoolAPI struct {
	*multiPageAPI
	bulkItems    []newapi.ListedChannel
	bulkTotal    int
	bulkCalls    int
	exportDeltas []newapi.LogDelta
	exportErr    error
	exportCalls  int
	auditSum     newapi.ChannelAuditSummary
	auditErr     error
	auditCalls   int
	batchCalls   int
	batchIDs     []int
	batchStatus  int
}

func (f *fastPoolAPI) ChannelAuditEvents(ctx context.Context, start, end int64) (newapi.ChannelAuditSummary, error) {
	f.auditCalls++
	if f.auditErr != nil {
		return newapi.ChannelAuditSummary{}, f.auditErr
	}
	return f.auditSum, nil
}

func (f *fastPoolAPI) BulkChannelsByStatus(ctx context.Context, status, typeFilter, page, pageSize int) ([]newapi.ListedChannel, int, error) {
	f.bulkCalls++
	if page > 1 {
		return nil, f.bulkTotal, nil
	}
	return f.bulkItems, f.bulkTotal, nil
}

func (f *fastPoolAPI) ExportConsumeLogs(ctx context.Context, start, end int64) ([]newapi.LogDelta, error) {
	f.exportCalls++
	if f.exportErr != nil {
		return nil, f.exportErr
	}
	return f.exportDeltas, nil
}

func (f *fastPoolAPI) BatchSetStatus(ctx context.Context, ids []int, status int) (int, error) {
	f.batchCalls++
	f.batchIDs = append([]int(nil), ids...)
	f.batchStatus = status
	return len(ids), nil
}

// P0-1: Resuming pass.page > 1 after restart MUST restore pass.seen from
// CursorStore so pages 1..(page-1) are NEVER falsely marked absent.
func TestResumeFullPassPreservesSeenSet(t *testing.T) {
	page2 := []newapi.ListedChannel{{Channel: newapi.Channel{ID: 202, Status: 1, UsedQuota: 20}}}
	api := &multiPageAPI{
		enabledTotal: 101,
		enabledPages: map[int][]newapi.ListedChannel{2: page2},
	}
	pool := &connection.Pool{ID: 95, Name: "p95", QuotaPerUnit: 500000, API: api}
	set := connection.Fixed(pool)
	cs := syncinfra.NewCursorStore(nil)
	// Simulate process crash after page 1 (which saw channel 101).
	cs.Save(context.Background(), 95, syncinfra.PoolCursor{
		Finger:   "101/map[1:101]|0/map[0:0]",
		PassPage: 2,
	})
	cs.AddPassSeen(context.Background(), 95, []int{101})

	p := &Pusher{
		DB:      refreshDB(t),
		Pools:   func() *connection.Pools { return set },
		Budget:  syncinfra.NewStrictBudget(50, time.Hour),
		Egress:  syncinfra.NewEgressPool(nil),
		Cursors: cs,
	}
	seedPlacement(t, p.DB, 9001, 95, "created", idPtr(101)) // seen before crash on page 1
	seedPlacement(t, p.DB, 9002, 95, "created", idPtr(202)) // seen after restart on page 2

	if _, err := p.refreshPool(context.Background(), pool, time.Minute); err != nil {
		t.Fatal(err)
	}
	if len(p.cur(95).backlog) != 0 {
		t.Fatalf("channel 101 from pre-restart page 1 was falsely marked absent: backlog=%v", p.cur(95).backlog)
	}
}

// FastBulkAPI pulls >100 rows in 1 request; when a forked site caps items<=100
// despite total>100, it auto-disables bulk mode and falls back to RecentEnabled.
func TestFastBulkPassAndAutoFallback(t *testing.T) {
	items := make([]newapi.ListedChannel, 150)
	for i := range items {
		items[i] = newapi.ListedChannel{Channel: newapi.Channel{ID: 1 + i, Status: 1, UsedQuota: int64(i + 1)}}
	}
	base := &multiPageAPI{enabledTotal: 150, enabledPages: map[int][]newapi.ListedChannel{1: items[:100], 2: items[100:]}}
	api := &fastPoolAPI{multiPageAPI: base, bulkItems: items, bulkTotal: 150}
	pool := &connection.Pool{ID: 96, Name: "p96", QuotaPerUnit: 500000, API: api}
	set := connection.Fixed(pool)
	p := &Pusher{
		DB:     refreshDB(t),
		Pools:  func() *connection.Pools { return set },
		Budget: syncinfra.NewStrictBudget(50, time.Hour),
		Egress: syncinfra.NewEgressPool(nil),
	}
	seedPlacement(t, p.DB, 9101, 96, "created", idPtr(150))

	if _, err := p.refreshPool(context.Background(), pool, time.Minute); err != nil {
		t.Fatal(err)
	}
	if api.bulkCalls != 1 || len(base.enabledCalls) != 0 {
		t.Fatalf("expected 1 fast bulk call and 0 paged calls, got bulk=%d paged=%v", api.bulkCalls, base.enabledCalls)
	}
	var ch models.Channel
	p.DB.First(&ch, "id = ?", 9101)
	if ch.CachedUsedQuota == nil || *ch.CachedUsedQuota != 150 {
		t.Fatalf("channel 9101 quota = %v, want 150", ch.CachedUsedQuota)
	}

	// Forked site clamping /search to 100 rows -> must auto-disable bulk & fall back.
	api2 := &fastPoolAPI{
		multiPageAPI: &multiPageAPI{enabledTotal: 150, enabledPages: map[int][]newapi.ListedChannel{1: items[:100], 2: items[100:]}},
		bulkItems:    items[:100],
		bulkTotal:    150,
	}
	pool2 := &connection.Pool{ID: 97, Name: "p97", QuotaPerUnit: 500000, API: api2}
	set2 := connection.Fixed(pool2)
	p2 := &Pusher{
		DB:     refreshDB(t),
		Pools:  func() *connection.Pools { return set2 },
		Budget: syncinfra.NewStrictBudget(50, time.Hour),
		Egress: syncinfra.NewEgressPool(nil),
	}
	seedPlacement(t, p2.DB, 9102, 97, "created", idPtr(150))
	if _, err := p2.refreshPool(context.Background(), pool2, time.Minute); err != nil {
		t.Fatal(err)
	}
	if !p2.driver.Flag(97, "bulk") || len(api2.multiPageAPI.enabledCalls) != 2 {
		t.Fatalf("clamped /search should disable bulk and fall back to RecentEnabled, disabled=%v paged=%v",
			p2.driver.Flag(97, "bulk"), api2.multiPageAPI.enabledCalls)
	}
}

// LogExportAPI refreshes active channel in near-realtime; ErrExportUnsupported
// silently disables realtime export for that pool.
func TestRealtimeExportAndUnsupportedFallback(t *testing.T) {
	base := &multiPageAPI{rows: map[int]*newapi.Channel{55: {ID: 55, Status: 1, UsedQuota: 777}}}
	api := &fastPoolAPI{multiPageAPI: base, exportDeltas: []newapi.LogDelta{{ChannelID: 55, QuotaSum: 777, Count: 3}}}
	pool := &connection.Pool{ID: 98, Name: "p98", QuotaPerUnit: 500000, API: api}
	set := connection.Fixed(pool)
	p := &Pusher{
		DB:     refreshDB(t),
		Pools:  func() *connection.Pools { return set },
		Budget: syncinfra.NewStrictBudget(50, time.Hour),
		Egress: syncinfra.NewEgressPool(nil),
	}
	seedPlacement(t, p.DB, 9201, 98, "created", idPtr(55))
	p.RealtimeTick(context.Background())

	var ch models.Channel
	p.DB.First(&ch, "id = ?", 9201)
	if ch.CachedUsedQuota == nil || *ch.CachedUsedQuota != 777 {
		t.Fatalf("realtime export did not refresh channel 9201: quota=%v", ch.CachedUsedQuota)
	}

	// Unsupported deployment -> silently marked disabled, second tick makes 0 calls.
	api.exportErr = newapi.ErrExportUnsupported
	api.exportCalls = 0
	p.cur(98).realtimeAt = time.Now().Unix() - 30
	p.RealtimeTick(context.Background())
	p.RealtimeTick(context.Background())
	if !p.driver.Flag(98, "export") || api.exportCalls != 1 {
		t.Fatalf("expected exportDisabled=true after 1 probe, got disabled=%v calls=%d", p.driver.Flag(98, "export"), api.exportCalls)
	}
}

// Retry-After header from RateLimitedError cools the slot for the exact duration.
func TestRateLimitedRetryAfterHonoured(t *testing.T) {
	b := syncinfra.NewStrictBudget(10, time.Minute)
	p := &Pusher{Budget: b}
	p.noteUpstreamErr(99, 0, &newapi.RateLimitedError{RetryAfter: 5 * time.Second, Msg: "slow down"})
	if !b.IsCooling(99, 0) {
		t.Fatalf("expected slot to be cooling after RateLimitedError")
	}
}

// AuditEventsAPI detects off-band manual disables within seconds, updates
// snapshot + opens a BillCheck, and silently downgrades on ErrAuditUnsupported.
func TestRealtimeAuditDetectsManualDisableAndDowngrades(t *testing.T) {
	base := &multiPageAPI{rows: map[int]*newapi.Channel{88: {ID: 88, Status: 2, UsedQuota: 321}}}
	api := &fastPoolAPI{
		multiPageAPI: base,
		exportErr:    newapi.ErrExportUnsupported,
		auditSum:     newapi.ChannelAuditSummary{ChannelIDs: []int{88}},
	}
	pool := &connection.Pool{ID: 100, Name: "p100", QuotaPerUnit: 500000, API: api}
	set := connection.Fixed(pool)
	p := &Pusher{
		DB:     refreshDB(t),
		Pools:  func() *connection.Pools { return set },
		Budget: syncinfra.NewStrictBudget(50, time.Hour),
		Egress: syncinfra.NewEgressPool(nil),
	}
	seedPlacement(t, p.DB, 9301, 100, "created", idPtr(88))

	p.RealtimeTick(context.Background())

	var ch models.Channel
	p.DB.First(&ch, "id = ?", 9301)
	if ch.CachedStatus == nil || *ch.CachedStatus != 2 || ch.CachedUsedQuota == nil || *ch.CachedUsedQuota != 321 {
		t.Fatalf("audit realtime sync did not land status=2/quota=321: %+v", ch)
	}
	var bc models.BillCheck
	if err := p.DB.Where("channel_id = ?", 9301).First(&bc).Error; err != nil || bc.Done {
		t.Fatalf("expected open BillCheck for audit-detected manual disable, err=%v row=%+v", err, bc)
	}

	// Unsupported audit endpoint -> silently flagged, second tick makes 0 calls.
	api.auditErr = newapi.ErrAuditUnsupported
	api.auditCalls = 0
	p.cur(100).auditAt = time.Now().Unix() - 30
	p.RealtimeTick(context.Background())
	p.RealtimeTick(context.Background())
	if !p.driver.Flag(100, "audit") || api.auditCalls != 1 {
		t.Fatalf("expected auditDisabled=true after 1 probe, got disabled=%v calls=%d", p.driver.Flag(100, "audit"), api.auditCalls)
	}
}

// auditReadAPI notes which channels the audit poll read by id.
type auditReadAPI struct {
	*fastPoolAPI
	read []int
}

func (f *auditReadAPI) Channel(ctx context.Context, id int) (newapi.Channel, error) {
	f.read = append(f.read, id)
	return f.fastPoolAPI.Channel(ctx, id)
}

// One audit page names up to a hundred channels; one poll reads at most
// auditReadCap of them, newest first — the rest wait for the regular round,
// so a script editing channel after channel cannot hold the ten-second loop.
func TestRealtimeAuditCapsItsPointReads(t *testing.T) {
	rows := map[int]*newapi.Channel{}
	var ids []int
	for i := 1; i <= auditReadCap+10; i++ { // the page answers newest first
		ids = append(ids, 1000+i)
		rows[1000+i] = &newapi.Channel{ID: 1000 + i, Status: 1, UsedQuota: 5}
	}
	api := &auditReadAPI{fastPoolAPI: &fastPoolAPI{
		multiPageAPI: &multiPageAPI{rows: rows},
		exportErr:    newapi.ErrExportUnsupported,
		auditSum:     newapi.ChannelAuditSummary{ChannelIDs: ids},
	}}
	pool := &connection.Pool{ID: 100, Name: "p100", QuotaPerUnit: 500000, API: api}
	set := connection.Fixed(pool)
	p := &Pusher{
		DB:     refreshDB(t),
		Pools:  func() *connection.Pools { return set },
		Budget: syncinfra.NewStrictBudget(500, time.Hour),
		Egress: syncinfra.NewEgressPool(nil),
	}
	for i, id := range ids {
		seedPlacement(t, p.DB, 9400+i, 100, "created", idPtr(id))
	}

	p.RealtimeTick(context.Background())

	if len(api.read) != auditReadCap {
		t.Fatalf("read %d channels by id, want the cap %d", len(api.read), auditReadCap)
	}
	for i, id := range api.read {
		if id != ids[i] {
			t.Fatalf("read #%d = channel %d, want %d (the newest entries first)", i, id, ids[i])
		}
	}
}

// 失联归因：审计事件的操作者与池的服务身份比对——他人 = 在投放上留
// external_note（失联渠道页「来源」列的数据源），且他人禁用照旧登记账单
// 核对；我方回声 = 只刷缓存不留痕；旧行无操作者 = 不留痕（来源不明）。
func TestRealtimeAuditAttributesExternalChanges(t *testing.T) {
	base := &multiPageAPI{rows: map[int]*newapi.Channel{
		71: {ID: 71, Status: 2, UsedQuota: 10}, // 他人改的
		72: {ID: 72, Status: 1, UsedQuota: 20}, // 我方推送的回声
		73: {ID: 73, Status: 1, UsedQuota: 30}, // 旧行无操作者
	}}
	api := &fastPoolAPI{
		multiPageAPI: base,
		exportErr:    newapi.ErrExportUnsupported,
		auditSum: newapi.ChannelAuditSummary{
			ChannelIDs: []int{71, 72, 73},
			Events: []newapi.ChannelAuditEvent{
				{ChannelID: 71, Action: "channel.status_update", Username: "ops-alice", At: 100},
				{ChannelID: 72, Action: "channel.update", Username: "svc-connector", At: 101},
				{ChannelID: 73, Action: "channel.update", At: 102},
			},
		},
	}
	pool := &connection.Pool{ID: 100, Name: "p100", QuotaPerUnit: 500000, ServiceIdentity: "svc-connector", API: api}
	set := connection.Fixed(pool)
	p := &Pusher{
		DB:     refreshDB(t),
		Pools:  func() *connection.Pools { return set },
		Budget: syncinfra.NewStrictBudget(50, time.Hour),
		Egress: syncinfra.NewEgressPool(nil),
	}
	seedPlacement(t, p.DB, 9401, 100, "created", idPtr(71))
	seedPlacement(t, p.DB, 9402, 100, "created", idPtr(72))
	seedPlacement(t, p.DB, 9403, 100, "created", idPtr(73))

	p.RealtimeTick(context.Background())

	var ext, mine, legacy models.ChannelPlacement
	if err := p.DB.Where("channel_id = ?", 9401).First(&ext).Error; err != nil {
		t.Fatalf("reload external: %v", err)
	}
	if !strings.Contains(ext.ExternalNote, "ops-alice") {
		t.Fatalf("他人改动应留归因, 得 %q", ext.ExternalNote)
	}
	if err := p.DB.Where("channel_id = ?", 9402).First(&mine).Error; err != nil {
		t.Fatalf("reload mine: %v", err)
	}
	if mine.ExternalNote != "" {
		t.Fatalf("我方回声不应留归因, 得 %q", mine.ExternalNote)
	}
	if err := p.DB.Where("channel_id = ?", 9403).First(&legacy).Error; err != nil {
		t.Fatalf("reload legacy: %v", err)
	}
	if legacy.ExternalNote != "" {
		t.Fatalf("无操作者的旧行不应留归因, 得 %q", legacy.ExternalNote)
	}
	var bc models.BillCheck
	if err := p.DB.Where("channel_id = ?", 9401).First(&bc).Error; err != nil {
		t.Fatalf("他人禁用照旧登记账单核对, err=%v", err)
	}
}

// 每日兜底 sweep：窗口内已关闭的账单核对被重读并只向前折叠——
// 迟到入账折进缓存；更低的读数不得把快照拉回去。
func TestSweepRecentBillChecksFoldsForward(t *testing.T) {
	db := refreshDB(t)
	if err := db.Create(&models.Channel{Id: 9501, OwnerUserId: 9, Name: "ch9501"}).Error; err != nil {
		t.Fatalf("seed channel: %v", err)
	}
	cachedJSON := []byte(`{"id":55,"name":"ch9501","status":1,"used_quota":100}`)
	if err := db.Create(&models.ChannelPlacement{ChannelId: 9501, PoolId: 100, State: "created",
		NewapiChannelId: idPtr(55), StateJson: cachedJSON}).Error; err != nil {
		t.Fatalf("seed placement: %v", err)
	}
	if err := db.Create(&models.BillCheck{ChannelId: 9501, PoolId: 100, NewApiId: 55,
		Done: true, FirstSeen: time.Now().Unix(), Until: time.Now().Unix()}).Error; err != nil {
		t.Fatalf("seed bill check: %v", err)
	}

	fake := &statAPI{stat: newapi.LogStat{Quota: 250}}
	pool := &connection.Pool{ID: 100, Name: "p100", QuotaPerUnit: 500000, API: fake}
	p := &Pusher{DB: db, Pools: func() *connection.Pools { return connection.Fixed(pool) }}

	p.sweepRecentBillChecks(context.Background())

	var pl models.ChannelPlacement
	if err := db.Where("channel_id = ?", 9501).First(&pl).Error; err != nil {
		t.Fatalf("reload placement: %v", err)
	}
	var cachedRow newapi.Channel
	if err := json.Unmarshal(pl.StateJson, &cachedRow); err != nil {
		t.Fatalf("parse state json: %v", err)
	}
	if cachedRow.UsedQuota != 250 {
		t.Fatalf("迟到入账应折进投放缓存, 得 %v", cachedRow.UsedQuota)
	}
	var ch models.Channel
	if err := db.First(&ch, "id = ?", 9501).Error; err != nil {
		t.Fatalf("reload channel: %v", err)
	}
	if ch.CachedUsedQuota == nil || *ch.CachedUsedQuota < 250 {
		t.Fatalf("渠道合并读数应 >= 250, 得 %v", ch.CachedUsedQuota)
	}

	// 只向前：更低的站点读数不得回退快照。上一趟刚盖过戳，把戳拨回一个
	// 周期之前——下一趟才会再读它。
	fake.stat = newapi.LogStat{Quota: 50}
	if err := db.Model(&models.BillCheck{}).Where("channel_id = ?", 9501).
		UpdateColumn("due_at", time.Now().Add(-2*channels.BillCheckEvery).Unix()).Error; err != nil {
		t.Fatal(err)
	}
	p.sweepRecentBillChecks(context.Background())
	if fake.calls != 2 {
		t.Fatalf("log-stat read %d times over two sweeps, want 2", fake.calls)
	}
	var again models.ChannelPlacement
	if err := db.Where("channel_id = ?", 9501).First(&again).Error; err != nil {
		t.Fatalf("reload placement: %v", err)
	}
	var still newapi.Channel
	if err := json.Unmarshal(again.StateJson, &still); err != nil {
		t.Fatalf("parse state json: %v", err)
	}
	if still.UsedQuota != 250 {
		t.Fatalf("低读数不得回退快照, 得 %v", still.UsedQuota)
	}
}
