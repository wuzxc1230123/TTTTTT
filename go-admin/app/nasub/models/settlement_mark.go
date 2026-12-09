package models

import "go-admin/common/models"

// SettlementMark 是一个供应商的「结算到哪天」锚点（nasub_settlement_mark，
// 一供应商一行，替换式更新）：管理端「标记结算」动作落这里——把
// (上一锚点, settled_through] 区间的账单视为已结清。落锚时把该区间的用
// 量/结算金额合计快照进 SettledUsage/SettledAmount（「上次结算消耗多少
// 刀」的答案），此后账单清单的「距上次结算」从这一行起算；无锚点 = 从
// 未结算过，「距上次结算」退化为累计总。
//
// 只记当前锚点不记历史：历史区间由账单本身可推（账单 append 语义 + 唯一
// 索引保序）。账单与锚点都不因折扣编辑或重算回溯——「距上次结算」是查询
// 时按当日账面实时聚合的（子查询），不是写死在行里的快照，冻结的旧账单
// 改写后数字跟着对（见 settlements.go ListForSupplier）。
type SettlementMark struct {
	models.Model
	SupplierUserId int `gorm:"uniqueIndex;comment:供应商用户ID"`
	// SettledThrough 是结算到哪一天（含），2006-01-02，UTC 自然日——只能
	// 标到已出账的日子（≤ 昨日），且只能前进。
	SettledThrough string `gorm:"size:10;comment:结算到哪天(含,2006-01-02 UTC)"`
	// SettledUsage/SettledAmount 是该次结算区间的合计快照（美元）：
	// 落锚那刻的账面，之后区间内的账单被重算改写也不再追改——它是
	//「上次结算了多少」的历史事实，不是可再生的聚合。
	SettledUsage  float64 `gorm:"type:decimal(18,6);comment:结算区间用量快照"`
	SettledAmount float64 `gorm:"type:decimal(18,6);comment:结算区间金额快照"`
	// MarkedBy 是操作者（sys_user.user_id），展示名由清单查询 join 解析。
	MarkedBy int `gorm:"comment:操作者用户ID"`
	// MarkedAt 是标记时间（unix 秒）。
	MarkedAt int64 `gorm:"comment:标记时间(unix秒)"`
	models.ModelTime
}

func (*SettlementMark) TableName() string    { return "nasub_settlement_mark" }
func (e *SettlementMark) GetId() interface{} { return e.Id }
