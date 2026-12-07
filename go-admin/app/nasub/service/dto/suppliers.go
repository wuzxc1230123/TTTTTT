package dto

// SupplierView 是名下供应商列表的一行：账号本身与 nasub 侧的计数。
// 已结/待结（美元）不随行下发（不落库、列表不再聚合）；只带总消耗一列。
type SupplierView struct {
	UserId   int     `json:"userId"`
	Username string  `json:"username"`
	NickName string  `json:"nickName"`
	Status   string  `json:"status"`
	CreateBy int     `json:"createBy"`
	Level    int     `json:"level"`    // 1 供应商 / 2 总代 / 3 子供应商（0 = 旧数据，按供应商读）
	MadeAt   int64   `json:"madeAt"`   // 成为供应商的时间（profile.CreatedAt，Unix 秒）
	Channels int64   `json:"channels"` // 名下渠道数 = 渠道主表（nasub_supply）批次活行数；总代行 = 家族合计
	UsedUsd  float64 `json:"usedUsd"`  // 总消耗（美元）= 名下渠道用量读数合计（含软删）× 额度单价；总代行 = 家族合计
}

// SupplierStatusReq 供应商/子供应商账号启停：翻 sys_user.status（"2" 启用 /
// "1" 停用）。框架登录按 status='2' 过滤——停用即登录被拒；旧 JWT 由工作台
// 路由的 ActiveGuard 每请求拦下。
type SupplierStatusReq struct {
	Enabled bool `json:"enabled"`
}

// SuppliersGetPageReq 供应商列表搜索（服务端分页，账号/昵称模糊匹配）。
type SuppliersGetPageReq struct {
	Pagination `search:"-"`
	Username   string `form:"username"`  // 账号模糊匹配
	NickName   string `form:"nick_name"` // 昵称模糊匹配
	Level      int    `form:"level"`     // 类型筛选：1/2/3；0 = 全部
	Status     string `form:"status"`    // 账号状态筛选："2" 正常 / "1" 停用；空 = 全部（前端默认只看正常）
}

// MakeSupplierReq 设为供应商。
type MakeSupplierReq struct {
	Id int `uri:"id"`
}

// SupplierCreateReq 直接创建一个供应商账号：建 sys_user 并赋工作台角色。
// Level 1 供应商 / 2 总代（管理员可建两者）；总代工作台的子供应商创建走
// SubCreateReq，固定 level 3。
type SupplierCreateReq struct {
	Username string `json:"username"`
	Password string `json:"password"`
	NickName string `json:"nickName"`
	Level    int    `json:"level"` // 缺省/0 = 供应商
}

// SupplierUpdateReq 修改一个供应商账号：昵称必填，密码可选（空 = 不改），
// 类型可选（0 = 不变，1↔2 可互转；3 子供应商的类型不可在此改）。
type SupplierUpdateReq struct {
	Id       int    `uri:"id"`
	NickName string `json:"nickName"`
	Password string `json:"password"`
	Level    int    `json:"level"`
}

// SubCreateReq 总代创建子供应商：归属 create_by = 总代，固定 level 3。
type SubCreateReq struct {
	Username string `json:"username"`
	Password string `json:"password"`
	NickName string `json:"nickName"`
}

// SubUpdateReq 总代修改自己的子供应商：昵称必填，密码可选（空 = 不改）。
// 类型不可改（level 3 归属关系由档案与 create_by 决定）。
type SubUpdateReq struct {
	Id       int    `uri:"id"`
	NickName string `json:"nickName"`
	Password string `json:"password"`
}

// SubSuppliersGetPageReq 总代的子供应商列表搜索（分页，账号/昵称模糊；状态
// "2" 正常 / "1" 停用，空 = 全部）。
type SubSuppliersGetPageReq struct {
	Pagination `search:"-"`
	Username   string `form:"username"`
	NickName   string `form:"nick_name"`
	Status     string `form:"status"`
}

// SettlementReq 登记一笔结账。
type SettlementReq struct {
	Id        int     `uri:"id"`
	AmountUsd float64 `json:"amountUsd"` // 支付金额 = 面额 ÷ 汇率（两位小数）
	// UsedUsd/SettleUsd（消耗 = 所结账单面额之和、面额 = 应付之和）由服务端从
	// 勾选账单的冻结值算出，前端不传；ExchangeRate 是登记时采用的美元兑人民币
	// 汇率，随流水冻结。
	ExchangeRate float64 `json:"exchangeRate"`
	Note         string  `json:"note"`
	PaidAt       int64   `json:"paidAt"`     // 结算期间（Unix 秒）；0 = 录入即期间
	ReversesId   int     `json:"reversesId"` // >0：本笔冲销那一行（金额须为负）
	// BillIds 勾选结清的批次账单：服务端置为已结算并指向本笔流水
	// （须整个属于该供应商/其家族，且仍是未结算状态——全有或全无）。
	BillIds []int `json:"billIds"`
}

// SettleBillRow 结账弹窗的一行：一条未结算的批次账单（记账时点冻结的
// 批次增量与其生效折扣）。BillId 是结算勾选的键；逐渠道的展开见
// SettleBillChannelRow。
type SettleBillRow struct {
	BillId     int     `json:"billId"`
	BillDate   string  `json:"billDate"` // UTC 日期（2006-01-02）
	SupplyId   int     `json:"supplyId"` // 渠道主表行
	Label      string  `json:"label"`    // 批次标识（冻结）
	Type       int     `json:"type"`     // 渠道分类
	GroupId    int64   `json:"groupId"`  // 结算折扣所依的渠道分组
	Group      string  `json:"group"`
	FaceUsd    float64 `json:"faceUsd"`
	Rate       float64 `json:"rate"`
	PayableUsd float64 `json:"payableUsd"`
	// RatePending：冻结时点该分组有待审批的折扣申请——现价可能随审批变化，
	// 供应商核对账单时值得知道「这张账单的折扣会变」。
	RatePending bool `json:"ratePending"`
}

// SettleBillChannelRow 一张账单的逐渠道消耗明细（出账时点冻结的面额，
// nasub_settle_bill_channel）：一张账单的明细面额之和等于账单面额；折扣随
// 账单冻结，结算金额 = 面额 × 折扣，行合计 = 账单应付。
type SettleBillChannelRow struct {
	ChannelId   int     `json:"channelId"`
	ChannelName string  `json:"channelName"`
	Label       string  `json:"label"`
	FaceUsd     float64 `json:"faceUsd"`
	Rate        float64 `json:"rate"`
	PayableUsd  float64 `json:"payableUsd"`
}

// SettleBillChannelsReq 账单明细读接口的路径参数。
type SettleBillChannelsReq struct {
	Id     int `uri:"id"`
	BillId int `uri:"billId"`
}

// SettleBillsResp 登记结账弹窗的账单列表：合计覆盖全部筛选行（非仅本页）。
type SettleBillsResp struct {
	Count        int             `json:"count"`
	PageIndex    int             `json:"pageIndex"`
	PageSize     int             `json:"pageSize"`
	FaceTotal    float64         `json:"faceTotal"`
	PayableTotal float64         `json:"payableTotal"`
	Bills        []SettleBillRow `json:"bills"`
}

// SettlementsGetPageReq 结账记录搜索（服务端分页，可选时间范围）。
// SumUsd 是响应侧输出：窗口净额合计（含冲销，全部行非仅本页）。
type SettlementsGetPageReq struct {
	Pagination `search:"-"`
	Id         int   `uri:"id" form:"-"`
	Start      int64 `form:"start"` // Unix 秒，含
	End        int64 `form:"end"`   // Unix 秒，不含
}

// SettlementsAllGetPageReq 结账日志（跨供应商）搜索：账号/昵称模糊 + 时间范围。
// 供应商调用为家族流水（本人+名下子供应商；角色分流：管理员按 data_scope
// 看全部/名下）。SumUsd 是响应侧输出：当前筛选窗口的净额合计（含冲销，
// 全部行非仅本页）。
type SettlementsAllGetPageReq struct {
	Pagination `search:"-"`
	Username   string `form:"username"`  // 账号模糊匹配
	NickName   string `form:"nick_name"` // 昵称模糊匹配
	Start      int64  `form:"start"`     // Unix 秒，含
	End        int64  `form:"end"`       // Unix 秒，不含
}

// SettlementAllRow 结账日志的一行：金额之外还带供应商是谁。
type SettlementAllRow struct {
	Id           int                 `json:"id"`
	UserId       int                 `json:"userId"`
	Username     string              `json:"username"`
	NickName     string              `json:"nickName"`
	AmountUsd    float64             `json:"amountUsd"`    // 支付金额（面额 ÷ 汇率，两位小数）
	UsedUsd      float64             `json:"usedUsd"`      // 消耗：原始面额之和（冻结）
	SettleUsd    float64             `json:"settleUsd"`    // 面额：面额×折扣 之和（冻结）
	ExchangeRate float64             `json:"exchangeRate"` // 登记时采用的美元兑人民币汇率（冻结）
	Note         string              `json:"note"`
	ReversesId   int                 `json:"reversesId"`     // >0：本行冲销那一行
	Reversed     float64             `json:"reversed"`       // 本行已被冲销的合计（净额 = amount − reversed）
	CreatedAt    int64               `json:"createdAt"`      // 录入时间（补记时与期间不同，Unix 秒）
	By           string              `json:"by"`             // 登记人
	MadeAt       int64               `json:"madeAt"`         // 期间时间（COALESCE(paid_at, created_at)，Unix 秒）
	Items        []SettlementItemRow `json:"items" gorm:"-"` // 结账渠道明细（冻结；非持久化字段）
}

// Statement 一个供应商一个期间的对账单：汇总 + 期间结账明细 + 期间批次消耗。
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
	// 期间批次消耗：期间内的账单按批次聚合——面额、折扣、应付。
	PeriodUsedUsd    float64           `json:"periodUsedUsd"`
	PeriodPayableUsd float64           `json:"periodPayableUsd"`
	Supplies         []StatementSupply `json:"supplies"`
	Notes            []string          `json:"notes,omitempty"`
}

// StatementSupply 对账单里一个批次的期间消耗行（账单冻结值聚合）。
type StatementSupply struct {
	SupplyId   int     `json:"supplyId"`
	Label      string  `json:"label"`      // 批次标识
	Type       int     `json:"type"`       // 渠道分类
	Group      string  `json:"group"`      // 渠道分组
	Bills      int     `json:"bills"`      // 期间内并入的账单数
	UsedUsd    float64 `json:"usedUsd"`    // 期间面额
	Rate       float64 `json:"rate"`       // 期间折扣（应付 ÷ 面额）
	PayableUsd float64 `json:"payableUsd"` // 应付 = 面额 × 折扣
}

// SettleItemsReq 登记结账弹窗的账单表：过滤 + 分页。
type SettleItemsReq struct {
	Pagination `search:"-"`
	Label      string `form:"label"`    // 批次标识模糊
	Type       int    `form:"type"`     // 渠道分类
	GroupId    int64  `form:"group_id"` // 渠道分组
}

// StatementPayment 对账单里一条期间内的结账（含冲销）。
type StatementPayment struct {
	Time       string  `json:"time"` // 期间时间（ISO）
	AmountUsd  float64 `json:"amountUsd"`
	Note       string  `json:"note"`
	ReversesId int     `json:"reversesId"`
}
