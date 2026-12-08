// Package funds is the single home of money/quota grid math: the storage
// layer is DECIMAL(18,6), and every float64 value that lands there must be
// snapped onto the same 6-decimal grid first, or "the Go value" and "the
// stored value" drift apart in the last bit — and with them every Σ(rows) =
// total identity that reconciliation relies on.
//
// 资金量化。存储层全部是 DECIMAL(18,6)，Go 侧 float64 的计算值带着表示误差
// 落库——数据库按 6 位小数舍入之后，读回的值与刚写的值可能差在末位。资金
// 值写库前先过 Quantize6 收口：Go 值 = 存储值，Σ(明细面额) = 账单面额、
// Σ(行应付) = 账单应付才能在存储值上逐位成立，水位 CAS 的比较双方也回到
// 同一张网格上。
//
// 量化粒度是存储口径，不是业务口径（分/厘的展示舍入是读侧的事）：这里唯一
// 的职责是消灭「Go 算的」与「库里存的」之间的差。超过 float64 精度网格的
// 量级（quota 有效数字 ≳16 位）量化退化为原值——那是水位 CAS 整数化要解
// 的规模悬崖，不在这一层硬撑。
//
// service（bills/suppliers 的出账与结账）与 board（仪表盘读数）共用本包，
// 各自不再持有公式副本——改网格粒度只有这一处要动。
package funds

import (
	"math"

	"go-admin/app/nasub/service/connection"
)

const moneyScale = 1e6

// Quantize6 snaps a money value onto the DECIMAL(18,6) storage grid
// （四舍五入到 6 位小数）.
func Quantize6(v float64) float64 {
	return math.Round(v*moneyScale) / moneyScale
}

// QuotaPerUnit is the home pool's quota-per-dollar — the unit every
// home-quota figure divides by (请求日志页、渠道/批次列表价目同源). 0 when
// the runtime has no home pool or the unit is unset: callers keep the 0
// (figures read as zero rather than lie).
func QuotaPerUnit(pools *connection.Pools) float64 {
	if pools == nil {
		return 0
	}
	if home := pools.Home(); home != nil {
		return home.QuotaPerUnit
	}
	return 0
}

// QuotaToUSD turns a home-unit quota sum into dollars; 0 when the home
// pool's unit is unknown (the figure is unreadable anyway).
func QuotaToUSD(pools *connection.Pools, quota float64) float64 {
	if qpu := QuotaPerUnit(pools); qpu > 0 {
		return quota / qpu
	}
	return 0
}

// AbsorbResidual makes values sum to exactly total: the quantization residual
// goes into the row with the largest absolute value (least relative
// distortion; negative rows included). Rounding rows independently never sums
// to the rounded total — decimal or float — and the last-bit drift only
// widens under float scaling; largest-row absorption is the standard ledger
// close-out. Pass already-quantized values so the residual sits on the grid
// and the absorbing row stays on it.
// （让 values 的和严格等于 total：量化的残差并进绝对值最大的那一行。传入
// 的值应已量化——残差因此落在网格上，吸收后的行仍在网格上。）
func AbsorbResidual(values []float64, total float64) {
	if len(values) == 0 {
		return
	}
	sum := 0.0
	max := 0
	for i, v := range values {
		sum += v
		if math.Abs(v) > math.Abs(values[max]) {
			max = i
		}
	}
	if res := total - sum; res != 0 {
		values[max] = Quantize6(values[max] + res)
	}
}
