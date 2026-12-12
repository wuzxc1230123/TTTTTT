package models

// SiteQuotaDay 是方式2结算（quota_daily）的每日收盘读数（nasub_site_quota_day）：
// 每个结算轮对方式2站点做一次渠道清单快照，把「日终收盘值」幂等落在这里。
//
// 口径（结算日界 = UTC 自然日，与方式1一致）：close(D) = 时刻 ≥ D+1 日
// 00:00 的首次清单读数中该渠道的累计 used_quota；delta(D) = close(D) −
// close(D−1) 即该渠道在 D 日的消耗，Σ 拆到渠道成员供应商后 × 最大折扣出账。
//
// (site, channel, day) 唯一——收盘是「首次越过日界的读数」，同一日后续
// 读数不覆盖；渠道中途从站点清单消失（被删）时收盘沿用昨日值由写入方
// 决定（差值 0 视同停走），表上不留行。
type SiteQuotaDay struct {
	SiteId          int64  `gorm:"primaryKey;autoIncrement:false;type:int"`
	NewapiChannelId int    `gorm:"primaryKey;autoIncrement:false;type:int"`
	Day             string `gorm:"primaryKey;size:10;comment:账单日YYYY-MM-DD(UTC)"`
	CloseQuota      int64  `gorm:"comment:日终收盘累计用量quota"`
	ReadAt          int64  `gorm:"comment:收盘读数时间unix秒"`
}

func (*SiteQuotaDay) TableName() string { return "nasub_site_quota_day" }
