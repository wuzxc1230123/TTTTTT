package service

import (
	"context"

	"gorm.io/gorm"
)

// BillDrift 是读数层与账面之间的对账总闸（补偿体系的检测端）。合并读数跌
// 破出账水位的批次不计费（水位守着不重复出账），但跌破本身在账面上没有痕
// 迹：站点重置是业务决定，换算系数（QuotaPerUnit）漂移或 sweep 漏读却是补
// 偿路径没有接住——不在这里量出来，它就永远静默。每日冻结成功后读一次，
// 把「等待恢复的未计费量」变成仪表与告警。只读，不修：恢复由读数自身的只
// 向前折叠与下一天的冻结自然完成。
//
// 口径与冻结聚合完全一致：渠道含软删、批次含软删（nasub_supply 不带
// deleted_at 过滤）。归属人没有供应商档案的批次不在内——那是设计内的不记
// 账，不是漂移。美元估值按当前单位折算，单位未知（站点池未就绪）时为 0。
func BillDrift(ctx context.Context, orm *gorm.DB) (batches int64, quota, usd float64, err error) {
	var row struct {
		Batches int64
		Quota   float64
	}
	if err = orm.WithContext(ctx).Raw(`SELECT COUNT(*) AS batches, COALESCE(SUM(gap), 0) AS quota FROM (
		SELECT s.billed_quota - COALESCE(SUM(c.cached_used_quota), 0) AS gap
		FROM nasub_supply s LEFT JOIN nasub_channel c ON c.supply_id = s.id
		GROUP BY s.id, s.billed_quota
		HAVING gap > 0) AS d`).Scan(&row).Error; err != nil {
		return 0, 0, 0, err
	}
	if unit := homeUnitUsd(); unit > 0 {
		usd = row.Quota * unit
	}
	return row.Batches, row.Quota, usd, nil
}
