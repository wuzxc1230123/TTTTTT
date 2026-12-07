package dto

import contractdto "github.com/go-admin-team/go-admin-core/v2/sdk/contract/dto"

// MaxPageSize is the largest page a nasub list serves.
const MaxPageSize = 1000

// Pagination is the page a list request asks for: the core contractdto
// pagination (same fields, same query names pageIndex / pageSize) with a
// ceiling on the page size. The core getter defaults an unset size to 10 but
// never bounds a set one — pageSize=1000000 asked for a whole table in one
// answer, by any signed-in caller, suppliers included. Above MaxPageSize a
// page is served as MaxPageSize rows and the answer says so (the handlers
// echo GetPageSize). nasub 的列表 DTO 一律嵌这一份，不要嵌 common/dto 的。
type Pagination contractdto.Pagination

// GetPageIndex is the core default: an unset or non-positive index is page 1.
func (m *Pagination) GetPageIndex() int {
	if m.PageIndex <= 0 {
		m.PageIndex = 1
	}
	return m.PageIndex
}

// GetPageSize answers the page size: 10 when unset, never above MaxPageSize.
func (m *Pagination) GetPageSize() int {
	if m.PageSize <= 0 {
		m.PageSize = 10
	}
	if m.PageSize > MaxPageSize {
		m.PageSize = MaxPageSize
	}
	return m.PageSize
}
