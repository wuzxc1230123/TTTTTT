package models

import (
	"go-admin/common/models"
)

// Broadcast 是一条播报（nasub_broadcast，「配置与运维 · 播报管理」页维护）：
// 管理员发布的全站公告，登录后在前台导航栏下方的播报条里滚动轮播（倒序，
// 最新在前，30 秒切一条）。一行 = 一条播报；Enabled 是发布开关，停用立即
// 从播报条撤下，不删历史。Title 是加粗的头部（如模型名/主题），Content 是
// 正文（如额度与限速口径）。
type Broadcast struct {
	models.Model
	Title   string `gorm:"size:64"`  // 头部（加粗展示）
	Content string `gorm:"size:255"` // 正文；可为空（只发标题）
	Enabled bool   `gorm:"default:true"`
	models.ControlBy
	models.ModelTime
}

func (*Broadcast) TableName() string    { return "nasub_broadcast" }
func (e *Broadcast) GetId() interface{} { return e.Id }
