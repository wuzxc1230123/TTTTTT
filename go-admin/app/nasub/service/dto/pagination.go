package dto

import contractdto "github.com/go-admin-team/go-admin-core/v2/sdk/contract/dto"

// MaxPageSize is the largest page a nasub list serves.
const MaxPageSize = 1000

// Pagination is the page a list request asks for: the core contractdto
// pagination (same query names pageIndex / pageSize) with a ceiling on the
// page size. The core getter defaults an unset size to 10 but never bounds a
// set one — pageSize=1000000 asked for a whole table in one answer, by any
// signed-in caller, suppliers included. Above MaxPageSize a page is served as
// MaxPageSize rows and the answer says so (the handlers echo GetPageSize).
// nasub 的列表 DTO 一律嵌这一份，不要嵌 common/dto 的。
//
// 为什么是内嵌而不是别名:别名就是核心类型本身,GetPageSize 会用核心那份
// 只兜下限的实现,上限直接消失;内嵌 + 同名方法遮蔽住提升的同名方法,钳制
// 才留得住。也不能写成 `type Pagination contractdto.Pagination` 的定义
// 类型形态——checksilent 的 contract-shim-alias 专拦这个(定义类型丢方法
// 集,嵌它的模型在第三方代码里会编译不过);结构体字面量的右值不在那条
// 规则的射程内。字段照常提升,gin 的表单绑定会下钻匿名嵌套结构
// (pagination_test.go 有双层绑定的实测)。
type Pagination struct {
	contractdto.Pagination
}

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
