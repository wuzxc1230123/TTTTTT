package dto

// AdminKeyAnomalyGetReq 后台「渠道预警」的清单请求：status 三态（open 缺省
// 活跃 / resolved 已平息 / all），category 类别精确（展开成 kind IN）、kind
// 精确，owner/label/channelName 走快照列模糊，start/end 时间范围（unix 秒，
// 落在 last_seen_at——运营读序）。
type AdminKeyAnomalyGetReq struct {
	Status      string `form:"status"`
	Category    string `form:"category"`
	Kind        string `form:"kind"`
	Owner       string `form:"owner"`
	Label       string `form:"label"`
	ChannelName string `form:"channelName"`
	Start       int64  `form:"start"`
	End         int64  `form:"end"`
	Pagination  `search:"-"`
}

// AdminKeyAnomalyItem 一行预警台账：快照列自含定位信息（发现时刻定格，
// 渠道改名/删除后行仍可读），detail 是 JSON 现场证据串（前端解析展示）。
// category 由 kind 派生随行下发（模型层封闭映射，未知档位空串——页面退 —）。
type AdminKeyAnomalyItem struct {
	Id       int    `json:"id"`
	Kind     string `json:"kind"`
	Category string `json:"category"`
	RowId    int    `json:"rowId"`
	// SupplyKeyId 指回密钥管理页那次提交（明细定位用）
	SupplyKeyId     int    `json:"supplyKeyId"`
	SiteId          int    `json:"siteId"`
	SiteName        string `json:"siteName"`
	ChannelName     string `json:"channelName"`
	Label           string `json:"label"`
	ChannelType     string `json:"channelType"`
	OwnerName       string `json:"ownerName"`
	NewapiChannelId *int   `json:"newapiChannelId"`
	// Detail 是 JSON 现场证据（state/wantStatus/cachedStatus/attempts/
	// lastError/脏标志/回读阶梯档位，按档位裁剪）
	Detail      string `json:"detail"`
	Occurrences int    `json:"occurrences"`
	// FirstSeenAt/LastSeenAt/ResolvedAt 是 unix 秒；ResolvedAt=0 即活跃
	FirstSeenAt int64 `json:"firstSeenAt"`
	LastSeenAt  int64 `json:"lastSeenAt"`
	ResolvedAt  int64 `json:"resolvedAt"`
	// Resolved 是 resolvedAt>0 的派生布尔（前端状态列直接读）
	Resolved bool `json:"resolved"`
}
