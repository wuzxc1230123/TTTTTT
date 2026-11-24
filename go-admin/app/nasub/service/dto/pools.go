package dto

import (
	"go-admin/common/dto"
)

// PoolsGetPageReq 站点列表搜索。
type PoolsGetPageReq struct {
	dto.Pagination `search:"-"`
	Name           string `form:"name" search:"type:contains;column:name;table:nasub_pool"`
	All            string `form:"all"` // ""=仅启用（默认），"disabled"=仅禁用，"all"=全部
}

func (m *PoolsGetPageReq) GetNeedSearch() interface{} { return *m }

// PoolsInsertReq / PoolsUpdateReq 共用的表单体：空值保留已存的密文
// （见 connection.Input）。Dialect 空保留已存（新建即 new-api）。
type PoolsControl struct {
	Name                 string `json:"name"`
	AcceptNew            *bool  `json:"accept_new"`
	BaseURL              string `json:"base_url"`
	PAT                  string `json:"pat"`
	Dialect              string `json:"dialect"`
	ConfirmAddressChange bool   `json:"confirm_address_change"`
}

type PoolsInsertReq struct {
	PoolsControl
}

type PoolsUpdateReq struct {
	PoolsControl
	Id int `uri:"id"`
}

type PoolsGetReq struct {
	Id int `uri:"id"`
}

func (s *PoolsGetReq) GetId() interface{} { return s.Id }

// PoolsTestReq 与表单同体：测试连接只试不存（id 0 表示按新站点试）。
type PoolsTestReq struct {
	PoolsControl
	Id int `json:"id"`
}

// PoolView 是站点对外的全部：凭据只以"是否已设置"出现，
// 密文与 PAT 永不回显。
type PoolView struct {
	Id           int     `json:"id"`
	Name         string  `json:"name"`
	BaseUrl      string  `json:"base_url"`
	Dialect      string  `json:"dialect"` // newapi / subapi（空 = new-api）
	AcceptNew    bool    `json:"accept_new"`
	QuotaPerUnit float64 `json:"quota_per_unit"`
	Version      int     `json:"version"`
	PatSet       bool    `json:"pat_set"`
	LoginMode    bool    `json:"login_mode"`       // 凭据为 登录用户名:密码（渠道禁用/删除受远端平台管控）
	Reason       string  `json:"reason,omitempty"` // 空 = 可用
}
