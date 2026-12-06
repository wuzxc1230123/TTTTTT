package models

import (
	"encoding/json"

	"go-admin/common/models"
)

// Supply is one 上传 submission (主表): the configuration the supplier filled
// in — 标识 (label), 渠道分类, model list, mode, relay 配置 (proxy/RPM) and the
// type's extra config. Matching by model intersection (请求模型 ∩ 启用模板模型)
// turns one submission into N per-template channels — the 分发出的渠道信息 is
// the 子表 (nasub_channel.supply_id), each row carrying its own push name, the
// intersection it was created with and its placement state. Keys are never
// stored (方案 B); KeyCount is metadata only.
type Supply struct {
	models.Model
	OwnerUserId int `gorm:"index"` // the supplier list's scope filter
	AdminId     int `gorm:"index"` // the admin "own chain" scope filter
	// ---- 配置信息（表单原样）----
	Label          string          `gorm:"size:64"` // 批次名称：「标识-日期-时间-随机码」（标识是种子，生成名 ≤61 字符；渠道列表按它查询）
	Type           int             // new-api 渠道类型号（渠道分类）
	GroupID        int             // 渠道分组（nasub_channel_group）：上号匹配的口径（只在该分组的启用模板里跑交集匹配）；旧行由迁移从子表模板回填
	Models         string          `gorm:"type:text"` // 提交的模型清单，逗号分隔
	Mode           string          `gorm:"size:16"`   // single / multi_to_single
	MultiKeyMode   string          `gorm:"size:16"`   // 聚合模式的 random / polling
	Proxy          string          `gorm:"size:255"`  // 出口代理（共用行；非密，随 setting 下发）
	RpmLimit       int             // RPM 保护上限
	RpmRampMinutes int             // RPM 爬坡分钟
	ModelMapping   string          `gorm:"type:text"` // 模型映射（extra.model_mapping 的显式落点，主表可查）
	Extra          json.RawMessage `gorm:"type:json"` // 类型附加配置（Azure 资源地址 / Vertex 区域等）
	// ---- 分发统计 ----
	KeyCount int // 提交的密钥行数（不存密钥本身）
	// 已用/已结/待结（美元）不落库：读侧由子表渠道消耗与账单现算
	// （见 channels 包 supplySettled / supplyAggregates）。
	// ---- 出账水位 ----
	// BilledQuota 是已出账读数：批次下全部渠道（含软删）cached_used_quota 合计
	// 上一次计入账单的期末值，BilledAt 是那次出账的时刻。每日出账
	// （service.FreezeDailyBills）拿「当前合计 − 本值」当增量，账单落库后同
	// 事务推进——主表即水位，账单链（每条期初 = 上一条期末）由这一对列保证。
	BilledQuota float64 `gorm:"type:decimal(18,6);not null;default:0"`
	BilledAt    int64   `gorm:"not null;default:0"`
	// Status 是批次状态（1 启用 / 2 停用）。人工开关（SetSupplyStatus）是
	// 意图入口：主表先改（CAP 意图先行，同事务级联子表 want_status），子表
	// 渠道随后收敛到它。同步链路（worker 刷快照、采纳站点）随后按子渠道
	// 实况自动回写本行——SyncSupplyStatuses 的派生规则：全关→2（投递未
	// 收口不判，人工启用的在途残影不翻）、有一条 want=1 的启用→1（仅主
	// 表，不再级联）。与子表渠道不一致的即「失联渠道」页的口径。
	Status int `gorm:"default:1"`
	// RequestId 是提交幂等键（客户端生成的 UUID，可空）：重复提交命中
	// 唯一键即返回原批次，不再建出第二份渠道。指针形让老行保持 NULL，
	// 唯一索引不与空串互斥。
	RequestId *string `gorm:"size:64;uniqueIndex"`
	models.ControlBy
	models.ModelTime
}

func (*Supply) TableName() string    { return "nasub_supply" }
func (e *Supply) GetId() interface{} { return e.Id }
