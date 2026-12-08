package service

import (
	"go-admin/app/nasub/service/funds"
)

// 资金量化的公式本体已上移到 service/funds（board 与 service 共用一份）。
// 这里保留包内旧名作薄壳，出账/结账的既有调用点不用动。

// quantize6 把资金值四舍五入到 6 位小数（DECIMAL(18,6) 的存储网格）。
func quantize6(v float64) float64 { return funds.Quantize6(v) }

// absorbResidual 让 values 的和严格等于 total（残差并进绝对值最大的行）。
func absorbResidual(values []float64, total float64) { funds.AbsorbResidual(values, total) }
