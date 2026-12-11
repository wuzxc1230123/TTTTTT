package models

import "gorm.io/gorm"

// Key 请求日志的边界：只落「有归属的消费日志」（new-api type=2，一次成功
// 请求的用量；错误不是用量、退款是记账、其余更不是），无归属（站点上不
// 属于本系统渠道）的行入库前丢弃。日志只插不改、幂等键去重、过期整段删
// ——不内嵌 Model/ModelTime，不软删。
const (
	// KeyLogConsume 是 new-api 的「消费」日志类型（它自己的编号，勿改）。
	KeyLogConsume = 2
	// KeyLogBackfillSec 是一个从未同步过的站点首次回看的窗口（24h）：再往
	// 前的历史不做回填——密钥页关心的是上传后的用量，不是考古。
	KeyLogBackfillSec = 24 * 3600
	// KeyLogOverlapSec 是每轮窗口向前重读的重叠量：游标 checkpoint 在窗口
	// 顶，重叠段靠幂等主键去重，站点时钟略漂/在途行不丢。
	KeyLogOverlapSec = 600
	// KeyLogRetentionSec 是明细的保留期（30 天）：每轮顺带删过期段。
	KeyLogRetentionSec = 30 * 24 * 3600
	// KeyLogRoundEverySec 是同步节拍（worker ticker 与这里一致）。
	KeyLogRoundEverySec = 180
	// KeyLogPagesMax 是单站点单轮最多翻的页数（每页 100 行）：积压再大也
	// 分轮抄，一轮拖不死 worker；游标停在最早读到的时间，下一轮接着来。
	KeyLogPagesMax = 15
	// KeyLogPageSize 是每页行数（站点日志列表的 page_size）。
	KeyLogPageSize = 100
	// KeyLogStreamChunkSec 是流式导出的段长（1h 一段）：单连接本有超时封
	// 顶，整窗一段时窗口大到 60s 抄不完会永不收敛（每轮同窗重试、越滚越
	// 大）——按段切批逐段消化，段间进度实时落游标。
	KeyLogStreamChunkSec = 3600
	// KeyLogPruneBatch 是保留期清理的单批行数：MySQL 分批删，免得每小时
	// 一条无界 DELETE 撑成长事务。
	KeyLogPruneBatch = 10000
)

// KeyRequestLog 是一条密钥渠道的消费日志（nasub_key_request_log）：worker
// 从站点的 /api/log/ 增量窗口里抄进来，只留能归到本系统渠道上的行。
//
// 主键 (SiteId, CreatedAt, LogId) 就是幂等键：每轮窗口带重叠重读，第二份
// 由主键 alone 丢弃。LogId 是站点自己的日志 id——每个站点从 1 计数，所以
// site_id 必须入键；把日志放 ClickHouse 的部署没有 id，同步写负的 content
// 哈希顶替（同一秒同用量同内容才可能相撞，丢一份重复统计可接受）。时间
// 入键也喂按时间的清理与检索（prune 走 idx_nasub_key_log_time）；将来若
// 上 MySQL 按天分区，分区键必须在每个唯一键里——此键已就位。
//
// SupplyKeyId/ChannelRowId/OwnerUserId 是入库时从渠道子表抄来的归属快照：
// 一个多钥渠道（分流聚批，split>1）的用量无法从站点日志区分到单把密钥，
// 整批记在批次首行上——这是站点日志形态的边界，不是本表的缺陷。归属不
// 转移，渠道之后停用/删除，历史仍留在原密钥名下。
type KeyRequestLog struct {
	SiteId     int64 `gorm:"primaryKey;autoIncrement:false;type:int"`
	LogId      int64 `gorm:"primaryKey;autoIncrement:false;type:bigint;index:idx_nasub_key_log_time,priority:2"`
	CreatedAt  int64 `gorm:"primaryKey;autoIncrement:false;type:int;index:idx_nasub_key_log_time,priority:1;index:idx_nasub_key_log_supply_time,priority:2;comment:站点请求时间(unix秒)"`
	IngestedAt int64 `gorm:"not null;default:0;index:idx_nasub_key_log_ingested,priority:1;comment:平台实际入库时间(unix秒)"`

	SupplyKeyId      int    `gorm:"index:idx_nasub_key_log_supply_time,priority:1;comment:密钥主表行"`
	ChannelRowId     int    `gorm:"comment:渠道子表行"`
	NewapiChannelId  int    `gorm:"comment:站点渠道ID"`
	OwnerUserId      int    `gorm:"comment:提交者(入库时快照)"`
	ModelName        string `gorm:"size:128;comment:模型名"`
	PromptTokens     int64  `gorm:"comment:提示tokens"`
	CompletionTokens int64  `gorm:"comment:补全tokens"`
	Quota            int64  `gorm:"comment:站点原始配额(不换算)"`
	UseTime          int64  `gorm:"comment:用时(秒)"`
}

func (*KeyRequestLog) TableName() string    { return "nasub_key_request_log" }
func (e *KeyRequestLog) GetId() interface{} { return e.LogId }

func (e *KeyRequestLog) BeforeCreate(*gorm.DB) error {
	if e.IngestedAt == 0 {
		e.IngestedAt = e.CreatedAt
	}
	return nil
}

// KeyLogCursor 是一个站点日志同步的游标（nasub_key_log_cursor）：已抄到
// 哪一刻（unix 秒）。与日志同库落盘——崩溃重读一小段重叠，永不跳段；
// Redis 不在场也照常工作。
type KeyLogCursor struct {
	SiteId   int64 `gorm:"primaryKey;autoIncrement:false;type:int"`
	CursorAt int64 // 新数据已同步到的时间上界
	// BacklogFrom 是积压段的低水位（0 = 无积账）：一轮翻页到顶还没读完的
	// 窗口，欠账段记在这里，下一轮先追它（窗口 [BacklogFrom−重叠,
	// BacklogFrom]），追完清零——新数据不断档，旧欠账按轮消化。
	BacklogFrom int64
	// A bounded, fixed query window and next page disambiguate rows sharing
	// the same second. Zero NextPage preserves legacy time-only checkpoints.
	PageStart int64  `gorm:"not null;default:0"`
	PageEnd   int64  `gorm:"not null;default:0"`
	NextPage  int    `gorm:"not null;default:0"`
	LastRunAt int64  // 上一轮时间（心跳）
	LastRows  int64  // 上一轮入库行数
	LastError string `gorm:"size:512"`
	StopAfter int64  `gorm:"not null;default:0;comment:渠道全部死亡后的日志最终追赶截止时间"`
	StoppedAt int64  `gorm:"not null;default:0;comment:最终追赶完成时间，0=仍同步"`
}

func (*KeyLogCursor) TableName() string { return "nasub_key_log_cursor" }
