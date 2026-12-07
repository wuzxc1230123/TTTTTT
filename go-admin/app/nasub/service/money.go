package service

import (
	"math"
)

// 资金量化。存储层全部是 DECIMAL(18,6)，Go 侧 float64 的计算值带着表示误差
// 落库——数据库按 6 位小数舍入之后，读回的值与刚写的值可能差在末位。资金
// 值写库前先过 quantize6 收口：Go 值 = 存储值，Σ(明细面额) = 账单面额、
// Σ(行应付) = 账单应付才能在存储值上逐位成立，水位 CAS 的比较双方也回到
// 同一张网格上。
//
// 量化粒度是存储口径，不是业务口径（分/厘的展示舍入是读侧的事）：这里唯一
// 的职责是消灭「Go 算的」与「库里存的」之间的差。超过 float64 精度网格的
// 量级（quota 有效数字 ≳16 位）量化退化为原值——那是水位 CAS 整数化要解
// 的规模悬崖，不在这一层硬撑。

const moneyScale = 1e6

// quantize6 把资金值四舍五入到 6 位小数（DECIMAL(18,6) 的存储网格）。
func quantize6(v float64) float64 {
	return math.Round(v*moneyScale) / moneyScale
}

// absorbResidual 让 values 的和严格等于 total：量化的残差并进绝对值最大的
// 那一行（相对失真最小，负值行同样适用）。十进制下「各行舍入之和 = 合计的
// 舍入」本就不成立，浮点定标再放大一点——末行吸收是账务系统的标准收口。
// 传入的值应已量化（残差因此落在网格上，吸收后的行仍在网格上）。
func absorbResidual(values []float64, total float64) {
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
		values[max] = quantize6(values[max] + res)
	}
}
