package models

import "go-admin/common/models"

// SettlementReconcile 是一天一个站点的结算对账读数（nasub_settlement_
// reconcile）：结算轮对重算窗内的日子，把「本地抄到的该站该日按渠道
// quota 合计」与「站点 /api/log/stat 同窗同渠道的合计」逐渠道比对，落一
// 行读数。对的是原始 quota（不换美元——避开两边换算口径），站点是事实
// 源：diff = 本地少了（漏抄）或站点少了（站点删日志/保留期），error =
// 问不到（限流/熔断/网络，不误报 diff），deferred = 该日日志游标没收全、
// 整日让路没出账。
//
// 读数是账单的「体检表」不是账本身：diff 不改账单——重算窗内下一轮会按
// 日志改写，冻结后靠人工重算；页面按天聚合展示（差 > 错 > 让路 > 一致）。
// 节流：ok/diff 六小时内不重查，error/deferred 每轮都试。
const (
	// SettleReconcileOK 两边合计一致（该站该日）。
	SettleReconcileOK = "ok"
	// SettleReconcileDiff 两边合计不一致——diff 明细逐渠道列「本地 vs 站点」。
	SettleReconcileDiff = "diff"
	// SettleReconcileError 站点问不到（限流/熔断/网络/配置）——不是差异，
	// 下一轮重试。
	SettleReconcileError = "error"
	// SettleReconcileDeferred 该日日志游标没收全，整日让路没出账——让路
	// 站点各落一行，收全后下一轮翻正。
	SettleReconcileDeferred = "deferred"
)

// SettlementReconcile 一行 = (站点, 账单日) 的对账读数（替换式更新）。
type SettlementReconcile struct {
	models.Model
	SiteId   int64  `gorm:"uniqueIndex:idx_site_day;comment:站点ID"`
	BillDate string `gorm:"size:10;uniqueIndex:idx_site_day;comment:账单日(2006-01-02 UTC)"`
	// LocalQuota/RemoteQuota 是该站该日全部有归属渠道的原始 quota 合计
	//（本地 nasub_key_request_log vs 站点 /api/log/stat，type=2 同口径）。
	LocalQuota  int64 `gorm:"comment:本地合计(原始quota)"`
	RemoteQuota int64 `gorm:"comment:站点合计(原始quota)"`
	// Status 见上方四态常量。
	Status string `gorm:"size:16;index;comment:ok/diff/error/deferred"`
	// Detail 是差异明细（逐渠道 local→remote）或错误摘要，clip 512。
	Detail string `gorm:"size:512;comment:差异或错误说明"`
	// CheckedAt 是最近一次核对/让路标记时间（unix 秒）。
	CheckedAt int64 `gorm:"comment:核对时间(unix秒)"`
	models.ModelTime
}

func (*SettlementReconcile) TableName() string    { return "nasub_settlement_reconcile" }
func (e *SettlementReconcile) GetId() interface{} { return e.Id }
