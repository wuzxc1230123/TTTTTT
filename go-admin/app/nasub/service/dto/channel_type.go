package dto

// ChannelTypeView 一行渠道分类。sort 是显示顺序（模型配置页菜单与站点
// 推送规则的行序）。平台原生的渠道类型码不在目录视图里——各平台
// adapter 自带映射（见 newapi 包）。
type ChannelTypeView struct {
	Groups  []string `json:"groups,omitempty"`
	Models  []string `json:"models,omitempty"`
	Id      int      `json:"id"`
	Value   string   `json:"value"`
	Name    string   `json:"name"`
	Sort    int      `json:"sort"`
	Enabled bool     `json:"enabled"`
}

// ChannelTypeControl 新建/修改分类的表单。value 只在新建时生效（修改带了
// 也按锁定处理，不落库）。
type ChannelTypeControl struct {
	Value string `json:"value"`
	Name  string `json:"name"`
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
