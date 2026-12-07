package dto

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	contractdto "github.com/go-admin-team/go-admin-core/v2/sdk/contract/dto"
)

// page is how the services read a list request's pagination.
type page interface {
	GetPageIndex() int
	GetPageSize() int
}

// 列表分页的口径：没给页大小按 10；给了就照给——但有上限。核心的
// GetPageSize 只兜下限，pageSize=1000000 是整张表一次答完，任何登录用户
// （含供应商）都点得动。上限以下的请求原样生效，页面照旧。
func TestPaginationCapsThePageSize(t *testing.T) {
	for _, tc := range []struct {
		asked, want int
	}{
		{0, 10}, {-5, 10}, {20, 20}, {100, 100}, {MaxPageSize, MaxPageSize},
		{MaxPageSize + 1, MaxPageSize}, {1_000_000, MaxPageSize},
	} {
		p := Pagination{Pagination: contractdto.Pagination{PageIndex: 3, PageSize: tc.asked}}
		if got := p.GetPageSize(); got != tc.want {
			t.Errorf("GetPageSize() with pageSize=%d = %d, want %d", tc.asked, got, tc.want)
		}
	}
	if got := (&Pagination{}).GetPageIndex(); got != 1 {
		t.Errorf("GetPageIndex() on zero value = %d, want 1", got)
	}
}

// Pagination 内嵌核心分页后,query 里的 pageIndex/pageSize 要能穿透两层
// 匿名嵌套(DTO → Pagination → contractdto.Pagination)落进字段——gin 的
// 表单绑定按匿名结构体下钻,这里钉住它,防止谁把字段搬回顶层或改成
// 命名嵌套时没人发现绑定断了。
func TestPaginationBindsFromTwoNestedLevels(t *testing.T) {
	gin.SetMode(gin.TestMode)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/?pageIndex=2&pageSize=999999", nil)

	var req BroadcastGetPageReq
	if err := c.ShouldBindQuery(&req); err != nil {
		t.Fatalf("bind query: %v", err)
	}
	if got := req.GetPageIndex(); got != 2 {
		t.Errorf("GetPageIndex() = %d, want 2", got)
	}
	if got := req.GetPageSize(); got != MaxPageSize {
		t.Errorf("GetPageSize() = %d, want the cap %d", got, MaxPageSize)
	}
}

// 每个带分页的 DTO 都嵌 nasub 自己的 Pagination（带上限的那份）：嵌了
// common/dto 的核心别名就等于没有上限。新增列表 DTO 时把它加进这两处。
func TestPagedRequestsEmbedTheCappedPagination(t *testing.T) {
	var (
		_ page = (*Pagination)(nil)
		_ page = (*PoolsGetPageReq)(nil)
		_ page = (*ChannelsGetPageReq)(nil)
		_ page = (*SuppliesGetPageReq)(nil)
		_ page = (*AnomaliesGetPageReq)(nil)
		_ page = (*ProxyPoolGetPageReq)(nil)
		_ page = (*TemplateGetPageReq)(nil)
		_ page = (*RateAppliesGetPageReq)(nil)
		_ page = (*OwnRateAppliesGetPageReq)(nil)
		_ page = (*RateTypesGetReq)(nil)
		_ page = (*SuppliersGetPageReq)(nil)
		_ page = (*SubSuppliersGetPageReq)(nil)
		_ page = (*SettlementsGetPageReq)(nil)
		_ page = (*SettlementsAllGetPageReq)(nil)
		_ page = (*SettleItemsReq)(nil)

		pools, channels     = &PoolsGetPageReq{}, &ChannelsGetPageReq{}
		supplies, anomalies = &SuppliesGetPageReq{}, &AnomaliesGetPageReq{}
		proxies, templates  = &ProxyPoolGetPageReq{}, &TemplateGetPageReq{}
		applies, own, types = &RateAppliesGetPageReq{}, &OwnRateAppliesGetPageReq{}, &RateTypesGetReq{}
		users, subs         = &SuppliersGetPageReq{}, &SubSuppliersGetPageReq{}
		settlements, ledger = &SettlementsGetPageReq{}, &SettlementsAllGetPageReq{}
		items               = &SettleItemsReq{}
	)
	for name, p := range map[string]*Pagination{
		"PoolsGetPageReq":          &pools.Pagination,
		"ChannelsGetPageReq":       &channels.Pagination,
		"SuppliesGetPageReq":       &supplies.Pagination,
		"AnomaliesGetPageReq":      &anomalies.Pagination,
		"ProxyPoolGetPageReq":      &proxies.Pagination,
		"TemplateGetPageReq":       &templates.Pagination,
		"RateAppliesGetPageReq":    &applies.Pagination,
		"OwnRateAppliesGetPageReq": &own.Pagination,
		"RateTypesGetReq":          &types.Pagination,
		"SuppliersGetPageReq":      &users.Pagination,
		"SubSuppliersGetPageReq":   &subs.Pagination,
		"SettlementsGetPageReq":    &settlements.Pagination,
		"SettlementsAllGetPageReq": &ledger.Pagination,
		"SettleItemsReq":           &items.Pagination,
	} {
		p.PageSize = 5_000_000
		if got := p.GetPageSize(); got != MaxPageSize {
			t.Errorf("%s answered pageSize=%d; want the cap %d", name, got, MaxPageSize)
		}
	}
}
