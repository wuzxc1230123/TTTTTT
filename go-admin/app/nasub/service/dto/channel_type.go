package dto

// ChannelTypeView 一行渠道分类。sort 是显示顺序（模型配置页菜单与站点
// 推送规则的行序）；typeCode 是 new-api 的数字渠道类型码（上传密钥推送
// 建渠道取它，0 = 未配置）。
type ChannelTypeView struct {
	Groups   []string `json:"groups,omitempty"`
	Models   []string `json:"models,omitempty"`
	Id       int      `json:"id"`
	Value    string   `json:"value"`
	Name     string   `json:"name"`
	Sort     int      `json:"sort"`
	Enabled  bool     `json:"enabled"`
	TypeCode int      `json:"typeCode"`
}

// ChannelTypeControl 新建/修改分类的表单。value 只在新建时生效（修改带了
// 也按锁定处理，不落库）；typeCode 新建可一并带上（缺省 0 = 未配置），
// 修改可单独补——推送建渠道靠它。
type ChannelTypeControl struct {
	Value    string `json:"value"`
	Name     string `json:"name"`
	TypeCode int    `json:"typeCode"`
}

// ChannelTypeIdReq 定位一个分类（修改/启停）。
type ChannelTypeIdReq struct {
	Id int `uri:"id"`
}

// ChannelTypeStatusReq 启停一个分类（uri 定位 + body 开关，同站点规则
// 的双绑定形态）：停用即从模型配置菜单、批量添加校验与站点推送规则中
// 撤下，行与名单留库。
type ChannelTypeStatusReq struct {
	Id      int  `uri:"id"`
	Enabled bool `json:"enabled"`
}
