package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/syncinfra"
	"gorm.io/gorm"
)

func TestSyncRegressionSameSecondBacklogMakesProgress(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	siteID := upload3(t, db, f, 1)
	markCreated(t, db)
	const now = int64(1800000000)
	for i := 1; i <= 600; i++ {
		f.logs = append(f.logs, keyLogShape{ID: int64(i), CreatedAt: now - 1000, Type: 2, ChannelID: 101, ModelName: "glm-4", Quota: 1})
	}
	syncer := &KeyLogSync{Service: logSvc(db), nowf: func() int64 { return now }}
	for round := 0; round < 3; round++ {
		resetSiteGuard()
		syncer = &KeyLogSync{Service: logSvc(db), nowf: func() int64 { return now }}
		syncer.Round(context.Background())
	}
	var count int64
	db.Model(&models.KeyRequestLog{}).Count(&count)
	var cursor models.KeyLogCursor
	db.First(&cursor, "site_id = ?", siteID)
	if count != 600 || cursor.BacklogFrom != 0 {
		t.Fatalf("after 3 rounds: rows=%d/600, backlog=%d (all 600 rows have timestamp %d)", count, cursor.BacklogFrom, now-1000)
	}
}

func TestSyncRegressionFiveLogFailuresTripCircuit(t *testing.T) {
	f := newFakeChannelSite(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/log/export" || r.URL.Path == "/api/log/" {
			w.WriteHeader(500)
			return
		}
		f.Config.Handler.ServeHTTP(w, r)
	}))
	defer upstream.Close()
	db := keysDB(t)
	siteID := upload3(t, db, f, 1)
	db.Model(&models.Site{}).Where("id = ?", siteID).Update("base_url", upstream.URL)
	markCreated(t, db)
	var site models.Site
	db.First(&site, siteID)
	resetSiteGuard()
	syncer := &KeyLogSync{Service: logSvc(db)}
	const now = int64(1800000000)
	for i := 0; i < 5; i++ {
		syncer.SyncSite(context.Background(), &site, now+int64(i*60))
	}
	if !LogSiteTripped(siteID, time.Unix(now+240, 0)) {
		t.Fatal("five consecutive HTTP 500 responses did not open the log circuit")
	}
}

func TestSyncRegressionSweepEventuallyVisitsGroup21(t *testing.T) {
	f := newFakeChannelSite(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/audit-") {
			if pos := strings.Index(r.URL.Path[1:], "/"); pos >= 0 {
				r.URL.Path = r.URL.Path[pos+1:]
			}
		}
		f.Config.Handler.ServeHTTP(w, r)
	}))
	defer upstream.Close()
	db := keysDB(t)
	sourceID := upload3(t, db, f, 2)
	templates := loadSubs(t, db)
	db.Where("1 = 1").Delete(&models.SupplyKeyChannel{})
	var source models.Site
	db.First(&source, sourceID)
	box, err := requireMasterBox()
	if err != nil {
		t.Fatal(err)
	}
	cred, err := openCredential(box, sourceID, source.Credential)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 21; i++ {
		site := source
		site.Id = 0
		site.Name = fmt.Sprintf("audit-site-%d", i)
		site.BaseUrl = fmt.Sprintf("%s/audit-%d", upstream.URL, i)
		if err := db.Create(&site).Error; err != nil {
			t.Fatal(err)
		}
		sealed, err := sealCredential(box, site.Id, "credential", cred)
		if err != nil {
			t.Fatal(err)
		}
		db.Model(&site).Update("credential", sealed)
		n := 1
		if i == 20 {
			n = 2
		}
		for j := 0; j < n; j++ {
			sub := templates[j]
			sub.Id = 0
			sub.SiteId = site.Id
			sub.NextAttemptAt = 0
			if err := db.Create(&sub).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	push := keyPushSvc(db)
	for round := 0; round < 3; round++ {
		resetSiteGuard()
		push.Sweep(context.Background())
	}
	var last []models.SupplyKeyChannel
	db.Order("site_id DESC").Limit(2).Find(&last)
	for _, row := range last {
		if row.State != models.SupplyKeyChannelCreated {
			t.Fatalf("group 21 still %s after 3 sweeps; preceding 20 groups each wait for a second key", row.State)
		}
	}
}

func TestSyncRegressionMergedDiscountSnapshotIsIdempotent(t *testing.T) {
	db := settlementsDB(t)
	seedSettlementWorld(t, db, "2026-12-08")
	db.Model(&adminmodels.SysUser{}).Where("user_id = ?", 103).Update("create_by", 101)
	if err := db.Create(&models.DiscountGroup{Name: "audit-sub", Enabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	var group models.DiscountGroup
	db.Where("name = ?", "audit-sub").First(&group)
	db.Create(&models.DiscountGroupItem{GroupId: group.Id, ChannelType: "openai", Name: "gpt-4o", Rate: 0.2})
	db.Create(&models.PortalProfile{UserId: 103, Level: models.LevelSub, DiscountGroupId: group.Id})
	s := settlementsSvc(db)
	if _, err := s.RunDaily(context.Background(), "2026-12-08", "audit", false); err != nil {
		t.Fatal(err)
	}
	var first models.SettlementBill
	db.Where("supplier_user_id = ?", 101).First(&first)
	if _, err := s.RunDaily(context.Background(), "2026-12-08", "audit", false); err != nil {
		t.Fatal(err)
	}
	var second models.SettlementBill
	db.First(&second, first.Id)
	if first.AmountUsd != second.AmountUsd {
		t.Fatalf("same logs and prices, first bill=%f, second bill=%f, snapshot=%s", first.AmountUsd, second.AmountUsd, first.RateSnapshot)
	}
}

func TestSyncRegressionStatusFalseAckKeepsIntent(t *testing.T) {
	f := newFakeChannelSite(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"success":true,"data":false}`)
			return
		}
		f.Config.Handler.ServeHTTP(w, r)
	}))
	defer upstream.Close()
	db := keysDB(t)
	siteID := upload3(t, db, f, 1)
	markCreated(t, db)
	db.Model(&models.Site{}).Where("id = ?", siteID).Update("base_url", upstream.URL)
	subs := loadSubs(t, db)
	db.Model(&models.SupplyKeyChannel{}).Where("id = ?", subs[0].Id).Updates(map[string]any{"status_dirty": true, "want_status": 2, "cached_status": 1})
	resetSiteGuard()
	keyPushSvc(db).ReconcileUpdates(context.Background())
	var row models.SupplyKeyChannel
	db.First(&row, subs[0].Id)
	if !row.StatusDirty {
		t.Fatalf("upstream changed=false, but status_dirty=%v and cached_status=%d", row.StatusDirty, row.CachedStatus)
	}
}

func TestSyncRegressionWithdrawAfterLostCreateAckCleansRemote(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	siteID := upload3(t, db, f, 2)
	subs := loadSubs(t, db)
	if err := db.Callback().Update().Before("gorm:update").Register("audit:lose-ack", func(tx *gorm.DB) {
		if values, ok := tx.Statement.Dest.(map[string]interface{}); ok && values["state"] == models.SupplyKeyChannelCreated {
			tx.AddError(fmt.Errorf("audit simulated local acknowledgement failure"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	resetSiteGuard()
	keyPushSvc(db).ProcessGroup(context.Background(), siteID, subs[0].RuleId)
	db.Callback().Update().Remove("audit:lose-ack")
	creates, _ := f.snapshot()
	if len(creates) != 1 {
		t.Fatalf("setup creates=%d", len(creates))
	}
	f.search = []listedChannelShape{{ID: 101, Name: creates[0].Channel.Name}}
	if err := keysSvc(db).Offline(context.Background(), 7, subs[0].SupplyKeyId); err != nil {
		t.Fatal(err)
	}
	dueNow(t, db)
	resetSiteGuard()
	keyPushSvc(db).ProcessGroup(context.Background(), siteID, subs[0].RuleId)
	resetSiteGuard()
	keyPushSvc(db).ReconcileUpdates(context.Background())
	var row models.SupplyKeyChannel
	db.First(&row, subs[0].Id)
	creates, _ = f.snapshot()
	if row.NewapiChannelId == nil && row.State == models.SupplyKeyChannelRemoved && f.deletes == 0 && f.setKeys == 0 {
		t.Fatalf("withdrawn key still in remote channel 101, local row=%s/id=nil; create calls=%d, remote cleanup=0", row.State, len(creates))
	}
}

func TestSyncRegressionExpiredPreviousHolderCannotRenew(t *testing.T) {
	db := keysDB(t)
	if err := db.AutoMigrate(&syncinfra.WorkerLease{}); err != nil {
		t.Fatal(err)
	}
	a := syncinfra.NewLease(db, "audit-a", syncinfra.LeaseSlotKeyLog)
	b := syncinfra.NewLease(db, "audit-b", syncinfra.LeaseSlotKeyLog)
	const now = int64(1800000000)
	if !a.Acquire(now) || !b.Acquire(now+121) {
		t.Fatal("setup lease takeover failed")
	}
	if a.Renew(now + 242) {
		t.Fatal("old A resumed and renewed after B had taken over and expired; old round is allowed to commit again")
	}
}

func TestSyncRegressionStateReadEventuallyReachesOlderChannels(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	upload3(t, db, f, 1)
	markCreated(t, db)
	for id := 1200; id >= 101; id-- {
		f.channels = append(f.channels, channelRowShape{ID: id, Name: fmt.Sprintf("channel-%d", id), Status: 3, UsedQuota: 123})
	}
	for round := 0; round < 3; round++ {
		resetSiteGuard()
		keyPushSvc(db).ReconcileStates(context.Background()) // Restart the worker between chunks.
	}
	var row models.SupplyKeyChannel
	db.Where("newapi_channel_id = ?", 101).First(&row)
	if row.CachedStatus != 3 {
		t.Fatalf("old channel 101 still cached_status=%d, cached_updated_at=%d after 3 rounds; remote has 1100 channels", row.CachedStatus, row.CachedUpdatedAt)
	}
}

func TestSyncRegressionFrozenBatchCannotAbsorbFreshRows(t *testing.T) {
	f := newFakeChannelSite(t)
	f.status = 500
	db := keysDB(t)
	siteID := upload3(t, db, f, 2)
	subs := loadSubs(t, db)
	resetSiteGuard()
	keyPushSvc(db).ProcessGroup(context.Background(), siteID, subs[0].RuleId)
	before := loadSubs(t, db)
	if before[0].PushBatchName == "" || before[0].PushBatchName != before[1].PushBatchName || before[2].PushBatchName != "" {
		t.Fatalf("batch was not frozen: %+v", before)
	}
	if err := db.Model(&models.Site{}).Where("id = ?", siteID).Update("proxy", "bad-proxy").Error; err != nil {
		t.Fatal(err)
	}
	dueNow(t, db)
	resetSiteGuard()
	keyPushSvc(db).ProcessGroup(context.Background(), siteID, subs[0].RuleId)
	paused := loadSubs(t, db)
	if paused[0].State != models.SupplyKeyChannelPending || paused[0].PushBatchName != before[0].PushBatchName {
		t.Fatalf("configuration failure abandoned unknown batch: %+v", paused[0])
	}
	if err := db.Model(&models.Site{}).Where("id = ?", siteID).Update("proxy", "").Error; err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.status = 0
	f.mu.Unlock()
	dueNow(t, db)
	resetSiteGuard()
	keyPushSvc(db).ProcessGroup(context.Background(), siteID, subs[0].RuleId)
	creates, _ := f.snapshot()
	if len(creates) != 2 || creates[0].Channel.Name != creates[1].Channel.Name || creates[1].Channel.Key != "sk-a\nsk-b" {
		t.Fatalf("retry changed its batch: %+v", creates)
	}
	after := loadSubs(t, db)
	if after[2].State != models.SupplyKeyChannelPending {
		t.Fatalf("fresh tail was absorbed: %+v", after[2])
	}
}

func TestSyncRegressionWithdrawPendingUnknownBatchRecoversFirst(t *testing.T) {
	f := newFakeChannelSite(t)
	f.status = 500
	db := keysDB(t)
	siteID := upload3(t, db, f, 2)
	subs := loadSubs(t, db)
	resetSiteGuard()
	keyPushSvc(db).ProcessGroup(context.Background(), siteID, subs[0].RuleId)
	creates, _ := f.snapshot()
	f.mu.Lock()
	f.search = []listedChannelShape{{ID: 101, Name: creates[0].Channel.Name}}
	f.mu.Unlock()
	if err := keysSvc(db).Offline(context.Background(), 7, subs[0].SupplyKeyId); err != nil {
		t.Fatal(err)
	}
	var pending models.SupplyKeyChannel
	if err := db.First(&pending, subs[0].Id).Error; err != nil {
		t.Fatal(err)
	}
	if pending.State != models.SupplyKeyChannelPending || !pending.WantDelete {
		t.Fatalf("unknown create prematurely removed: %+v", pending)
	}
	dueNow(t, db)
	resetSiteGuard()
	keyPushSvc(db).ProcessGroup(context.Background(), siteID, subs[0].RuleId)
	resetSiteGuard()
	keyPushSvc(db).ReconcileUpdates(context.Background())
	var after models.SupplyKeyChannel
	if err := db.First(&after, subs[0].Id).Error; err != nil {
		t.Fatal(err)
	}
	if after.NewapiChannelId == nil || after.State != models.SupplyKeyChannelRemoved || len(f.snapshotPuts()) == 0 {
		t.Fatalf("withdrawal was not delivered: %+v", after)
	}
}

func TestSyncRegressionBatchClaimWaitsForEveryMember(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	siteID := upload3(t, db, f, 2)
	subs := loadSubs(t, db)
	const now = int64(1800000000)
	if err := db.Model(&models.SupplyKeyChannel{}).Where("id IN ?", []int{subs[0].Id, subs[1].Id}).Updates(map[string]interface{}{"push_batch_name": "persisted-batch", "next_attempt_at": now}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&models.SupplyKeyChannel{}).Where("id = ?", subs[1].Id).Updates(map[string]interface{}{"state": models.SupplyKeyChannelPushing, "next_attempt_at": now + 100, "push_lease_token": "other-owner"}).Error; err != nil {
		t.Fatal(err)
	}
	owned, _, err := keyPushSvc(db).claimPushRows(context.Background(), siteID, subs[0].RuleId, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range owned {
		if row.PushBatchName == "persisted-batch" {
			t.Fatalf("claimed half of another worker's batch: %+v", owned)
		}
	}
}

func TestSyncRegressionLegacyMergedSnapshotRequiresExplicitReprice(t *testing.T) {
	db := settlementsDB(t)
	seedSettlementWorld(t, db, "2026-12-08")
	if err := db.Model(&adminmodels.SysUser{}).Where("user_id = ?", 103).Update("create_by", 101).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&models.PortalProfile{UserId: 103, Level: models.LevelSub}).Error; err != nil {
		t.Fatal(err)
	}
	s := settlementsSvc(db)
	if _, err := s.RunDaily(context.Background(), "2026-12-08", "seed", true); err != nil {
		t.Fatal(err)
	}
	var before models.SettlementBill
	if err := db.Where("supplier_user_id = ?", 101).First(&before).Error; err != nil {
		t.Fatal(err)
	}
	legacy := `{"1:openai:gpt-4o":0.5}`
	if err := db.Model(&before).Update("rate_snapshot", legacy).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.RunDaily(context.Background(), "2026-12-08", "automatic", false); err == nil {
		t.Fatal("ambiguous legacy prices were silently reused")
	}
	var after models.SettlementBill
	if err := db.First(&after, before.Id).Error; err != nil {
		t.Fatal(err)
	}
	if after.AmountUsd != before.AmountUsd || after.RateSnapshot != legacy {
		t.Fatalf("legacy bill was changed: %+v", after)
	}
	if _, err := s.RunDaily(context.Background(), "2026-12-08", "explicit", true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RunDaily(context.Background(), "2026-12-08", "automatic", false); err != nil {
		t.Fatal(err)
	}
}

func TestSyncRegressionFalseStatusAckCanBeConfirmedByRead(t *testing.T) {
	f := newFakeChannelSite(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			fmt.Fprint(w, `{"success":true,"data":false}`)
			return
		}
		if r.URL.Path == "/api/channel/101" {
			fmt.Fprint(w, `{"success":true,"data":{"id":101,"status":2}}`)
			return
		}
		f.Config.Handler.ServeHTTP(w, r)
	}))
	defer upstream.Close()
	db := keysDB(t)
	siteID := upload3(t, db, f, 1)
	markCreated(t, db)
	subs := loadSubs(t, db)
	if err := db.Model(&models.Site{}).Where("id = ?", siteID).Update("base_url", upstream.URL).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&models.SupplyKeyChannel{}).Where("id = ?", subs[0].Id).Updates(map[string]interface{}{"status_dirty": true, "want_status": 2}).Error; err != nil {
		t.Fatal(err)
	}
	resetSiteGuard()
	keyPushSvc(db).ReconcileUpdates(context.Background())
	var row models.SupplyKeyChannel
	if err := db.First(&row, subs[0].Id).Error; err != nil {
		t.Fatal(err)
	}
	if row.StatusDirty || row.CachedStatus != 2 {
		t.Fatalf("confirmed status remains pending: %+v", row)
	}
}

func TestSyncRegressionExpiredPushClaimCannotCreate(t *testing.T) {
	f := newFakeChannelSite(t)
	db := keysDB(t)
	siteID := upload3(t, db, f, 1)
	subs := loadSubs(t, db)
	const now = int64(1800000000)
	if err := db.Model(&models.SupplyKeyChannel{}).Where("id = ?", subs[0].Id).Updates(map[string]interface{}{"state": models.SupplyKeyChannelPushing, "push_lease_token": "expired-owner", "next_attempt_at": now - 1}).Error; err != nil {
		t.Fatal(err)
	}
	var row models.SupplyKeyChannel
	if err := db.First(&row, subs[0].Id).Error; err != nil {
		t.Fatal(err)
	}
	var site models.Site
	if err := db.First(&site, siteID).Error; err != nil {
		t.Fatal(err)
	}
	box, err := requireMasterBox()
	if err != nil {
		t.Fatal(err)
	}
	client, err := SiteClient(db, box, site)
	if err != nil {
		t.Fatal(err)
	}
	var key models.SupplyKey
	if err := db.First(&key, row.SupplyKeyId).Error; err != nil {
		t.Fatal(err)
	}
	push := keyPushSvc(db)
	push.nowf = func() int64 { return now }
	push.pushChunk(context.Background(), client, siteID, 14, []models.SupplyKeyChannel{row}, map[int]models.SupplyKey{key.Id: key}, box, "expired-owner")
	creates, _ := f.snapshot()
	if len(creates) != 0 {
		t.Fatalf("expired owner created %d channels", len(creates))
	}
}

func TestSyncRegressionUnfinishedPageBlocksSettlementAndBackfill(t *testing.T) {
	db := settlementsDB(t)
	seedSettlementWorld(t, db, "2026-12-08")
	_, end := billDay(t, "2026-12-08")
	channelID := 101
	if err := db.Create(&models.SupplyKeyChannel{SiteId: 1, SupplyKeyId: 1, NewapiChannelId: &channelID, State: models.SupplyKeyChannelCreated}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&models.KeyLogCursor{SiteId: 1, CursorAt: end + 1, NextPage: 6}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&models.Site{}).Where("id = ?", 1).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	logLag, _, ok := settlementsSvc(db).laggingSites(context.Background(), "2026-12-08", end)
	if !ok || len(logLag) != 1 || logLag[0] != 1 {
		t.Fatalf("unfinished page was considered ready: %v %v", logLag, ok)
	}
	if _, err := siteSvc(db).BackfillLogs(context.Background(), 1, end-1); err == nil {
		t.Fatal("manual backfill replaced an active pagination checkpoint")
	}
}
