package models

import "gorm.io/gorm"

// Key 错误日志的边界：只落「有归因的请求错误」（new-api type=5，站点记下
// 的一次失败请求；渠道未选中（channel=0）或无归因的行入库前丢弃）。与消
// 费日志（nasub_key_request_log）同一趟窗口抄回——同步按类型分Route，游
// 标、幂等键、保留期、清理口径全部一致。错误不是用量：这里没有 token 与
// 配额，只有归因与错误文案；它是渠道明细成功率列的数据源（成功/(成功+失
// 败)，保留期 30 天即统计窗口），也兜底「最近错误」的站点侧真相。
const (
	// KeyLogError 是 new-api 的「错误」日志类型（它自己的编号，勿改）。
	KeyLogError = 5
)

// KeyErrorLog 是一条密钥渠道的请求错误（nasub_key_error_log）：worker 从
// 站点的 /api/log/ 增量窗口里抄进来，只留能归到本系统渠道上的行。
//
// 主键与消费日志同构 (SiteId, LogId, CreatedAt)：每轮窗口带重叠重读，第
// 二份由主键 alone 丢弃。LogId 是站点自己的日志 id——把日志放 ClickHouse
// 的部署没有 id，同步写负的 content 哈希顶替（错误行的 token/quota 恒 0，
// 哈希靠 Content 区分——同一秒同模型同文案才可能相撞）。时间入键喂按时间
// 的清理（prune 走 idx_nasub_key_err_time）。
//
// SupplyKeyId/ChannelRowId/OwnerUserId 是入库时从渠道子表抄来的归属快照，
// 与消费日志共用同一份 owned 映射：聚批渠道（split>1）共享站点渠道，错误
// 与用量一样记批次首行。归属不转移，渠道之后停用/删除，历史留在原密钥名
// 下。Content 是站点侧错误文案（密钥打码后收列宽）。
type KeyErrorLog struct {
	SiteId     int64 `gorm:"primaryKey;autoIncrement:false;type:int"`
	LogId      int64 `gorm:"primaryKey;autoIncrement:false;type:bigint"`
	CreatedAt  int64 `gorm:"primaryKey;autoIncrement:false;type:int;index:idx_nasub_key_err_time,priority:1;comment:站点请求时间(unix秒)"`
	IngestedAt int64 `gorm:"not null;default:0;index:idx_nasub_key_err_ingested;comment:平台实际入库时间(unix秒)"`

	SupplyKeyId     int    `gorm:"comment:密钥主表行"`
	ChannelRowId    int    `gorm:"comment:渠道子表行"`
	NewapiChannelId int    `gorm:"comment:站点渠道ID"`
	OwnerUserId     int    `gorm:"comment:提交者(入库时快照)"`
	ModelName       string `gorm:"size:128;comment:模型名"`
	Content         string `gorm:"size:512;comment:错误文案(密钥打码)"`
	UseTime         int64  `gorm:"comment:用时(秒)"`
}

func (*KeyErrorLog) TableName() string    { return "nasub_key_error_log" }
func (e *KeyErrorLog) GetId() interface{} { return e.LogId }

func (e *KeyErrorLog) BeforeCreate(*gorm.DB) error {
	if e.IngestedAt == 0 {
		e.IngestedAt = e.CreatedAt
	}
	return nil
}
