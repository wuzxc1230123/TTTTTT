package service

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/connection"
)

// 每日结算记录（nasub_settle_bill）的冻结。worker 每天 UTC 00:05 调一次
// FreezeDailyBills（worker/daily.go 只管节奏）：每个有增量的渠道落一条
// 未结算账单，折扣按记账时点的生效价（EffectiveRates：通过的类型折扣
// 申请 > 类型默认折扣 > 1）冻结。账单链就是水位——每条记录的期初读数 = 上一条
// 记录的期末读数，节点按记录推进；账单上线日的存量渠道以旧口径的结算
// 水位为切换起点（legacyWatermarkBases），之前的未结增量落进第一条账单。

// dailyNow is the clock the freeze reads (UTC); the test seam lets a test
// walk the calendar forward without sleeping.
var dailyNow = func() time.Time { return time.Now().UTC() }

// FreezeDailyBills freezes the channels' unsettled increment as one daily
// bill per channel (dated UTC yesterday), returning how many rows it wrote.
// Idempotent per (channel, day): the unique index plus the node chain make a
// rerun a no-op (the fresh node equals the snapshot it froze) — a same-day
// rerun after usage moved still adds nothing; the NEXT day's bill covers the
// full increment since the node. Missed days are not interpolated — one bill
// covers the whole span, its window naming the real start and end.
func FreezeDailyBills(ctx context.Context, orm *gorm.DB) (int, error) {
	unit := homeUnitUsd()
	if unit <= 0 {
		return 0, errors.New("主站点额度单位未知（站点池未就绪），本日不记账")
	}
		now := dailyNow()
		day := now.AddDate(0, 0, -1).Format("2006-01-02")
		nowSecs := now.Unix()
		// 必须包含软删除渠道：reconciliationOf 统计已用时用 Unscoped() 含软删渠道；
		// 若日账单漏掉当天消费后软删的渠道，对账页会永远留下一笔无法出账/结算的死账。
		ms, err := channels.Mappings(ctx, orm, channels.Filter{Lean: true, IncludeDeleted: true})
	if err != nil {
		return 0, err
	}
	if len(ms) == 0 {
		return 0, nil
	}
	// 只给供应商的渠道记账：owner 没有 portal 档案（管理员自上号的 key）
	// 永远走不到结算，落了账单也没人能结。
	seen := map[int64]bool{}
	owners := make([]int64, 0, len(ms))
	for _, m := range ms {
		if !seen[m.OwnerUserID] {
			seen[m.OwnerUserID] = true
			owners = append(owners, m.OwnerUserID)
		}
	}
	var supplierIds []int
	if err := orm.WithContext(ctx).Raw("SELECT user_id FROM nasub_portal_profile WHERE user_id IN ?",
		owners).Scan(&supplierIds).Error; err != nil {
		return 0, err
	}
	supplier := make(map[int64]bool, len(supplierIds))
	for _, id := range supplierIds {
		supplier[int64(id)] = true
	}
	rates := channels.EffectiveRates(ctx, orm, ms)
	tplNames := map[int64]string{}
	if ts, terr := channels.ListTemplates(ctx, orm, false); terr == nil {
		for _, t := range ts {
			tplNames[t.ID] = t.Name
		}
	}
	// 每渠道的当前节点：最新账单的期末读数与时刻。
	ids := make([]int, len(ms))
	for i, m := range ms {
		ids[i] = m.ChannelID
	}
	var lastRows []struct {
		ChannelId int
		QuotaEnd  float64
		WindowEnd int64
	}
	if err := orm.WithContext(ctx).Raw("SELECT channel_id AS channel_id, quota_end, window_end "+
		"FROM nasub_settle_bill WHERE channel_id IN ? ORDER BY channel_id, id", ids).Scan(&lastRows).Error; err != nil {
		return 0, err
	}
	lastEnd := make(map[int]float64, len(lastRows))
	lastWin := make(map[int]int64, len(lastRows))
	for _, r := range lastRows { // id 序：后写覆盖 = 最新一条
		lastEnd[r.ChannelId] = r.QuotaEnd
		lastWin[r.ChannelId] = r.WindowEnd
	}
	// 没有账单的渠道：存量切换，起点退回旧口径的水位基。
	var fresh []int
	for _, id := range ids {
		if _, ok := lastEnd[id]; !ok {
			fresh = append(fresh, id)
		}
	}
	legacy := legacyWatermarkBases(ctx, orm, fresh)
	var pools *connection.Pools
	if runtime.Pools() != nil {
		pools = runtime.Pools()
	}
	created := 0
	for _, m := range ms {
		if !supplier[m.OwnerUserID] {
			continue
		}
		end := 0.0
		if m.CachedUsedQuota != nil {
			end = *m.CachedUsedQuota
		}
		start, winStart := 0.0, int64(0)
		if v, ok := lastEnd[m.ChannelID]; ok {
			start, winStart = v, lastWin[m.ChannelID]
		} else if w, ok := legacy[m.ChannelID]; ok {
			start, winStart = w.Base, w.End
		}
		// 零增量（或站点重置后读数低于节点）不记账：节点保持原值，与旧
		// 口径「面额 <0 记 0」一致——重置后的用量要涨回节点以上才再计费。
		if end <= start {
			continue
		}
		face := (end - start) * unit
		bill := models.SettleBill{OwnerUserId: int(m.OwnerUserID), ChannelId: m.ChannelID, BillDate: day,
			ChannelName: m.Name, QuotaStart: start, QuotaEnd: end,
			WindowStart: winStart, WindowEnd: nowSecs,
			FaceUsd: face, Rate: rates[m.ChannelID], PayableUsd: face * rates[m.ChannelID],
			Status: models.BillUnsettled}
		if m.TemplateID != nil {
			bill.TemplateId = m.TemplateID
			bill.TemplateName = tplNames[*m.TemplateID]
		}
		if len(m.Placements) > 0 {
			bill.PoolId = m.Placements[0].PoolID
			if pools != nil {
				if p := pools.Get(bill.PoolId); p != nil {
					bill.PoolName = p.Name
				}
			}
		}
		q := orm.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&bill)
		if q.Error != nil {
			return created, q.Error
		}
		created += int(q.RowsAffected)
	}
	return created, nil
}

// legacyWatermarkBases answers the pre-bill cutover start node per channel:
// the frozen reading of the newest still-covering settlement item (the old
// snapshot-watermark 口径). Channels never settled have no entry — they
// start at zero.
func legacyWatermarkBases(ctx context.Context, orm *gorm.DB, channelIDs []int) map[int]watermark {
	out := map[int]watermark{}
	if len(channelIDs) == 0 {
		return out
	}
	var rows []models.SettlementItem
	if err := orm.WithContext(ctx).Raw(`
		SELECT i.* FROM nasub_settlement_item i
		JOIN nasub_settlement s ON s.id = i.settlement_id
		WHERE i.channel_id IN ? AND s.reverses_id = 0 AND s.deleted_at = 0
		  AND EXISTS (SELECT 1 FROM nasub_settlement_item i2 WHERE i2.settlement_id = s.id)
		  AND (COALESCE((SELECT SUM(r.amount_usd) FROM nasub_settlement r
		                WHERE r.reverses_id = s.id), 0) + s.amount_usd) > -0.000000001
		ORDER BY i.channel_id, i.window_end, i.id`, channelIDs).Scan(&rows).Error; err != nil {
		return out
	}
	for _, r := range rows { // last per channel wins: ordered by window_end, id
		out[r.ChannelId] = watermark{End: r.WindowEnd, Base: r.UsedQuota}
	}
	return out
}
