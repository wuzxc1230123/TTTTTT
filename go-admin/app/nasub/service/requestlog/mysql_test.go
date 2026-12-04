package requestlog

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	gormlogger "gorm.io/gorm/logger"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/newapi"
)

// TestOnMySQL runs what only a MySQL has: the day partitions of the detail
// table (the migration's DDL, the maintenance that extends and drops them,
// rows vanishing with their partition), the upserts on real keys, and the
// detail page's plan — the index walk the page depends on.
//
// Opt-in, because it needs a server. Point it at a scratch database whose name
// says so (it holds "test" or "scratch"); the test drops and recreates the
// request-log tables there:
//
//	REQUESTLOG_MYSQL_DSN='root:pass@tcp(127.0.0.1:3306)/reqlog_scratch?parseTime=true' \
//	  go test ./app/nasub/service/requestlog/ -run TestOnMySQL -count=1 -v
func TestOnMySQL(t *testing.T) {
	dsn := os.Getenv("REQUESTLOG_MYSQL_DSN")
	if dsn == "" {
		t.Skip("set REQUESTLOG_MYSQL_DSN to a scratch database to run this")
	}
	lower := strings.ToLower(dsn)
	if !strings.Contains(lower, "test") && !strings.Contains(lower, "scratch") {
		t.Fatalf("refusing to run: the database name must hold \"test\" or \"scratch\" (the tables it uses are dropped)")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if db.Dialector.Name() != "mysql" {
		t.Fatalf("dialect = %s, want mysql", db.Dialector.Name())
	}
	ctx := context.Background()

	// A clean slate, and the same when done: only the tables this test makes.
	tables := []string{"nasub_request_log", "nasub_request_log_hour", "nasub_request_log_cursor",
		"nasub_supply", "nasub_channel", "nasub_channel_placement", "sys_user"}
	drop := func() {
		for _, tbl := range tables {
			if err := db.Exec("DROP TABLE IF EXISTS `" + tbl + "`").Error; err != nil {
				t.Fatalf("drop %s: %v", tbl, err)
			}
		}
	}
	drop()
	t.Cleanup(drop)
	if err := db.AutoMigrate(&models.RequestLog{}, &models.RequestLogHour{}, &models.RequestLogCursor{},
		&models.Supply{}, &models.Channel{}, &models.ChannelPlacement{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Exec(`CREATE TABLE sys_user (user_id BIGINT PRIMARY KEY, username VARCHAR(64), create_by BIGINT)`).Error; err != nil {
		t.Fatalf("create sys_user: %v", err)
	}

	now := time.Now().Unix()
	today := models.RequestLogDayStart(now)

	// ── The migration's DDL: day partitions, laid by the statement the
	// migration runs, read back by the worker's own reader.
	if err := db.Exec(models.RequestLogPartitionDDL(today-DefaultKeepDays*day, today+3*day)).Error; err != nil {
		t.Fatalf("partition: %v", err)
	}
	parts, err := partitions(ctx, db)
	if err != nil {
		t.Fatalf("list partitions: %v", err)
	}
	if len(parts) != 19 || parts[0].name != models.RequestLogPartitionName(today-DefaultKeepDays*day) ||
		parts[0].bound != today-(DefaultKeepDays-1)*day || parts[18].bound != today+4*day {
		t.Fatalf("partitions after the migration = %+v", parts)
	}

	// ── One channel of this system on one pool.
	sp := 3
	batch := models.Supply{OwnerUserId: 9, AdminId: 5, Label: "alpha", Type: 1, Status: 1, Models: "gpt-x"}
	batch.Id = sp
	if err := db.Create(&batch).Error; err != nil {
		t.Fatalf("seed supply: %v", err)
	}
	if err := db.Create(&models.Channel{Id: 9201, OwnerUserId: 9, SupplyId: &sp, Name: "alpha-1", WantStatus: 1}).Error; err != nil {
		t.Fatalf("seed channel: %v", err)
	}
	if err := db.Create(&models.ChannelPlacement{ChannelId: 9201, PoolId: 7, State: models.PlacementCreated,
		NewapiChannelId: idPtr(55)}).Error; err != nil {
		t.Fatalf("seed placement: %v", err)
	}
	// A row on the retention's first day, straight into what is now the oldest
	// partition: dropping the partition must take it along.
	old := models.RequestLog{PoolId: 7, CreatedAt: today - DefaultKeepDays*day + 100, LogId: 1, SupplyId: 3, ChannelId: 9201,
		OwnerUserId: 9, Type: models.RequestLogConsume, ModelName: "gpt-x", Quota: 9}
	if err := db.Create(&old).Error; err != nil {
		t.Fatalf("seed the old row: %v", err)
	}
	stale := models.RequestLogHour{SupplyId: 3, Hour: today - (DefaultKeepDays+1)*day, ChannelId: 9201, OwnerUserId: 9, Requests: 1}
	if err := db.Create(&stale).Error; err != nil {
		t.Fatalf("seed the stale rollup row: %v", err)
	}

	// ── The sync on real keys: rows and cursor in one transaction, the second
	// copy of a re-read dropped by the primary key of a partitioned table.
	s := &Syncer{DB: db, Keep: testKeep, Now: func() time.Time { return time.Unix(now, 0) }}
	plan, err := s.Plan(ctx, 7, now)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	for _, r := range []newapi.LogRow{
		{ID: 9, CreatedAt: now - 5, Type: models.RequestLogConsume, ChannelID: 55, ModelName: "gpt-x", Quota: 50, PromptTokens: 10, CompletionTokens: 5, UseTime: 2},
		{ID: 8, CreatedAt: now - 40, Type: models.RequestLogConsume, ChannelID: 55, ModelName: "gpt-x", Quota: 5, PromptTokens: 1, CompletionTokens: 1, UseTime: 4},
		{ID: 7, CreatedAt: now - 45, Type: newapi.LogTypeError, ChannelID: 55, ModelName: "gpt-x"},
	} {
		if err := s.Take(ctx, 7, r); err != nil {
			t.Fatalf("take: %v", err)
		}
	}
	if n, err := s.Commit(ctx, 7, plan, now, true); err != nil || n != 2 {
		t.Fatalf("commit: n=%d err=%v", n, err)
	}
	again := &Syncer{DB: db, Keep: testKeep, Now: func() time.Time { return time.Unix(now, 0) }}
	plan2, _ := again.Plan(ctx, 7, now+10)
	for _, r := range []newapi.LogRow{
		{ID: 9, CreatedAt: now - 5, Type: models.RequestLogConsume, ChannelID: 55, ModelName: "gpt-x", Quota: 50},
		{ID: 8, CreatedAt: now - 40, Type: models.RequestLogConsume, ChannelID: 55, ModelName: "gpt-x", Quota: 5},
	} {
		_ = again.Take(ctx, 7, r)
	}
	if n, err := again.Commit(ctx, 7, plan2, 0, true); err != nil || n != 0 {
		t.Fatalf("re-read on mysql: n=%d err=%v, want the keys to drop the second copy", n, err)
	}
	var live int64
	db.Model(&models.RequestLog{}).Where("created_at >= ?", today).Count(&live)
	if live != 2 {
		t.Fatalf("%d rows of today, want 2", live)
	}

	// ── The rollup's upsert: twice is still two requests, not four. (The stale
	// hour row seeded above stays until maintenance runs, further down.)
	for range 2 {
		if err := RollupRound(ctx, db, now, testKeep); err != nil {
			t.Fatalf("rollup: %v", err)
		}
	}
	var hour []models.RequestLogHour
	db.Where("supply_id = ? AND hour >= ?", 3, today).Find(&hour)
	if len(hour) != 1 || hour[0].Requests != 2 || hour[0].Quota != 55 || hour[0].PromptTokens != 11 {
		t.Fatalf("rollup on mysql = %+v", hour)
	}

	// ── The page: the main table off the rollup, the detail by cursor.
	page, err := Supplies(ctx, db, SuppliesQuery{Start: now - 3600, End: now + 3600, QuotaPerUnit: 100})
	if err != nil || page.Count != 1 || page.List[0].Requests != 2 || page.List[0].Used != 0.55 {
		t.Fatalf("supplies = %+v err=%v", page, err)
	}
	first, err := Logs(ctx, db, LogsQuery{SupplyID: 3, Start: now - 3600, End: now + 3600, Limit: 1})
	if err != nil || len(first.List) != 1 || first.Next == nil || first.List[0].LogID != 9 {
		t.Fatalf("detail page 1 = %+v err=%v", first, err)
	}
	second, err := Logs(ctx, db, LogsQuery{SupplyID: 3, Start: now - 3600, End: now + 3600, Limit: 1, Cursor: *first.Next})
	if err != nil || len(second.List) != 1 || second.Next != nil || second.List[0].LogID != 8 {
		t.Fatalf("detail page 2 = %+v err=%v", second, err)
	}

	// ── The detail page's plan: one backward walk of the batch index, LIMIT
	// rows deep, on the few partitions the range touches.
	captured := &sqlCapture{Interface: gormlogger.Discard}
	sess := db.Session(&gorm.Session{Logger: captured})
	if _, err := Logs(ctx, sess, LogsQuery{SupplyID: 3, Start: now - 7*day, End: now + 3600, Limit: 20}); err != nil {
		t.Fatalf("detail for the plan: %v", err)
	}
	var stmt string
	var vars []any
	for i, q := range captured.sql {
		if strings.Contains(q, "FROM `nasub_request_log`") {
			stmt, vars = q, captured.vars[i]
		}
	}
	if stmt == "" {
		t.Fatalf("the detail statement was not captured: %v", captured.sql)
	}
	var explain []map[string]any
	if err := db.Raw("EXPLAIN "+stmt, vars...).Scan(&explain).Error; err != nil || len(explain) == 0 {
		t.Fatalf("explain: %v (%d rows)", err, len(explain))
	}
	row := explain[0]
	if key := fmt.Sprint(row["key"]); key != "idx_nasub_request_log_supply" {
		t.Fatalf("the detail page reads through %s, want idx_nasub_request_log_supply: %v", key, row)
	}
	if extra := fmt.Sprint(row["Extra"]); strings.Contains(extra, "filesort") {
		t.Fatalf("the detail page sorts its rows instead of walking the index: %v", row)
	}
	touched := fmt.Sprint(row["partitions"])
	if touched == "" || len(strings.Split(touched, ",")) > 9 {
		t.Fatalf("the range did not prune the partitions: %q (want about 7 of 19): %v", touched, row)
	}

	// ── Maintenance: today only the stale rollup row goes (it predates the
	// retention's first day); a day later the oldest partition goes with the
	// row in it, and a new day is added in its place.
	rep, err := Maintain(ctx, db, testKeep, now)
	if err != nil || rep.PartitionsAdded != 0 || rep.PartitionsDropped != 0 || rep.HourRowsDeleted != 1 {
		t.Fatalf("maintain today = %+v err=%v, want only the stale rollup row gone", rep, err)
	}
	rep, err = Maintain(ctx, db, testKeep, now+day)
	if err != nil || rep.PartitionsAdded != 1 || rep.PartitionsDropped != 1 || rep.HourRowsDeleted != 0 {
		t.Fatalf("maintain a day later = %+v err=%v", rep, err)
	}
	var gone int64
	db.Model(&models.RequestLog{}).Where("created_at < ?", today).Count(&gone)
	if gone != 0 {
		t.Fatalf("%d rows survived their partition", gone)
	}
	if parts, err = partitions(ctx, db); err != nil || len(parts) != 19 {
		t.Fatalf("partitions after maintenance = %d err=%v, want 19", len(parts), err)
	}
}

// sqlCapture keeps every statement a session runs with its variables, so the
// page's real query can be explained. gorm hands the variables over inside
// the Trace callback (through ParamsFilter), so Trace has to run it.
type sqlCapture struct {
	gormlogger.Interface
	sql  []string
	vars [][]any
}

func (c *sqlCapture) Trace(_ context.Context, _ time.Time, fc func() (string, int64), _ error) {
	_, _ = fc()
}

func (c *sqlCapture) ParamsFilter(_ context.Context, sql string, params ...any) (string, []any) {
	c.sql = append(c.sql, sql)
	c.vars = append(c.vars, params)
	return sql, nil
}
