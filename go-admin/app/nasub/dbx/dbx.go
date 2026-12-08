// Package dbx is the nasub-wide query-shape vocabulary: the pagination and
// enabled-filter scopes every hand-written list shares. Both service and
// service/channels import it — a leaf on purpose (it must never grow a
// dependency back into either).
//
// nasub 各手写列表共用的查询形状：分页与启用过滤 scope。service 与
// service/channels 两边都引它——刻意保持叶子包（不得反向依赖任何业务包）。
package dbx

import "gorm.io/gorm"

// PageScope applies the server-side page window: LIMIT pageSize OFFSET
// (pageIndex-1)*pageSize. The dto's GetPageIndex/GetPageSize carry the
// defaults (1 / 10), so the unguarded form is for requests whose DTO already
// normalizes them.
func PageScope(q *gorm.DB, pageIndex, pageSize int) *gorm.DB {
	return q.Limit(pageSize).Offset((pageIndex - 1) * pageSize)
}

// PageScopeOpt is the guarded variant for queries paged from raw request
// fields: pageSize <= 0 keeps the query unpaginated, a page below 2 starts
// at the first page (Offset 0) — same rows the inline `if pageSize > 0`
// ladders used to produce.
func PageScopeOpt(q *gorm.DB, pageIndex, pageSize int) *gorm.DB {
	if pageSize <= 0 {
		return q
	}
	if pageIndex < 2 {
		pageIndex = 1
	}
	return q.Limit(pageSize).Offset((pageIndex - 1) * pageSize)
}

// EnabledScope is the enabled-filter switch the list endpoints shared in
// three copies: the empty value and "enabled" keep only enabled rows
// （默认仅启用）, "disabled" keeps only disabled ones, anything else
// （"all"） filters nothing.
func EnabledScope(q *gorm.DB, col, v string) *gorm.DB {
	switch v {
	case "", "enabled":
		return q.Where(col+" = ?", true)
	case "disabled":
		return q.Where(col+" = ?", false)
	}
	return q
}

// ToggleScope is the explicit tri-state variant: only the literal values
// filter ("enabled" / "disabled"); the empty value lists everything — the
// shape the broadcast list uses, where "" means no status filter.
func ToggleScope(q *gorm.DB, col, v string) *gorm.DB {
	switch v {
	case "enabled":
		return q.Where(col+" = ?", true)
	case "disabled":
		return q.Where(col+" = ?", false)
	}
	return q
}
