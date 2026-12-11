package models

import "go-admin/common/models"

// 结算的口径边界：账单按「供应商 × UTC 自然日」出（账单日与日志时刻都
// 是绝对时间轴上的 UTC 日切，与部署时区无关），明细按模型展开（模型名与
// 请求日志/模型目录同名宽 128）；金额是美元，decimal(18,6) 六位小数量化
// （逐组量化后累加再量化，重算同数据同结果——幂等的数值前提）；折扣是
// 加权有效值（amount/usage），只作展示回读，不参与再计算。
//
// 出账窗口：某天的账在「日终 + SettlementDelaySec」之后才首出（UTC 01:00
// 出昨天的账——给日志同步舰队留出收尾的时宽）；最近 SettlementRecomputeDays
// 天（含昨日）全量重算对账（站点日志抄进来有欠账/迟到，最常见就是晚到几分
// 钟到几小时），「昨日−(SettlementBackfillDays−1)」起缺单补（宕机补账），
// 更早的日子冻结——保留期 30 天之外的日志已删，冻结单就是终账。出账前先
// 验「日志就绪」：任何一个启用且有渠道的站点游标没推过日终（或还有欠账
// 段），这一天的账整日让路——宁可晚出，不可缺数据出账。
const (
	// SettlementRecomputeDays 是每轮全量重算对账的最近天数（含昨日）：
	// 2 = 昨日 + 前日。迟到日志落在这窗口内的，账单随之改写。
	SettlementRecomputeDays = 2
	// SettlementBackfillDays 是缺单补账的回看天数（含昨日）：7 = 宕机一
	// 周内重启自动补齐期间的账，再往前只能靠人工干预。
	SettlementBackfillDays = 7
	// SettlementRoundEverySec 是 worker 的轮询节拍（秒）。
	SettlementRoundEverySec = 600
	// SettlementDelaySec 是账单日的首出延迟：日终（UTC 00:00）之后等这一
	// 段时间才出账，3600 = 昨天的账在 UTC 01:00 后的首轮生成。窗口内日志
	// 同步一轮 180s（重叠 600s、积压分轮消化），一小时的宽限足够常规迟滞
	// 收尾；之后两天仍在重算窗内，更晚的迟到靠重算改写。
	SettlementDelaySec = 3600
)

// SettlementBill 是一张日账单（nasub_settlement_bill）：某供应商某一天的
// 消耗，由结算 worker 从请求日志聚合生成（RunDaily 幂等，值不变不写）。
// 供应商 × 账单日唯一；金额六位小数。明细按模型挂在 SettlementBillItem
// 上，与账单同事务成批重写。未结算的账单只承载消耗（用量 + 逐模型折扣，
// 折后金额是汇率折算的基数）；结算后的钱都在结算单上（母表
// SettlementOrder：汇率/结算金额/备注），账单经 SettlementId 挂到结算单。
//
// SupplierUserId 指向 sys_user.user_id（供应商：nasub_portal 角色 + 档案
// 行；或子代理：nasub_portal_sub 角色）——各自一本账。平台自传号的用量不
// 出账（owner 过滤在聚合时做掉）。
type SettlementBill struct {
	models.Model
	SupplierUserId int    `gorm:"index;uniqueIndex:idx_supplier_date;comment:出账主体用户ID"`
	BillDate       string `gorm:"size:10;uniqueIndex:idx_supplier_date;comment:账单日(2006-01-02)"`
	// UsageUsd 是消耗面额合计（Σ quota ÷ 站点换算单位，未乘折扣）。
	UsageUsd float64 `gorm:"type:decimal(18,6);comment:消耗合计(美元)"`
	// AmountUsd 是折后金额合计（Σ 用量 × 推送规则逐模型折扣）——结算金额
	// 的美元基数（结算金额 = 汇率 × 基数）。
	AmountUsd float64 `gorm:"type:decimal(18,6);comment:折后金额(美元)"`
	// LogRows 是聚合覆盖的日志行数快照：重算对账「值没变」的判据之一。
	LogRows int64 `gorm:"comment:日志行数快照"`
	// GeneratedName 记录最近一次生成的来路（worker 落「定时」，供页面对照）。
	GeneratedName string `gorm:"size:64;comment:生成来源"`
	// RateSnapshot 是出账时点的折扣快照（JSON：site:channelType:model →
	// 折扣，含面值 1.0 的命中项——后来才配的规则不追溯已出账单）。重算沿
	// 用快照单价：迟到日志只增金额、不改单价；折扣编辑只影响后续账单。
	// 显式重算（RunDaily reprice / 管理端「按当前折扣重算」）才刷新快照。
	// 空串 = 旧数据/无折扣命中，重算按当前规则补齐。
	RateSnapshot string `gorm:"type:text;comment:折扣快照JSON"`
	// SettlementId 指向覆盖本账单的结算单（nasub_settlement_order.id）；
	// 0 = 未结算（可被勾选结算）。写账/重算不碰它：账单改写不改变已结算
	// 的事实关联，纠错走结算单的汇率/金额修改。列 NOT NULL DEFAULT 0：
	// 可空列在老库留过 NULL 行——界面按未结显示（扫描 NULL→0），结算守卫
	// 却只认「settlement_id = 0」，改不动 NULL 行即整单回滚
	// （1860000000000 归零并收紧列）。
	SettlementId int `gorm:"index;not null;default:0;comment:结算单ID(0=未结算)"`
	models.ModelTime
}

func (*SettlementBill) TableName() string    { return "nasub_settlement_bill" }
func (e *SettlementBill) GetId() interface{} { return e.Id }

// SettlementBillItem 是账单里的一条模型明细（nasub_settlement_bill_item）：
// 某供应商某天在某模型上的用量、加权有效折扣与折后金额。行跟着账单整批
// 重写，没有独立生命周期；Rate 是展示值（amount/usage 加权），同模型跨
// 站点/分类折扣不一时它是唯一诚实的口径。结算时按模型聚合进结算单子表。
type SettlementBillItem struct {
	models.Model
	BillId int `gorm:"index;comment:账单ID"`
	// ModelName 与请求日志同宽（128），聚合键。
	ModelName string  `gorm:"size:128;comment:模型名"`
	UsageUsd  float64 `gorm:"type:decimal(18,6);comment:用量(美元)"`
	Rate      float64 `gorm:"type:decimal(18,6);comment:加权有效折扣"`
	AmountUsd float64 `gorm:"type:decimal(18,6);comment:折后金额(美元)"`
	models.ModelTime
}

func (*SettlementBillItem) TableName() string    { return "nasub_settlement_bill_item" }
func (e *SettlementBillItem) GetId() interface{} { return e.Id }
