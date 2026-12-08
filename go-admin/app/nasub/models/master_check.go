package models

import "time"

// MasterCheck 主密钥的封存校验值：一行（id = 1），内容是用主密钥自己封住的
// 一句固定话。进程启动时先解它——解不开，说明手里的主密钥不是封存库内凭据
// 的那一把，拒绝启动（runtime.verifyMasterKey）。此前换钥只在逐条解密时才
// 失败：站点全部「打不开」，启动日志里没有一行能把它和站点故障分开，而主
// 密钥一换，库里的站点 PAT 与模板代理凭据就全部作废（方案决策点 D4）。
type MasterCheck struct {
	ID        uint8  `gorm:"primaryKey"` // 恒为 1
	Sealed    []byte `gorm:"type:blob"`
	CreatedAt time.Time
}

func (*MasterCheck) TableName() string { return "nasub_master_check" }
