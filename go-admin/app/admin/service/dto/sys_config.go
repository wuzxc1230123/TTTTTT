package dto

// sys_config 只剩运行时读与参数设置页读写,CRUD 管理页已下线。

type SysConfigGetToSysAppReq struct {
	IsFrontend string `form:"isFrontend" search:"type:exact;column:is_frontend;table:sys_config"`
}

func (m *SysConfigGetToSysAppReq) GetNeedSearch() interface{} {
	return *m
}

// GetSetSysConfigReq 参数设置页的一行:key 与新值。
type GetSetSysConfigReq struct {
	ConfigKey   string `json:"configKey"`
	ConfigValue string `json:"configValue"`
}

// SysConfigByKeyReq 按 key 读一条运行时配置。
type SysConfigByKeyReq struct {
	ConfigKey string `uri:"configKey"`
}

type GetSysConfigByKEYForServiceResp struct {
	ConfigKey   string `json:"configKey"`
	ConfigValue string `json:"configValue"`
}
