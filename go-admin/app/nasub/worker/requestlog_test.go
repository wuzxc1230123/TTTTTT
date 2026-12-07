package worker

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/requestlog"
	"go-admin/app/nasub/service/syncinfra"
)

// The request-log sync on its own ten-minute pass, apart from the realtime
// tick: the realtime spend stays on its consume export and never streams
// rows; the pass stores what has an owner, catches a backlog up window by
// window, flags a site without the export for good, and keeps what it read
// off a stream that broke.

const day = 24 * 3600

// streamAPI is a site that answers the row-streaming export: the rows it
// holds whose time falls in the asked window, newest first, then what the
// export says about itself (a count matching the rows it sent, the Date
// header). It can die mid-stream, as a site under load does.
type streamAPI struct {
	*fastPoolAPI
	rows      []newapi.LogRow
	err       error // answered after the rows were handed over
	breakAt   int   // the stream dies after this many rows; 0 = never
	misreport int   // when set, the final envelope claims this count instead of the rows sent
	served    int64 // the Date header
	asks      [][2]int64
}

func (f *streamAPI) StreamLogs(ctx context.Context, start, end int64, fn func(newapi.LogRow) error) (newapi.ExportStat, error) {
	f.asks = append(f.asks, [2]int64{start, end})
	stat := newapi.ExportStat{Reported: -1, Served: f.served}
	for _, r := range f.rows {
		if r.CreatedAt < start || r.CreatedAt >= end {
			continue
		}
		if f.breakAt > 0 && stat.Lines >= f.breakAt {
			return stat, errors.New("new-api GET /api/log/export: stream: unexpected EOF")
		}
		if err := fn(r); err != nil {
			return stat, err
		}
		stat.Lines++
	}
	if f.err != nil {
		return stat, f.err
	}
	stat.Reported = stat.Lines
	if f.misreport != 0 {
		stat.Reported = f.misreport
	}
	return stat, nil
}

// logPusher is a pusher with the request-log sync on, one pool, and the
// request-log tables in its database.
func logPusher(t *testing.T, poolID int64, api newapi.PoolAPI) *Pusher {
	t.Helper()
	db := refreshDB(t)
	if err := db.AutoMigrate(&models.RequestLog{}, &models.RequestLogCursor{}); err != nil {
		t.Fatalf("migrate the request log tables: %v", err)
	}
	pool := &connection.Pool{ID: poolID, Name: fmt.Sprintf("p%d", poolID), QuotaPerUnit: 500000, API: api}
	set := connection.Fixed(pool)
	p := &Pusher{
		DB:     db,
		Pools:  func() *connection.Pools { return set },
		Budget: syncinfra.NewStrictBudget(500, time.Hour),
		Egress: syncinfra.NewEgressPool(nil),
	}
	p.ensureMaps()
	p.LogSync = &requestlog.Syncer{DB: db, Keep: requestlog.DefaultKeepDays * 24 * time.Hour}
	return p
}

// seedOwned places a channel with a batch and an owner on a site.
func seedOwned(t *testing.T, p *Pusher, channelID int, poolID int64, newapiID, supply, owner int) {
	t.Helper()
	sp := supply
	if err := p.DB.Create(&models.Channel{Id: channelID, OwnerUserId: owner, SupplyId: &sp,
		Name: fmt.Sprintf("ch%d", channelID), WantStatus: 1}).Error; err != nil {
		t.Fatalf("seed channel %d: %v", channelID, err)
	}
	if err := p.DB.Create(&models.ChannelPlacement{ChannelId: channelID, PoolId: poolID, State: models.PlacementCreated,
		NewapiChannelId: idPtr(newapiID)}).Error; err != nil {
		t.Fatalf("seed placement %d: %v", channelID, err)
	}
}

func storedLogs(t *testing.T, p *Pusher) []models.RequestLog {
	t.Helper()
	var rows []models.RequestLog
	if err := p.DB.Order("created_at, log_id").Find(&rows).Error; err != nil {
		t.Fatalf("read the request logs: %v", err)
	}
	return rows
}

func cursorRow(t *testing.T, p *Pusher, poolID int64) models.RequestLogCursor {
	t.Helper()
	var c models.RequestLogCursor
	if err := p.DB.Where("pool_id = ?", poolID).First(&c).Error; err != nil {
		t.Fatalf("read the cursor: %v", err)
	}
	return c
}

// site is the fake site every pass test talks to: channel 55 is ours.
func site(now int64, rows ...newapi.LogRow) *streamAPI {
	return &streamAPI{fastPoolAPI: &fastPoolAPI{
		multiPageAPI: &multiPageAPI{rows: map[int]*newapi.Channel{55: {ID: 55, Status: 1, UsedQuota: 777}}},
	}, served: now, rows: rows}
}

func consume(id, at int64, channel int, quota int64) newapi.LogRow {
	return newapi.LogRow{ID: id, CreatedAt: at, Type: newapi.LogTypeConsume, ChannelID: channel,
		ModelName: "gpt-x", Quota: quota, PromptTokens: 10, CompletionTokens: 5, UseTime: 2}
}

func TestRealtimeTickStaysOnTheConsumeExport(t *testing.T) {
	// 同步开着也不例外：实时刷新照旧走它自己的消费导出，从不逐行拉流。
	now := time.Now().Unix()
	api := site(now, consume(9, now-5, 55, 500))
	api.exportDeltas = []newapi.LogDelta{{ChannelID: 55, QuotaSum: 777, Count: 3}}
	p := logPusher(t, 98, api)
	seedOwned(t, p, 9201, 98, 55, 3, 9)

	p.RealtimeTick(context.Background())

	if len(api.asks) != 0 || api.exportCalls != 1 {
		t.Fatalf("stream asks = %v, consume exports = %d, want the realtime tick on its consume export only", api.asks, api.exportCalls)
	}
	var ch models.Channel
	p.DB.First(&ch, "id = ?", 9201)
	if ch.CachedUsedQuota == nil || *ch.CachedUsedQuota != 777 {
		t.Fatalf("channel 9201 quota = %v, want 777", ch.CachedUsedQuota)
	}
	if n := len(storedLogs(t, p)); n != 0 {
		t.Fatalf("the realtime tick stored %d request-log rows", n)
	}
}

func TestRequestLogTickStoresTheOwnedConsumeRows(t *testing.T) {
	now := time.Now().Unix()
	api := site(now,
		consume(9, now-40, 55, 500),
		newapi.LogRow{ID: 8, CreatedAt: now - 50, Type: newapi.LogTypeError, ChannelID: 55, ModelName: "gpt-x"}, // 错误日志：不是请求的用量，不存
		newapi.LogRow{ID: 7, CreatedAt: now - 55, Type: newapi.LogTypeRefund, ChannelID: 55},                    // 退款：记账，不是请求
		newapi.LogRow{ID: 6, CreatedAt: now - 60, Type: newapi.LogTypeTopup, ChannelID: 55},                     // 充值日志
		consume(5, now-70, 999, 5), // 站点上别人的渠道：没有归属
		consume(4, now-100, 55, 5),
	)
	p := logPusher(t, 98, api)
	seedOwned(t, p, 9201, 98, 55, 3, 9)

	p.RequestLogSitePass(context.Background(), 98)

	// 一次导出盖住「上一轮游标 − 重叠」到「现在 − 结算期」；不碰实时消耗。
	if len(api.asks) != 1 || api.exportCalls != 0 {
		t.Fatalf("stream asks = %v, consume exports = %d, want one export and none", api.asks, api.exportCalls)
	}
	// worker 用它自己的时钟，可能比测试的 now 晚一两秒：窗口两头都留出这个余量。
	ask := api.asks[0]
	if end := time.Now().Unix() - 30; ask[1]-ask[0] != 120 || ask[1] < now-30 || ask[1] > end {
		t.Fatalf("window = %v, want [now − 150, now − 30): the settle plus one overlap", ask)
	}
	rows := storedLogs(t, p)
	if len(rows) != 2 || rows[0].LogId != 4 || rows[1].LogId != 9 || rows[1].SupplyId != 3 ||
		rows[1].OwnerUserId != 9 || rows[1].ChannelId != 9201 || rows[1].Quota != 500 {
		t.Fatalf("stored = %+v, want the two consume rows of our channel", rows)
	}
	if c := cursorRow(t, p, 98); c.CursorAt < now-30 || c.CursorAt > ask[1] || c.LastError != "" {
		t.Fatalf("cursor = %+v, want it at the window's end %d", c, ask[1])
	}
	if p.cur(98).realtimeAt != 0 {
		t.Fatalf("the sync moved the realtime cursor to %d", p.cur(98).realtimeAt)
	}

	// 下一轮（十分钟后）：窗口从上一轮游标回退一个重叠期起，重读的那一行被键挡掉。
	p.RequestLogSitePass(context.Background(), 98)
	if len(api.asks) != 2 || api.asks[1][0] != ask[1]-120 {
		t.Fatalf("second pass asks = %v, want it to start a window − overlap after the last one", api.asks)
	}
	if n := len(storedLogs(t, p)); n != 2 {
		t.Fatalf("%d rows after a re-read, want the same 2", n)
	}
}

func TestRequestLogTickCatchesUpInOnePass(t *testing.T) {
	now := time.Now().Unix()
	api := site(now, consume(9, now-40, 55, 500))
	p := logPusher(t, 98, api)
	seedOwned(t, p, 9201, 98, 55, 3, 9)
	// 落后两小时：一轮里一个窗口接一个窗口地读，直到追上。
	if err := p.DB.Create(&models.RequestLogCursor{PoolId: 98, CursorAt: now - 7200}).Error; err != nil {
		t.Fatalf("seed cursor: %v", err)
	}

	p.RequestLogSitePass(context.Background(), 98)

	if len(api.asks) != 3 {
		t.Fatalf("stream asks = %v, want three windows in one pass", api.asks)
	}
	// 每个窗口至多一小时，首尾相接（后一个窗口回退一个重叠期接上前一个）。
	for i, ask := range api.asks {
		if i == 0 && ask != [2]int64{now - 7200 - 120, now - 7200 - 120 + 3600} {
			t.Fatalf("first window = %v", ask)
		}
		if i > 0 && (ask[0] != api.asks[i-1][1]-120 || ask[1]-ask[0] > 3600) {
			t.Fatalf("window %d = %v does not follow %v", i, ask, api.asks[i-1])
		}
	}
	if c := cursorRow(t, p, 98); c.CursorAt < now-30 || c.CursorAt > time.Now().Unix()-30 {
		t.Fatalf("cursor = %d after the pass, want it current (about %d)", c.CursorAt, now-30)
	}
	if rows := storedLogs(t, p); len(rows) != 1 {
		t.Fatalf("stored = %+v, want the row of the newest window", rows)
	}
}

func TestRequestLogTickBoundsABacklogPerPass(t *testing.T) {
	now := time.Now().Unix()
	api := site(now)
	p := logPusher(t, 98, api)
	seedOwned(t, p, 9201, 98, 55, 3, 9)
	// 落后 10 天（保留期之内）：一轮最多读 requestLogMaxWindows 个窗口，其余留给下一轮。
	if err := p.DB.Create(&models.RequestLogCursor{PoolId: 98, CursorAt: now - 10*day}).Error; err != nil {
		t.Fatalf("seed cursor: %v", err)
	}
	p.RequestLogSitePass(context.Background(), 98)
	if len(api.asks) != requestLogMaxWindows {
		t.Fatalf("stream asks = %d, want the pass capped at %d windows", len(api.asks), requestLogMaxWindows)
	}
	// 每个窗口一小时，下一个窗口从上一个的尾回退一个重叠期接上：这一轮读了
	// 12 × (3600 − 120) 秒的欠账，游标停在最后一个窗口的尾。
	last := api.asks[len(api.asks)-1]
	want := now - 10*day + int64(requestLogMaxWindows)*(3600-120)
	if c := cursorRow(t, p, 98); c.CursorAt != last[1] || last[1] != want {
		t.Fatalf("cursor = %d, window ends at %d, want the end of the twelfth window %d", c.CursorAt, last[1], want)
	}

	// 追上之前不再重复读已经读过的那段：每个窗口都从上一轮停下的地方接着。
	before := len(api.asks)
	p.RequestLogSitePass(context.Background(), 98)
	if len(api.asks) != before+requestLogMaxWindows || api.asks[before][0] != last[1]-120 {
		t.Fatalf("the second pass did not resume where the first stopped: %v", api.asks[before])
	}
}

func TestRequestLogTickUnsupportedMarksThePoolForGood(t *testing.T) {
	api := site(time.Now().Unix())
	api.err = newapi.ErrExportUnsupported
	p := logPusher(t, 98, api)

	p.RequestLogSitePass(context.Background(), 98)
	p.RequestLogSitePass(context.Background(), 98)

	if !p.driver.Flag(98, "export") || len(api.asks) != 1 {
		t.Fatalf("exportDisabled = %v after %d stream asks, want one probe and then no more", p.driver.Flag(98, "export"), len(api.asks))
	}
	if c := cursorRow(t, p, 98); !c.Unsupported || c.LastError == "" {
		t.Fatalf("cursor = %+v, want the pool marked unsupported with the reason", c)
	}
	if n := len(storedLogs(t, p)); n != 0 {
		t.Fatalf("%d rows stored for an unsupported site", n)
	}
}

func TestRequestLogTickKeepsWhatABrokenStreamRead(t *testing.T) {
	now := time.Now().Unix()
	api := site(now, consume(9, now-40, 55, 500), consume(8, now-60, 55, 5), consume(7, now-100, 55, 5))
	p := logPusher(t, 98, api)
	seedOwned(t, p, 9201, 98, 55, 3, 9)

	// 流在两行之后断掉（流是从新到旧的：最新的两行读到了，最旧的没有）。
	// 读到的入库、存档点落在已读到的最旧一行之前，原因记在游标行上。
	api.breakAt = 2
	p.RequestLogSitePass(context.Background(), 98)
	if rows := storedLogs(t, p); len(rows) != 2 || rows[0].LogId != 8 || rows[1].LogId != 9 {
		t.Fatalf("after the broken stream: %+v, want the two rows it read", rows)
	}
	if c := cursorRow(t, p, 98); c.CursorAt != now-60-1 || c.LastError == "" {
		t.Fatalf("cursor = %+v, want the checkpoint at the oldest read second − 1 (%d) and the reason on record", c, now-61)
	}

	// 站点恢复：下一轮从存档点接着读，三行齐了，错误清掉，游标推到窗口尾。
	api.breakAt = 0
	p.RequestLogSitePass(context.Background(), 98)
	if rows := storedLogs(t, p); len(rows) != 3 || rows[0].LogId != 7 || rows[2].LogId != 9 {
		t.Fatalf("after the site recovered: %+v, want all 3 rows", rows)
	}
	if c := cursorRow(t, p, 98); c.LastError != "" || c.CursorAt < now-30 {
		t.Fatalf("after a good pass: %+v, want the cursor at the window's end and no error", c)
	}
}

func TestRequestLogTickGetsPastARowTheSiteAlwaysBreaksOn(t *testing.T) {
	// 流总断在同一行：读到的入库、存档点落在已读到的最旧一行之前，断点下
	// 的行记成欠账——第二轮补读窗在同一行再断，逃逸按读全算把欠账清了；
	// 第三轮的窗口照常向前：游标跟着现在走，不会永远停在这个存档点上；
	// 原因一直记在游标行上。
	now := time.Now().Unix()
	api := site(now, consume(9, now-40, 55, 500), consume(8, now-60, 55, 5), consume(7, now-100, 55, 5))
	api.breakAt = 2
	p := logPusher(t, 98, api)
	seedOwned(t, p, 9201, 98, 55, 3, 9)

	p.RequestLogSitePass(context.Background(), 98)
	if c := cursorRow(t, p, 98); c.CursorAt != now-60-1 {
		t.Fatalf("first pass: cursor = %d, want the checkpoint %d", c.CursorAt, now-61)
	}
	p.RequestLogSitePass(context.Background(), 98)
	if c := cursorRow(t, p, 98); c.CursorAt < now-60 || c.LastError == "" {
		t.Fatalf("second pass: %+v, want the debt settled and the break still on record", c)
	}
	p.RequestLogSitePass(context.Background(), 98)
	if c := cursorRow(t, p, 98); c.CursorAt < now-30 || c.LastError == "" {
		t.Fatalf("third pass: %+v, want the cursor past the window with the break still on record", c)
	}
	// 第二轮的补读窗只装得下断点那一行（假站按行数断，不足两行就断不了）：
	// 它被正常读入——新协议把旧逃逸放弃的行救了回来。
	if rows := storedLogs(t, p); len(rows) != 3 {
		t.Fatalf("stored = %+v, want all three rows (the debt replay read around the break)", rows)
	}
	// 四个窗口：第一轮向前（断）→ 第二轮补读窗（读完，欠账清）+ 同轮向前
	// 再读一窗（又断，逃逸把游标推到当前）→ 第三轮向前（还断，游标不动）。
	if len(api.asks) != 4 {
		t.Fatalf("stream asks = %v, want four windows over three passes", api.asks)
	}
}

func TestRequestLogTickLeavesPoolsItCannotRead(t *testing.T) {
	ctx := context.Background()
	// 客户端不能逐行导出的站点：不问、不算错、不落行。
	plain := &fastPoolAPI{multiPageAPI: &multiPageAPI{}}
	p := logPusher(t, 98, plain)
	p.RequestLogSitePass(ctx, 98)
	if plain.exportCalls != 0 || len(storedLogs(t, p)) != 0 {
		t.Fatalf("a pool without the stream export was asked: exports %d, rows %+v", plain.exportCalls, storedLogs(t, p))
	}

	// 已标记「站点没有导出」的站点（实时刷新探明的）：不再问，原因记在游标行上。
	now := time.Now().Unix()
	api := site(now, consume(9, now-40, 55, 500))
	p = logPusher(t, 98, api)
	p.ensureMaps()
	p.driver.SetFlag(98, "export", true)
	p.RequestLogSitePass(ctx, 98)
	if len(api.asks) != 0 {
		t.Fatalf("an unsupported pool was asked again: %v", api.asks)
	}
	if c := cursorRow(t, p, 98); !c.Unsupported || c.LastError == "" {
		t.Fatalf("cursor = %+v, want the reason on record whichever loop found the site has no export", c)
	}

	// 实时刷新正占着这个站点（同一个站点锁）：这一轮让开，下一轮的窗口本来就回退一个重叠期。
	p = logPusher(t, 98, api)
	lock := p.poolLock(98)
	lock.Lock()
	p.RequestLogSitePass(ctx, 98)
	lock.Unlock()
	if len(api.asks) != 0 {
		t.Fatalf("the pass exported a pool the realtime tick held: %v", api.asks)
	}
	p.RequestLogSitePass(ctx, 98)
	if len(api.asks) != 1 {
		t.Fatalf("stream asks = %v, want the pool read once it was free", api.asks)
	}
}

func TestRequestLogTickKeepsAMiscountedStreamsRows(t *testing.T) {
	// 站点自己报的行数对不上：读到的照样入库并存档（不是失败），这一轮就此
	// 打住——再读一遍还是这些行；实时游标碰都没碰。
	now := time.Now().Unix()
	api := site(now, consume(9, now-40, 55, 500), consume(8, now-60, 55, 5))
	api.misreport = 9
	p := logPusher(t, 98, api)
	seedOwned(t, p, 9201, 98, 55, 3, 9)

	p.RequestLogSitePass(context.Background(), 98)
	if len(api.asks) != 1 {
		t.Fatalf("stream asks = %v, want one: a stream that got through is not read again at once", api.asks)
	}
	if rows := storedLogs(t, p); len(rows) != 2 {
		t.Fatalf("stored = %+v, want both rows it read", rows)
	}
	if c := cursorRow(t, p, 98); c.CursorAt != now-60-1 {
		t.Fatalf("cursor = %+v, want the checkpoint at the oldest read second − 1 (%d)", c, now-61)
	}
	if p.cur(98).realtimeAt != 0 {
		t.Fatalf("the sync moved the realtime cursor to %d", p.cur(98).realtimeAt)
	}

	// 下一轮重读，站点还是这么报：读到的都在旧游标之前，流却已经从它们上面
	// 走过——这个窗口按读全算，游标走到窗口尾，不然会永远停在这个存档点；
	// 对不上的行数记在游标行上。
	p.RequestLogSitePass(context.Background(), 98)
	if c := cursorRow(t, p, 98); c.CursorAt < now-30 || c.LastError == "" {
		t.Fatalf("cursor = %+v, want it past the window and the miscount on record", c)
	}
	if n := len(storedLogs(t, p)); n != 2 {
		t.Fatalf("%d rows after the re-read, want the same 2", n)
	}
}
