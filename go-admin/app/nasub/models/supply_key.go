package models

import (
	"go-admin/common/models"
)

// SupplyKey 提交与密钥的字段边界：一次提交一个幂等键（客户端 UUID，可空
// 表示不防重）；一把密钥一行，密文经主密钥盒 AAD 绑定 supply_key 字段名；
// 标签 ≤40 字符（生成名「标签-YYYYMMDD-HHMMSS-rand6」≤63，落 new-api 的
// 128 与本列 64 之内）；状态留启停位（停用 = 站点渠道同步停用，对账轮下发）。
// Condition/Remark/Rpm 是提交级元数据（号况/备注/RPM 保护上限）——一次提
// 交一个口径，同批每行同值；Rpm 另冻结进渠道子表随 setting 下发。
const (
	SupplyKeyLabelMax     = 40
	SupplyKeyModeSingle   = "single"
	SupplyKeyModeBatch    = "batch"
	SupplyKeyMaxBytes     = 64 << 10 // 一次提交密钥总量的上限
	SupplyKeyMaxLines     = 50       // 批量一次的密钥行数上限
	SupplyKeyStatusOn     = 1
	SupplyKeyStatusOff    = 2
	SupplyKeyConditionMax = 32  // 号况字数上限
	SupplyKeyRemarkMax    = 255 // 备注字数上限（对齐 new-api 渠道备注列宽）
	SupplyKeyRpmMax       = 1000000
)

// SupplyKey 是一把上传的密钥（nasub_supply_key，密钥主表）：供应商工作台
// 「上传密钥」页提交的主行——一行一把密钥，推送面（命中了哪些启用站点 ×
// 启用规则）物化在渠道子表（SupplyKeyChannel）里。
//
// Label 是提交标签：提交人可留空，留空即服务端按 PushName 口径自动生成
// （时间戳+随机码）；同一提交的每把密钥共享同一枚标签，也是推到站点上的
// 渠道 tag（批次把手，站点侧按它找渠道）。KeySealed 是密钥密文——主密钥盒
// AAD 绑定 supply_key 字段名，明文只在推送 worker 解封的那一刻存在。
//
// SubmitId+LineNo 是提交幂等：客户端生成一个提交键（UUID），重试/超时重发
// 靠同一键在唯一索引上挡住重复建行；服务端先查后插，命中即按回放口径答复。
type SupplyKey struct {
	models.Model
	OwnerUserId  int    `gorm:"index;comment:提交者用户ID"`              // 供应商/子供应商账号
	Label        string `gorm:"size:64;index;comment:提交标签(空则自动生成)"` // 同批共享，站点侧 tag
	ChannelType  string `gorm:"size:32;index;comment:渠道分类"`         // 分类目录的 value
	KeySealed    []byte `gorm:"comment:密钥密文(AAD supply_key)"`       // 主密钥盒密封
	SubmitId     string `gorm:"size:64;uniqueIndex:idx_submit_line;comment:提交幂等键"`
	LineNo       int    `gorm:"uniqueIndex:idx_submit_line;comment:行号"` // 一次提交内从 0 计
	Status       int    `gorm:"default:1;comment:1启用/2停用"`              // 停用 = 站点渠道同步停用（对账轮下发）
	KeyUpdatedAt int64  `gorm:"default:0;comment:换钥时间(unix秒,0=未换)"`
	Condition    string `gorm:"size:32;comment:号况(提交级,同批共享)"`
	Remark       string `gorm:"size:255;comment:备注(提交级,同批共享)"`
	Rpm          int    `gorm:"default:0;comment:RPM保护上限(0=不限,冻结进渠道)"`
	models.ControlBy
	models.ModelTime
}

func (*SupplyKey) TableName() string    { return "nasub_supply_key" }
func (e *SupplyKey) GetId() interface{} { return e.Id }
