package dto

// ---- 供应商（nasub 管理员创建的后台登录账号，固定挂默认「供应商」角色，
// 父子链接 = sys_user.create_by；档案 nasub_portal_profile 随账号落库，
// Level 1，携带创建时必选的折扣分组绑定）----

// SupplierGetPageReq 供应商清单搜索：keyword 对用户名/昵称模糊匹配；
// status 过滤（"2" 启用 / "1" 停用，空 = 全部——页面默认传 "2"）。
type SupplierGetPageReq struct {
	Pagination `search:"-"`
	Keyword    string `form:"keyword"`
	Status     string `form:"status"` // 2 / 1；空 = 全部
	CreatedFrom int64 `form:"createdFrom"`
	CreatedTo   int64 `form:"createdTo"`
}

// SupplierCreateReq 创建供应商的表单：角色固定为默认「供应商」，表单里没有
// 角色位；折扣分组必选（discountGroupId），档案随账号一并落库。
type SupplierCreateReq struct {
	Username        string `json:"username"`
	NickName        string `json:"nickName"`
	Password        string `json:"password"`
	DiscountGroupId int    `json:"discountGroupId"`
}

// SupplierUpdateReq 编辑供应商：昵称随时可改；密码留空 = 不修改；折扣分组
// 可换（同样须存在且启用）。用户名与角色不在表单里——登录身份与页面口径
// 都不许动。
type SupplierUpdateReq struct {
	Id              int    `uri:"id"`
	NickName        string `json:"nickName"`
	Password        string `json:"password"`
	DiscountGroupId int    `json:"discountGroupId"`
}

// SupplierIdReq 定位一个供应商（启停）。
type SupplierIdReq struct {
	Id int `uri:"id"`
}

// SupplierStatusReq 启停一个供应商：停用即框架登录链直接拒登。
type SupplierStatusReq struct {
	Id      int  `uri:"id"`
	Enabled bool `json:"enabled"`
}

// SupplierView 一行供应商。enabled 是 status("2"/"1") 的布尔投影；roleName
// 与 discountGroupName 由服务层批量解析。凭据（密码哈希）永不回显。
type SupplierView struct {
	Id                int    `json:"id"`
	Username          string `json:"username"`
	NickName          string `json:"nickName"`
	RoleId            int    `json:"roleId"`
	RoleName          string `json:"roleName"`
	DiscountGroupId   int    `json:"discountGroupId"`
	DiscountGroupName string `json:"discountGroupName"`
	Enabled           bool   `json:"enabled"`
	CreatedAt         int64  `json:"createdAt"` // unix 秒
}
