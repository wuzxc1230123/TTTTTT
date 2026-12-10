package dto

// ---- 子供应商（固定挂默认「子供应商」角色的后台登录账号，父子链接 =
// sys_user.create_by；创建只在工门户——由供应商自己发展名下子供应商，结算
// 仍各账各结。清单分两套口径：管理端全量（所有人的子供应商，creatorUsername
// 标归属）、工作台自建（只看自己创建的））----

// SubSupplierGetPageReq 子供应商清单搜索（两套口径共用）：keyword 对用户
// 名/昵称模糊匹配；status 过滤（"2" 启用 / "1" 停用，空 = 全部）。
type SubSupplierGetPageReq struct {
	Pagination `search:"-"`
	Keyword    string `form:"keyword"`
	Status     string `form:"status"` // 2 / 1；空 = 全部
	CreatedFrom int64 `form:"createdFrom"`
	CreatedTo   int64 `form:"createdTo"`
}

// SubSupplierCreateReq 工作台创建子供应商：供应商给名下添一个登录账号，
// 固定挂默认「子供应商」角色（不挑角色）；昵称可留空。
type SubSupplierCreateReq struct {
	Username string `json:"username"`
	NickName string `json:"nickName"`
	Password string `json:"password"`
}

// SubSupplierUpdateReq 编辑子供应商：昵称随时可改；密码留空 = 不修改。
// 用户名与角色不在表单里——登录身份与页面口径都不许动。
type SubSupplierUpdateReq struct {
	Id       int    `uri:"id"`
	NickName string `json:"nickName"`
	Password string `json:"password"`
}

// SubSupplierIdReq 定位一个子供应商（启停）。
type SubSupplierIdReq struct {
	Id int `uri:"id"`
}

// SubSupplierStatusReq 启停一个子供应商：停用即框架登录链直接拒登。
type SubSupplierStatusReq struct {
	Id      int  `uri:"id"`
	Enabled bool `json:"enabled"`
}

// SubSupplierView 一行子供应商。enabled 是 status("2"/"1") 的布尔投影；
// roleName 与 creatorUsername 由服务层解析（前者本页恒为「子供应商」，后者
// 是 create_by 指向的创建者用户名——管理端全量清单的归属列，建行人已删或
// create_by 缺行为空串）。凭据（密码哈希）永不回显。
type SubSupplierView struct {
	Id              int    `json:"id"`
	Username        string `json:"username"`
	NickName        string `json:"nickName"`
	RoleId          int    `json:"roleId"`
	RoleName        string `json:"roleName"`
	CreatorUsername string `json:"creatorUsername"`
	Enabled         bool   `json:"enabled"`
	CreatedAt       int64  `json:"createdAt"` // unix 秒
}
