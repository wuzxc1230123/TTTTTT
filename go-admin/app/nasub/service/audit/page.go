package audit

import (
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/dbx"
	"go-admin/app/nasub/models"
)

// PageQuery 是「操作日志」页的筛选条件。Start/End 是 unix 秒（0=不限）；
// Success 取 ""（全部）/"1"（成功）/"0"（失败）。动作与目标类型是精确
// 匹配（前端下拉给候选），操作人是模糊匹配。
type PageQuery struct {
	ActorName string
	Action    string
	Target    string
	TargetID  string
	Success   string
	Start     int64
	End       int64
	PageIndex int
	PageSize  int
}

// Row 是查询侧的一行，snake_case 与模块其余读 API 一致。TargetType 的
// 字段名跟着列走（gorm 按列名映射），对外 JSON 才叫 target。
type Row struct {
	Id         int             `json:"id"`
	ActorId    int             `json:"actor_id"`
	ActorName  string          `json:"actor_name"`
	Action     string          `json:"action"`
	TargetType string          `json:"target"`
	TargetId   string          `json:"target_id"`
	Success    bool            `json:"success"`
	Detail     json.RawMessage `json:"detail"`
	CreatedAt  time.Time       `json:"created_at"`
}

// Page 分页查审计表：时间倒序（最新在前），筛选条件全为可选项。审计表
// 只追加不更新，读侧不加锁也不走软删过滤以外的花样。
func Page(orm *gorm.DB, q PageQuery) ([]Row, int64, error) {
	if orm == nil {
		return nil, 0, errors.New("audit: orm is nil")
	}
	tx := orm.Model(&models.AuditLog{})
	if q.ActorName != "" {
		tx = tx.Where("actor_name LIKE ?", "%"+q.ActorName+"%")
	}
	if q.Action != "" {
		tx = tx.Where("action = ?", q.Action)
	}
	if q.Target != "" {
		tx = tx.Where("target_type = ?", q.Target)
	}
	if q.TargetID != "" {
		tx = tx.Where("target_id = ?", q.TargetID)
	}
	switch q.Success {
	case "1":
		tx = tx.Where("success = ?", true)
	case "0":
		tx = tx.Where("success = ?", false)
	}
	if q.Start > 0 {
		tx = tx.Where("created_at >= ?", time.Unix(q.Start, 0))
	}
	if q.End > 0 {
		tx = tx.Where("created_at <= ?", time.Unix(q.End, 0))
	}

	var count int64
	if err := tx.Count(&count).Error; err != nil {
		return nil, 0, err
	}
	page, size := q.PageIndex, q.PageSize
	if page <= 0 {
		page = 1
	}
	if size <= 0 || size > 200 {
		size = 20
	}
	rows := make([]Row, 0)
	err := dbx.PageScope(tx.Select("id, actor_id, actor_name, action, target_type, target_id, success, detail, created_at").
		Order("created_at DESC, id DESC"), page, size).
		Scan(&rows).Error
	return rows, count, err
}

// PageQueryFromForm 从 gin query 串构造 PageQuery，字段名与前端约定：
// actor_name/action/target/target_id/success/start/end/pageIndex/pageSize。
func PageQueryFromForm(get func(string) string) PageQuery {
	q := PageQuery{
		ActorName: get("actor_name"),
		Action:    get("action"),
		Target:    get("target"),
		TargetID:  get("target_id"),
		Success:   get("success"),
	}
	q.Start, _ = strconv.ParseInt(get("start"), 10, 64)
	q.End, _ = strconv.ParseInt(get("end"), 10, 64)
	q.PageIndex, _ = strconv.Atoi(get("pageIndex"))
	q.PageSize, _ = strconv.Atoi(get("pageSize"))
	return q
}
