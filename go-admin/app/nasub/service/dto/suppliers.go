package dto

import "go-admin/common/dto"

// SupplierView 是名下供应商列表的一行：账号本身与 nasub 侧的计数。
type SupplierView struct {
	UserId     int     `json:"userId"`
	Username   string  `json:"username"`
	NickName   string  `json:"nickName"`
	Status     string  `json:"status"`
	CreateBy   int     `json:"createBy"`
	MadeAt     int64   `json:"madeAt"`     // 成为供应商的时间（profile.CreatedAt，Unix 秒）
	Channels   int64   `json:"channels"`   // 名下渠道数（含软删）
	Settlement float64 `json:"settlement"` // 已结合计 = 全部结账流水金额之和（增量口径）；0 = 从未结算
	Used       float64 `json:"used"`       // 已用（美元）：与对账同口径，含软删渠道；日志聚合优先，快照兜底
	Pending    float64 `json:"pending"`    // 待结 = 已用 − 已结；负数 = 预付结余
}

// SuppliersGetPageReq 供应商列表搜索（服务端分页，账号/昵称模糊匹配）。
type SuppliersGetPageReq struct {
	dto.Pagination `search:"-"`
	Username       string `form:"username"`  // 账号模糊匹配
	NickName       string `form:"nick_name"` // 昵称模糊匹配
}

// MakeSupplierReq 设为供应商。
type MakeSupplierReq struct {
	Id int `uri:"id"`
}

// SupplierCreateReq 直接创建一个供应商账号：建 sys_user 并赋工作台角色。
type SupplierCreateReq struct {
	Username string `json:"username"`
	Password string `json:"password"`
	NickName string `json:"nickName"`
}

// SettlementReq 登记一笔结账。
type SettlementReq struct {
	Id         int     `uri:"id"`
	AmountUsd  float64 `json:"amountUsd"`
	Note       string  `json:"note"`
	PaidAt     int64   `json:"paidAt"`     // 结算期间（Unix 秒）；0 = 录入即期间
	ReversesId int     `json:"reversesId"` // >0：本笔冲销那一行（金额须为负）
	// ChannelIds 勾选结清的渠道：服务端按各自快照水位冻结明细（增量>0 的才落）。
	ChannelIds []int  `json:"channelIds"`
}

// SettlementsGetPageReq 结账记录搜索（服务端分页，可选时间范围）。
// SumUsd 是响应侧输出：窗口净额合计（含冲销，全部行非仅本页）。
type SettlementsGetPageReq struct {
	dto.Pagination `search:"-"`
	Id             int   `uri:"id" form:"-"`
	Start          int64 `form:"start"` // Unix 秒，含
	End            int64 `form:"end"`   // Unix 秒，不含
}

// SettlementsAllGetPageReq 结账日志（跨供应商）搜索：账号/昵称模糊 + 时间范围。
// 供应商调用固定为本人流水（角色分流：管理员按 data_scope 看全部/名下）。
// SumUsd 是响应侧输出：当前筛选窗口的净额合计（含冲销，全部行非仅本页）。
type SettlementsAllGetPageReq struct {
	dto.Pagination `search:"-"`
	Username       string `form:"username"`  // 账号模糊匹配
	NickName       string `form:"nick_name"` // 昵称模糊匹配
	Start          int64  `form:"start"`     // Unix 秒，含
	End            int64  `form:"end"`       // Unix 秒，不含
	Self           bool   `form:"self"`      // 工作台口径：只看给自己的结算（任何角色）
}

// SettlementAllRow 结账日志的一行：金额之外还带供应商是谁。
type SettlementAllRow struct {
	Id         int                 `json:"id"`
	UserId     int                 `json:"userId"`
	Username   string              `json:"username"`
	NickName   string              `json:"nickName"`
	AmountUsd  float64             `json:"amountUsd"`
	Note       string              `json:"note"`
	ReversesId int                 `json:"reversesId"`     // >0：本行冲销那一行
	Reversed   float64             `json:"reversed"`       // 本行已被冲销的合计（净额 = amount − reversed）
	CreatedAt  int64               `json:"createdAt"`      // 录入时间（补记时与期间不同，Unix 秒）
	By         string              `json:"by"`             // 登记人
	MadeAt     int64               `json:"madeAt"`         // 期间时间（COALESCE(paid_at, created_at)，Unix 秒）
	Items      []SettlementItemRow `json:"items" gorm:"-"` // 结账渠道明细（冻结；非持久化字段）
}

// Statement 一个供应商一个期间的对账单：汇总 + 期间结账明细 + 期间渠道消耗。
type Statement struct {
	Username         string             `json:"username"`
	NickName         string             `json:"nickName"`
	Start            int64              `json:"start"`            // Unix 秒，含
	End              int64              `json:"end"`              // Unix 秒，不含
	PeriodSettledUsd float64            `json:"periodSettledUsd"` // 期间结账净额（含冲销）
	UsedUsd          float64            `json:"usedUsd"`          // 全周期已用（对账口径，含软删渠道）
	SettledUsd       float64            `json:"settledUsd"`
	PendingUsd       float64            `json:"pendingUsd"`
	LastSettledAt    *int64             `json:"lastSettledAt,omitempty"`
	AsOf             *int64             `json:"asOf,omitempty"`
	Payments         []StatementPayment `json:"payments"`
	// 期间渠道消耗（快照水位插值口径）：面额、折扣、应付。
	PeriodUsedUsd    float64            `json:"periodUsedUsd"`
	PeriodPayableUsd float64            `json:"periodPayableUsd"`
	Channels         []StatementChannel `json:"channels"`
	Notes            []string           `json:"notes,omitempty"`
}

// StatementChannel 对账单里一条渠道的期间消耗行（快照水位口径）。
type StatementChannel struct {
	ChannelId  int     `json:"channelId"`
	Name       string  `json:"name"`
	Template   string  `json:"template"`
	Pool       string  `json:"pool"`
	UsedUsd    float64 `json:"usedUsd"`    // 期间面额（快照读数差 × 单位）
	Rate       float64 `json:"rate"`       // 该渠道的结算折扣（覆盖>模板>1）
	PayableUsd float64 `json:"payableUsd"` // 应付 = 面额 × 折扣
}

// SettleItemsResp 登记结账弹窗的按渠道可选行：勾选哪些渠道结哪些，应付
// 合计随勾选联动（后端只出数，勾选纯前端行为）。FaceUsd 是自该渠道上次
// 结账水位以来的增量（未结部分），FaceAllUsd 是当前消耗。
type SettleItemsResp struct {
	Count        int                 `json:"count"`
	PageIndex    int                 `json:"pageIndex"`
	PageSize     int                 `json:"pageSize"`
	FaceTotal    float64             `json:"faceTotal"`
	PayableTotal float64             `json:"payableTotal"`
	Channels     []SettlementItemRow `json:"channels"`
}

// SettleItemsReq 登记结账弹窗的渠道表：过滤 + 分页。
type SettleItemsReq struct {
	dto.Pagination `search:"-"`
	Name           string `form:"name"`
	PoolId         int64  `form:"pool_id"`
	TemplateId     int64  `form:"template_id"`
}

// StatementPayment 对账单里一条期间内的结账（含冲销）。
type StatementPayment struct {
	Time       string  `json:"time"` // 期间时间（ISO）
	AmountUsd  float64 `json:"amountUsd"`
	Note       string  `json:"note"`
	ReversesId int     `json:"reversesId"`
}
