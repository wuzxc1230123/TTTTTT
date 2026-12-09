package dto

// ---- 结算（按天按模型的日账单：供应商 × UTC 自然日，明细按模型；worker
// 从请求日志聚合生成，折扣当场查站点推送规则；昨天的账在 UTC 01:00 后的
// 首轮才首出）----

// SettlementGetPageReq 结算清单搜索：keyword 对供应商用户名/昵称模糊匹配
// （全库面；单供应商面不适用）；start/end 收窄账单日（含端点，空 = 不限，
// 两端须同空或同填，2006-01-02，UTC 日）。
type SettlementGetPageReq struct {
	Pagination `search:"-"`
	Keyword    string `form:"keyword"`
	Start      string `form:"start"`
	End        string `form:"end"`
}

// SupplierSettlementGetPageReq 单供应商的账单清单（供应商管理页行上的
// 「结算」弹窗）：id 是 sys_user.user_id。
type SupplierSettlementGetPageReq struct {
	Pagination `search:"-"`
	Id         int    `uri:"id"`
	Start      string `form:"start"`
	End        string `form:"end"`
}

// SettlementIdReq 定位一张账单（明细）。
type SettlementIdReq struct {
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
// join 解析），单供应商面这两列为空。updatedAt 是最近一次实际写账时间
// （值不变不写，updated_at 不抖——它就是「生成时间」）。
//
// 三个消耗口径（查询时按当日账面实时聚合，不是行内快照——重算改写旧账
// 单后这些数字跟着对）：
//   - 本次：本账单的 usageUsd/amountUsd；
//   - 距上次结算：sinceSettle* = Σ (结算锚点, 本行日] 的账单——「还没结
//     清的欠账」，无锚点（从未结算）时与累计总相同；
//   - 累计总：cumulative* = Σ ≤ 本行日的全部账单。
type SettlementRow struct {
	Id             int    `json:"id"`
	SupplierUserId int    `json:"supplierUserId"`
	Username       string `json:"username"`
	NickName       string `json:"nickName"`
	BillDate       string `json:"billDate"`
	UsageUsd       float64 `json:"usageUsd"`
	AmountUsd      float64 `json:"amountUsd"`
	LogRows        int64   `json:"logRows"`
	GeneratedName  string `json:"generatedName"`
	UpdatedAt      int64   `json:"updatedAt"` // unix 秒
	// SettledThrough 是该供应商当前的结算锚点（结算到哪天，含；空 = 从未
	// 结算过）——全库面每行带，单供应商/工作台面看页里的 mark 更全。
	SettledThrough string `json:"settledThrough"`
	// 距上次结算的未结消耗（美元）。
	SinceSettleUsage  float64 `json:"sinceSettleUsage"`
	SinceSettleAmount float64 `json:"sinceSettleAmount"`
	// 累计总消耗（美元，到本行账单日为止）。
	CumulativeUsage  float64 `json:"cumulativeUsage"`
	CumulativeAmount float64 `json:"cumulativeAmount"`
	// ReconcileState 是该日的对账读数（跨站点取最差）：ok（一致）/ diff
	//（两边合计不一致——重算窗内会自愈，冻结后需人工重算）/ error（站点
	// 问不到，非差异）/ deferred（日志未收全，整日让路没出账）；空 = 未
	// 核对（对账上线前或冻结已久的旧日子）。
	ReconcileState string `json:"reconcileState"`
}

// SettlementPage 结算清单一页：合计（usageTotal/amountTotal）覆盖全部筛
// 选行（非仅本页）；mark 是该供应商的结算锚点（单供应商与工作台面有值，
// 全库面为 null——每行各自带 settledThrough）。
type SettlementPage struct {
	List        []SettlementRow `json:"list"`
	Count       int64           `json:"count"`
	UsageTotal  float64         `json:"usageTotal"`
	AmountTotal float64         `json:"amountTotal"`
	Mark        *SettlementMarkView `json:"mark"`
}

// SettlementMarkReq 管理端「标记结算」：把 supplier 的账结算到
// settledThrough（含）——此后「距上次结算」从这天之后起算。
type SettlementMarkReq struct {
	SupplierUserId int    `json:"supplierUserId" valid:"Required"`
	SettledThrough string `json:"settledThrough" valid:"Required"`
}

// SettlementMarkView 结算锚点（「上次结算」的全部信息）：区间合计是落锚
// 那刻的快照——历史事实，不随区间内账单后续重算追改。
type SettlementMarkView struct {
	SettledThrough string  `json:"settledThrough"`
	SettledUsage   float64 `json:"settledUsage"`
	SettledAmount  float64 `json:"settledAmount"`
	MarkedAt       int64   `json:"markedAt"`
	MarkedByName   string  `json:"markedByName"`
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

// SettlementItemView 账单里的一条模型明细：rate 是加权有效折扣
// （amount/usage，展示值）。
type SettlementItemView struct {
	ModelName string  `json:"modelName"`
	UsageUsd  float64 `json:"usageUsd"`
	Rate      float64 `json:"rate"`
	AmountUsd float64 `json:"amountUsd"`
}
