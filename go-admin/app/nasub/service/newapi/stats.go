package newapi

// StatRow is one hour of use of a model or by an end user, shaped like a row of
// new-api's quota_data. Count covers consumption only; refunds reduce Quota.
type StatRow struct {
	CreatedAt           int64  `json:"created_at"`             // start of the hour; for ChannelStats, of the range
	ChannelID           int    `json:"channel_id,omitempty"`   // ChannelStats only
	ChannelName         string `json:"channel_name,omitempty"` // ChannelStats only, filled by the caller
	ModelName           string `json:"model_name,omitempty"`
	Username            string `json:"username,omitempty"`
	Count               int64  `json:"count"`
	Quota               int64  `json:"quota"`
	TokenUsed           int64  `json:"token_used"`
	CacheReadTokens     int64  `json:"cache_read_tokens"`
	CacheCreationTokens int64  `json:"cache_creation_tokens"`
}

// Usage is what a log-stat strip is made of, for one source: consumption
// whatever type f asks for, and the tokens and {created_at, use_time} of every
// log of the last 60 seconds whatever range it asks for. Channel tests count, as
// they are in the list above it.
type Usage struct {
	Quota, Tokens int64
	Spans         [][2]int64
}

// PerfCount is what logs offer in place of new-api's in-memory samples, for a
// model: requests are consumption and error rows (errors count per failed
// attempt), latency has the second resolution of use_time, and throughput only
// counts requests that took a measurable time.
type PerfCount struct{ Requests, Success, UseTime, OutTokens, OutTime int64 }

// FlowRow has the JSON shape of new-api's /api/data/flow. Only full rows carry
// who sent the requests.
type FlowRow struct {
	UserID      int64  `json:"user_id,omitempty"`
	Username    string `json:"username,omitempty"`
	TokenID     int64  `json:"token_id,omitempty"`
	TokenName   string `json:"token_name,omitempty"`
	UseGroup    string `json:"use_group,omitempty"`
	ChannelID   int    `json:"channel_id"`
	ChannelName string `json:"channel_name,omitempty"` // filled by the caller from its own mapping
	ModelName   string `json:"model_name"`
	TokenUsed   int64  `json:"token_used"`
	Count       int64  `json:"count"`
	Quota       int64  `json:"quota"`
}
