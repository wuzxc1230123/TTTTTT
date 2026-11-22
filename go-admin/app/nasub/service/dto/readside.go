package dto

// OwnSettlements is the supplier's reconciliation page.
type OwnSettlements struct {
	UsedUsd       float64         `json:"usedUsd"`
	SettledUsd    float64         `json:"settledUsd"`
	PendingUsd    float64         `json:"pendingUsd"`
	LastSettledAt *int64          `json:"lastSettledAt,omitempty"` // Unix seconds of the newest payment; nil = none yet
	AsOf          *int64          `json:"asOf,omitempty"`          // Unix seconds of the newest snapshot
	Payments            []SettlementRow `json:"payments"`
}

type SettlementRow struct {
	Id         int                 `json:"id"`
	AmountUsd  float64             `json:"amountUsd"`
	Note       string              `json:"note"`
	PaidAt     *int64              `json:"paidAt,omitempty"` // 结算期间（补记时与录入时间不同）
	ReversesId int                 `json:"reversesId"`       // >0：本行冲销那一行（金额为负）
	Reversed   float64             `json:"reversed"`         // 本行已被冲销的合计（净额 = amount − reversed）
	CreatedAt  int64               `json:"createdAt"`        // 录入时间（Unix 秒）
	Items      []SettlementItemRow `json:"items" gorm:"-"`   // 结账渠道明细（冻结，可回溯；非持久化字段）
}

// SettlementItemRow 一次结账覆盖的一个渠道的冻结明细：面额、当时折扣、应付、
// 结算窗口——每一笔支付都能回溯到它覆盖了哪些渠道。Watermark 是该渠道
// 结算前的水位（上次结款时间）。FaceAllUsd 仅弹窗预览用：全周期当前消耗。
type SettlementItemRow struct {
	ChannelId    int     `json:"channelId"`
	ChannelName  string  `json:"name"`
	TemplateName string  `json:"template"`
	PoolName     string  `json:"pool"`
	PoolId       int64   `json:"poolId"`              // 弹窗过滤用
	TemplateId   int64   `json:"templateId,omitempty"` // 弹窗过滤用
	FaceUsd      float64 `json:"faceUsd"`             // 结算窗口内面额（= 本次结算依据）
	FaceAllUsd   float64 `json:"faceAllUsd"`          // 全周期当前消耗（仅预览）
	Rate         float64 `json:"rate"`                // 当时折扣
	PayableUsd   float64 `json:"payableUsd"`          // 应付 = 面额 × 折扣（剩余结款）
	WindowStart  int64   `json:"windowStart"`
	WindowEnd    int64   `json:"windowEnd"`
	Watermark    int64   `json:"watermark,omitempty"` // 上次结款时间（0 = 从未结过）
}

// AuditQuery filters the audit trail.
type AuditQuery struct {
	Action  string `form:"action"`
	Actor   string `form:"actor"`
	IP      string `form:"ip"`
	Success *bool  `form:"success"`
	Page    int    `form:"pageIndex"`
	Size    int    `form:"pageSize"`
}

func (q *AuditQuery) Limit() int {
	if q.Size <= 0 || q.Size > 200 {
		return 50
	}
	return q.Size
}

func (q *AuditQuery) Offset() int {
	if q.Page <= 0 {
		return 0
	}
	return (q.Page - 1) * q.Limit()
}
