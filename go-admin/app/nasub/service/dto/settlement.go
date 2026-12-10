package dto

// ---- 结算（按天按模型的日账单：供应商 × UTC 自然日，明细按模型；worker
// 从请求日志聚合生成，折扣当场查站点推送规则；昨天的账在 UTC 01:00 后的
// 首轮才首出）----
//
// 口径（结算重设计后）：账单只承载消耗（用量 + 逐模型折扣，折后金额是汇
// 率折算的美元基数）；「结算」是管理端勾选若干未结账单、按汇率落一张结算
// 单（母表 nasub_settlement_order + 子表 nasub_settlement_order_item），
// 汇率/结算金额/备注只存在结算单上。账单经 settlement_id 挂到结算单。

// SettlementGetPageReq 结算清单搜索：keyword 对供应商用户名/昵称模糊匹配
// （全库面；单供应商面不适用）；start/end 收窄账单日（含端点，空 = 不限，
// 两端须同空或同填，2006-01-02，UTC 日）；settled 收窄结算状态（nil = 不
// 限，全库面收前端参数、单供应商面由服务端写死，工作台面不透传）。
type SettlementGetPageReq struct {
	Pagination `search:"-"`
	Keyword    string `form:"keyword"`
	Start      string `form:"start"`
	End        string `form:"end"`
	Settled    *bool  `form:"settled"`
}

// SupplierSettlementGetPageReq 单供应商的账单清单（供应商管理页行上的
// 「结算」与「结算记录」弹窗）：id 是 sys_user.user_id；settled 收窄结算
// 状态（nil = 不限）——「结算」弹窗传 false 只办未结，「结算记录」弹窗
// 按状态筛（缺省 = 不限，与全库清单同参名同口径）。
type SupplierSettlementGetPageReq struct {
	Pagination `search:"-"`
	Id         int    `uri:"id"`
	Start      string `form:"start"`
	End        string `form:"end"`
	Settled    *bool  `form:"settled"`
}

// SettlementIdReq 定位一张账单（明细）。
type SettlementIdReq struct {
	Id int `uri:"id"`
}

// SettlementOrderIdReq 定位一张结算单（母表）。
type SettlementOrderIdReq struct {
	Id int `uri:"id"`
}

// PortalSettlementGetPageReq 工作台「结算记录」清单：调用者自己的账单，
// 可见面由服务端写死（不收归属参数）；start/end 收窄账单日（含端点，空 =
// 不限，两端须同空或同填）。
type PortalSettlementGetPageReq struct {
	Pagination `search:"-"`
	Start      string `form:"start"`
	End        string `form:"end"`
}

// SettlementRow 一行账单：全库面带供应商列（username/nickName 由服务层
// join 解析），单供应商面这两列为空。amountUsd 是折后美元基数（Σ 用量 ×
// 折扣——结算金额 = 汇率 × 基数），页面上账单只摆消耗，基数供结算预览用。
// 已结行带该次结算的金额/汇率/备注（SettlementId 指向结算单，0 = 未结）。
type SettlementRow struct {
	Id             int    `json:"id"`
	SupplierUserId int    `json:"supplierUserId"`
	Username       string `json:"username"`
	NickName       string `json:"nickName"`
	BillDate       string `json:"billDate"`
	UsageUsd       float64 `json:"usageUsd"`
	AmountUsd      float64 `json:"amountUsd"`
	UpdatedAt      int64  `json:"updatedAt"` // unix 秒（最近一次实际写账时间，值不变不写）
	// Settled 是本账单是否已结算（挂进某张结算单）。
	Settled bool `json:"settled"`
	// SettlementId 是覆盖本账单的结算单 id（0 = 未结算）。
	SettlementId int `json:"settlementId"`
	// 下面四个字段仅已结行有值（该次结算的母表口径）。
	SettlementAmount float64 `json:"settlementAmount"`
	ExchangeRate     float64 `json:"exchangeRate"`
	Remark           string  `json:"remark"`
	SettledAt        int64   `json:"settledAt"` // 结算时间（unix 秒）
}

// SettlementPage 结算清单一页：合计（usageTotal/amountTotal）覆盖全部筛
// 选行（非仅本页）；lastOrder 是该供应商最近一张结算单的摘要（单供应商与
// 工作台面有值，全库面为 null——行上各自带结算字段）。
type SettlementPage struct {
	List        []SettlementRow `json:"list"`
	Count       int64           `json:"count"`
	UsageTotal  float64         `json:"usageTotal"`
	AmountTotal float64         `json:"amountTotal"`
	LastOrder   *SettlementOrderView `json:"lastOrder"`
}

// SettlementSettleReq 管理端「结算」：把 supplier 名下 billIds 这些未结账
// 单落成一张结算单。exchangeRate 是汇率（> 0）；amount 是结算金额——前端
// 按「汇率 × 用量 × 折扣」逐模型算好合计预填、可手改，这里收最终值；
// remark 是备注（≤ 512）。
type SettlementSettleReq struct {
	SupplierUserId int     `json:"supplierUserId" valid:"Required"`
	BillIds        []int   `json:"billIds" valid:"Required"`
	ExchangeRate   float64 `json:"exchangeRate" valid:"Required"`
	Amount         float64 `json:"amount"`
	Remark         string  `json:"remark"`
}

// SettlementOrderUpdateReq 管理端「修改结算单」：只改母表的汇率/结算金额/
// 备注——汇率变更时子表金额按新汇率重算；覆盖的账单与用量/折扣快照是账单
// 事实，不在此动。
type SettlementOrderUpdateReq struct {
	ExchangeRate float64 `json:"exchangeRate" valid:"Required"`
	Amount       float64 `json:"amount"`
	Remark       string  `json:"remark"`
}

// SettlementOrderGetPageReq 结算单清单搜索（后台「结算记录」页：只显示
// 已结算的数据）：keyword 对供应商用户名/昵称模糊匹配；start/end 收窄
// 「结算到哪天」（settled_through，含端点，空 = 不限）；supplierUserId
// 收窄到该供应商（供应商结算弹窗的「结算日志」用；0 = 不限）；includeSubs
// 与 supplierUserId 同用——家族口径（该供应商 + 名下子供应商一起出）。
type SettlementOrderGetPageReq struct {
	Pagination `search:"-"`
	Keyword        string `form:"keyword"`
	Start          string `form:"start"`
	End            string `form:"end"`
	SupplierUserId int    `form:"supplierUserId"`
	IncludeSubs    bool   `form:"includeSubs"`
}

// SettlementBillUsageView 账单用量下钻的一条：某账单日里某站点某渠道在某
// 模型上的消耗（渠道名是站点侧推送名，请求日志按 (站点,渠道,模型) 聚合，
// 用量六位小数量化；日志保留 30 天——更早的账单下钻不出明细）。
type SettlementBillUsageView struct {
	SiteName    string  `json:"siteName"`
	ChannelName string  `json:"channelName"`
	ModelName   string  `json:"modelName"`
	Requests    int64   `json:"requests"`
	UsageUsd    float64 `json:"usageUsd"`
}

// SettlementOrderPage 结算单清单一页：合计（结算用量/结算金额）覆盖全部
// 筛选行（非仅本页）；行是母表口径（Bills/Items 为 null，明细走单查）。
type SettlementOrderPage struct {
	List        []SettlementOrderView `json:"list"`
	Count       int64                 `json:"count"`
	UsageTotal  float64               `json:"usageTotal"`
	AmountTotal float64               `json:"amountTotal"`
}

// SettlementOrderView 结算单视图（母表 + 关联 + 子表）：Settle/Update 的回
// 承与 GET /orders/:id 都是全量（Bills/Items 齐填）；清单行与页级
// lastOrder 只填母表字段（Bills/Items 为 null——明细走单查，别为每页清单
// 整单拉）。
type SettlementOrderView struct {
	Id             int    `json:"id"`
	SupplierUserId int    `json:"supplierUserId"`
	Username       string `json:"username"`
	NickName       string `json:"nickName"`
	SettledThrough string `json:"settledThrough"`
	BillCount      int    `json:"billCount"`
	SettledUsage   float64 `json:"settledUsage"`
	ExchangeRate   float64 `json:"exchangeRate"`
	Amount         float64 `json:"amount"`
	Remark         string  `json:"remark"`
	CreatedAt      int64   `json:"createdAt"` // 结算时间（unix 秒）
	CreatedByName  string  `json:"createdByName"`
	// Bills 是本次结算覆盖的账单清单（关联明细：哪几天的账、各耗多少）。
	// gorm:"-"：视图是 Scan 载体，切片字段别让 gorm 当关联表解。
	Bills []SettlementOrderBillView `json:"bills" gorm:"-"`
	// Items 是逐模型子表（用量/折扣/结算金额，金额降序）。
	Items []SettlementOrderItemView `json:"items" gorm:"-"`
}

// SettlementOrderBillView 结算单关联的一条账单：账单日与用量（消耗）。
type SettlementOrderBillView struct {
	Id       int     `json:"id"`
	BillDate string  `json:"billDate"`
	UsageUsd float64 `json:"usageUsd"`
}

// SettlementOrderItemView 结算单子表的一条模型明细：rate 是加权有效折扣
// （Σ用量×折扣 ÷ Σ用量），amount = 汇率 × 用量 × 折扣。
type SettlementOrderItemView struct {
	ModelName string  `json:"modelName"`
	UsageUsd  float64 `json:"usageUsd"`
	Rate      float64 `json:"rate"`
	Amount    float64 `json:"amount"`
}

// SettlementRecomputeReq 管理端「重算这一天」：对该账单日全量重算（幂
// 等）。reprice = false 沿用各账单出账时的折扣快照（数据修复口径——迟到
// 日志只增金额不改单价）；true 按当前规则重算单价（纠正折扣配错的显式
// 动作）。
type SettlementRecomputeReq struct {
	BillDate string `json:"billDate" valid:"Required"`
	Reprice  bool   `json:"reprice"`
}

// SettlementRecomputeView 重算回执：实际写账张数（值不变不写，幂等）。
type SettlementRecomputeView struct {
	Written int `json:"written"`
}

// SettlementItemView 账单里的一条模型明细：模型 / 用量 / 加权有效折扣
// （amount/usage，展示值）。折后金额不出账单面——那是结算时输入汇率才
// 出现的结算金额（= 汇率 × 用量 × 折扣，只存结算单子表）。
//
// 工作台面（PortalItems）按消耗发生者拆行：子供应商的消耗在账单里已并入
// 供应商，明细用 OwnerUserId/OwnerName 把每行署名回各自账号，前端按其分
// 组展示（供应商/子供应商各自成组）。后台面两字段留空 = 单一归属平铺。
type SettlementItemView struct {
	ModelName string  `json:"modelName"`
	UsageUsd  float64 `json:"usageUsd"`
	Rate      float64 `json:"rate"`
	OwnerUserId int    `json:"ownerUserId,omitempty"`
	OwnerName   string `json:"ownerName,omitempty"`
}
