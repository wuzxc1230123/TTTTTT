package worker

import (
	"context"
	"errors"
	"testing"
	"time"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/syncinfra"
)

// 账单核对的节奏归核对行。队列任务来早了（续期取整、与链撞车的另一个任务）
// 不读，只把自己重排到到点那一刻；读完没结，下一棒落在这行新的到点时刻上；
// 读失败或站点不可用，这一行同样推后一个周期——常规轮不会在它到点前再起
// 一条链。

func billWatchPusher(t *testing.T, api newapi.PoolAPI) (*Pusher, *connection.Pool) {
	t.Helper()
	pool := &connection.Pool{ID: 92, Name: "p92", QuotaPerUnit: 500000, API: api}
	p := &Pusher{
		DB:     refreshDB(t),
		Pools:  func() *connection.Pools { return connection.Fixed(pool) },
		Budget: syncinfra.NewStrictBudget(50, time.Hour),
		Egress: syncinfra.NewEgressPool(nil),
	}
	p.ensureMaps()
	return p, pool
}

// seedWatch 造一条核对行：到点时间 due、开始看守的时刻 firstSeen、上一次
// 读到的额度与连续相同的次数（两次即稳定）。
func seedWatch(t *testing.T, p *Pusher, channelID, newapiID int, due int64, firstSeen time.Time, lastQuota int64, stable int) {
	t.Helper()
	if err := p.DB.Create(&models.BillCheck{ChannelId: channelID, PoolId: 92, NewApiId: newapiID,
		Until: time.Now().Add(time.Hour).Unix(), DueAt: due, FirstSeen: firstSeen.Unix(),
		LastQuota: lastQuota, StableRead: stable, Reason: "disabled", TargetName: "ch"}).Error; err != nil {
		t.Fatalf("seed watch %d: %v", channelID, err)
	}
}

func watchOf(t *testing.T, p *Pusher, channelID int) models.BillCheck {
	t.Helper()
	var row models.BillCheck
	if err := p.DB.Where("channel_id = ?", channelID).First(&row).Error; err != nil {
		t.Fatalf("load watch %d: %v", channelID, err)
	}
	return row
}

func TestCheckOneBillWaitsForTheRowsDueTime(t *testing.T) {
	api := &statAPI{stat: newapi.LogStat{Quota: 500_000}}
	p, _ := billWatchPusher(t, api)
	ctx := context.Background()
	// 读到就结账的行（稳定的额度、已过下限），但还有一分钟才到点。
	due := time.Now().Add(time.Minute).Truncate(time.Second).Unix()
	seedWatch(t, p, 701, 44, due, time.Now().Add(-time.Hour), 500_000, 2)

	closed, after, err := p.CheckOneBill(ctx, 92, 701, 44)
	if closed || err != nil {
		t.Fatalf("ahead of the due time: closed=%v err=%v, want the watch left open", closed, err)
	}
	if api.calls != 0 {
		t.Fatalf("read %d times before the row was due, want none — the row's due time is the cadence", api.calls)
	}
	if after < time.Minute-billCheckSkew || after > time.Minute {
		t.Fatalf("retry after %v, want the time left until the row is due (about a minute)", after)
	}
	row := watchOf(t, p, 701)
	if row.Done || row.DueAt != due {
		t.Fatalf("row = done %v due %d, want untouched until it is due", row.Done, row.DueAt)
	}

	// 到点（容差之内）：照常读，照常结账。
	if err := p.DB.Model(&models.BillCheck{}).Where("channel_id = ?", 701).
		Update("due_at", time.Now().Unix()+1).Error; err != nil {
		t.Fatal(err)
	}
	closed, after, err = p.CheckOneBill(ctx, 92, 701, 44)
	if !closed || err != nil || after != 0 {
		t.Fatalf("once due: closed=%v after=%v err=%v, want read and settled", closed, after, err)
	}
	if api.calls != 1 {
		t.Fatalf("read %d times, want once", api.calls)
	}
}

func TestCheckOneBillSchedulesTheNextReadAtTheRowsDueTime(t *testing.T) {
	api := &statAPI{stat: newapi.LogStat{Quota: 500_000}}
	p, _ := billWatchPusher(t, api)
	// 刚开始看守：没过结账下限，读到稳定的额度也不结。
	seedWatch(t, p, 702, 45, time.Now().Unix()-1, time.Now(), 500_000, 0)

	closed, after, err := p.CheckOneBill(context.Background(), 92, 702, 45)
	if closed || err != nil || api.calls != 1 {
		t.Fatalf("closed=%v err=%v reads=%d, want one read and the watch left open", closed, err, api.calls)
	}
	row := watchOf(t, p, 702)
	fire := nextBillCheckFire(time.Now(), after)
	if fire.Unix() != row.DueAt {
		t.Fatalf("follow-up fires at %d, the row is due at %d — two paths asking for this read would get two tasks", fire.Unix(), row.DueAt)
	}
	if after > channels.BillCheckEvery {
		t.Fatalf("retry after %v, want no longer than one cadence (%v)", after, channels.BillCheckEvery)
	}
}

func TestCheckOneBillPutsTheRowOffAfterAFailedRead(t *testing.T) {
	ctx := context.Background()

	// 站点读失败。
	api := &statAPI{err: errors.New("new-api GET /api/log/stat: HTTP 500")}
	p, _ := billWatchPusher(t, api)
	seedWatch(t, p, 703, 46, time.Now().Unix()-1, time.Now(), 0, 0)
	closed, after, err := p.CheckOneBill(ctx, 92, 703, 46)
	if closed || err == nil {
		t.Fatalf("closed=%v err=%v, want the failure reported and the watch left open", closed, err)
	}
	row := watchOf(t, p, 703)
	if row.DueAt <= time.Now().Unix()+60 {
		t.Fatalf("due at %d after a failed read, want the row put a cadence off — the regular round must not restart it earlier", row.DueAt)
	}
	if nextBillCheckFire(time.Now(), after).Unix() != row.DueAt {
		t.Fatalf("follow-up at %d, row due at %d", nextBillCheckFire(time.Now(), after).Unix(), row.DueAt)
	}

	// 站点不可用：读都不读，同样推后。
	quiet := &statAPI{}
	p2, pool := billWatchPusher(t, quiet)
	pool.Reason = "连接超时"
	seedWatch(t, p2, 704, 47, time.Now().Unix()-1, time.Now(), 0, 0)
	closed, after, err = p2.CheckOneBill(ctx, 92, 704, 47)
	if closed || err != nil || quiet.calls != 0 {
		t.Fatalf("pool down: closed=%v err=%v reads=%d, want no read", closed, err, quiet.calls)
	}
	row = watchOf(t, p2, 704)
	if row.DueAt <= time.Now().Unix()+60 {
		t.Fatalf("due at %d with the pool down, want the row put a cadence off", row.DueAt)
	}
	if nextBillCheckFire(time.Now(), after).Unix() != row.DueAt {
		t.Fatalf("follow-up at %d, row due at %d", nextBillCheckFire(time.Now(), after).Unix(), row.DueAt)
	}
}

// 续期的落点取整到秒：到点时刻由核对行给出，处理器晚了几毫秒再算，
// 不能因此差出一秒——同一读的两个续期要落成同一个任务。
func TestNextBillCheckFireRoundsUpToTheDueSecond(t *testing.T) {
	base := time.Unix(1_700_000_000, 0)
	cases := []struct {
		name   string
		now    time.Time
		after  time.Duration
		wantAt int64
	}{
		{"a few ms after the read", base.Add(900 * time.Millisecond), 119100 * time.Millisecond, base.Unix() + 120},
		{"a whole cadence from a fresh instant", base, 120 * time.Second, base.Unix() + 120},
		{"the busy defer", base.Add(5 * time.Millisecond), 30 * time.Second, base.Unix() + 30},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := nextBillCheckFire(c.now, c.after).Unix(); got != c.wantAt {
				t.Fatalf("fires at %d, want %d", got, c.wantAt)
			}
		})
	}
}
