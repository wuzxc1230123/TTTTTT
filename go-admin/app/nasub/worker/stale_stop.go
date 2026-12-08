package worker

// 旧钥投放的恢复停投轮（方案决策点 D3C）。
//
// 换钥没送到一个站点（当时站点不可达）时，它的投放带着 key_stale_at——
// 站点上跑的仍是上一把密钥。站点恢复打开的那一刻，这条渠道就会带着旧钥
// 恢复服务；补推不带密钥字段（方案 B 不存密钥），事后补不上，唯一的处置
// 是重新提交密钥。在操作者重新提交之前，这一轮把该站上的这条投放停掉：
// 旧钥留在站点上也无人可用，安全敞口随站点恢复闭合。
//
// 其余站点不受影响（停投只针对这一个投放行）；want_status 不动——意图
// 仍是启用的，密钥送达（MarkKeyRotation fresh）即清停标记、置脏唤醒，
// worker 照常把站点拉回 want。

import (
	"context"
	"log"
	"time"

	"go-admin/app/nasub/naslog"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/connection"
)

// staleStopEvery 是恢复轮的节奏：一分钟内兜住站点打开后的旧钥窗口。
const staleStopEvery = time.Minute

// staleKeyStopLoop runs the recovery round on a ticker. The sweep is
// idempotent: a stop that failed (budget, site refusing) reappears next tick,
// a stopped placement disappears from the candidates.
func staleKeyStopLoop(ctx context.Context, pusher *Pusher) {
	tick := time.NewTicker(staleStopEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		pusher.stopStaleKeys(ctx)
	}
}

// stopStaleKeys is one round over every usable pool: stop the placements
// that came back with the old key. Best-effort — one pool's failure must not
// hold the others off.
func (p *Pusher) stopStaleKeys(ctx context.Context) {
	pools := p.Pools()
	if pools == nil {
		return
	}
	for _, pool := range pools.List() {
		if pool.Reason != "" || pool.API == nil {
			continue // down or not openable: nothing serves, nothing to stop
		}
		stops, err := channels.StaleKeyStops(ctx, p.DB, pool.ID)
		if err != nil {
			log.Printf("stale-key stop: candidates %s: %v", naslog.KV("pool", pool.ID), err)
			continue
		}
		for _, st := range stops {
			if err := p.stopOneStaleKey(ctx, pool, st); err != nil {
				log.Printf("stale-key stop: %s: %v",
					naslog.KV("channel", st.ChannelID, "pool", st.PoolID), logged(err))
				continue
			}
		}
	}
}

// stopOneStaleKey disables the channel on the site and records the stop. The
// site's SetStatus is idempotent: a placement someone disabled out-of-band
// takes the same call and the marker lands all the same.
func (p *Pusher) stopOneStaleKey(ctx context.Context, pool *connection.Pool, st channels.StaleKeyStop) error {
	if err := p.takeWrite(ctx, pool.ID); err != nil {
		return err
	}
	if _, err := pool.API.SetStatus(ctx, st.NewAPIID, 2); err != nil {
		p.noteUpstreamErr(pool.ID, 0, err)
		return callErr(pool, err)
	}
	if err := channels.MarkKeyStaleStopped(ctx, p.DB, st.ChannelID, st.PoolID, time.Now().Unix()); err != nil {
		return err
	}
	p.auditSystem(ctx, "channel.key_stale_stop", st.ChannelID, true, map[string]any{
		"pool_id": st.PoolID, "newapi_channel_id": st.NewAPIID, "since": st.Since})
	p.invalidateSnap(st.ChannelID)
	return nil
}
