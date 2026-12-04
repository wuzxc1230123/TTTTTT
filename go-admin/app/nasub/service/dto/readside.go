package dto

// OwnSettlements is the supplier's reconciliation page.
type OwnSettlements struct {
	UsedUsd       float64         `json:"usedUsd"`
	SettledUsd    float64         `json:"settledUsd"`
	PendingUsd    float64         `json:"pendingUsd"`
	LastSettledAt *int64          `json:"lastSettledAt,omitempty"` // Unix seconds of the newest payment; nil = none yet
	AsOf          *int64          `json:"asOf,omitempty"`          // Unix seconds of the newest snapshot
	Payments      []SettlementRow `json:"payments"`
}

type SettlementRow struct {
	Id           int                 `json:"id"`
	AmountUsd    float64             `json:"amountUsd"`    // 支付金额（面额 ÷ 汇率，两位小数）
	UsedUsd      float64             `json:"usedUsd"`      // 消耗：原始面额之和（冻结；旧数据/冲销行为 0）
	SettleUsd    float64             `json:"settleUsd"`    // 面额：面额×折扣 之和（冻结）
	ExchangeRate float64             `json:"exchangeRate"` // 登记时采用的美元兑人民币汇率（冻结）
	Note         string              `json:"note"`
	PaidAt       *int64              `json:"paidAt,omitempty"` // 结算期间（补记时与录入时间不同）
	ReversesId   int                 `json:"reversesId"`       // >0：本行冲销那一行（金额为负）
	Reversed     float64             `json:"reversed"`         // 本行已被冲销的合计（净额 = amount − reversed）
	CreatedAt    int64               `json:"createdAt"`        // 录入时间（Unix 秒）
	Items        []SettlementItemRow `json:"items" gorm:"-"`   // 结账渠道明细（冻结，可回溯；非持久化字段）
}

// SettlementItemRow 一次结账覆盖的一条冻结明细，Kind 说明口径：
//   - supply：批次账单——一条 = 某上传批次某天的账单（渠道主表口径）；
//   - channel：存量渠道账单——批次口径之前出的账单，只读历史；
//   - item：更早的冻结明细（渠道 × 结算窗口）。
type SettlementItemRow struct {
	Kind         string  `json:"kind"`
	BillId       int     `json:"billId,omitempty"`
	BillDate     string  `json:"billDate,omitempty"` // 账单日期（2006-01-02；仅账单口径明细）
	SupplyId     int     `json:"supplyId,omitempty"` // 批次（渠道主表行）
	Name         string  `json:"name"`               // 批次标识 / 渠道名
	Type         int     `json:"type,omitempty"`     // 渠道分类（批次账单）
	Group        string  `json:"group,omitempty"`    // 渠道分组（批次账单）
	ChannelCount int     `json:"channelCount,omitempty"`
	ChannelId    int     `json:"channelId,omitempty"` // 渠道（渠道口径明细；软删后仍可回溯）
	Template     string  `json:"template,omitempty"`
	Pool         string  `json:"pool,omitempty"`
	FaceUsd      float64 `json:"faceUsd"`    // 面额（= 本次结算依据）
	Rate         float64 `json:"rate"`       // 当时折扣
	PayableUsd   float64 `json:"payableUsd"` // 应付 = 面额 × 折扣
	WindowStart  int64   `json:"windowStart"`
	WindowEnd    int64   `json:"windowEnd"`
}
