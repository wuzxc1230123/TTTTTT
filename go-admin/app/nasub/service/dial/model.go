// Package dial is the pool dialect layer: the canonical models every module
// of a pool's management API maps to, the field-mapping engine (codec) that
// does the mapping, dialect descriptors that declare a pool's exact shapes,
// and the generic driver that interprets a descriptor over HTTP.
//
// 业务层只依赖本包的标准模型与模块接口；厂商形状（new-api 的字段名、包络、
// 分页、枚举）止步于描述符与驱动（设计文档 pool-dialect-design.md v2）。
package dial

import (
	"encoding/json"
)

// Status is a channel (or key) state in the canonical vocabulary. Every
// dialect's own status codes map here through the descriptor's enums.
type Status string

const (
	StatusEnabled  Status = "enabled"
	StatusDisabled Status = "disabled"
	StatusAuto     Status = "auto" // disabled by the upstream's own test
	StatusUnknown  Status = "unknown"
)

// KeyMode is how one channel carries keys: one key, one key per line pushed
// as separate channels (batch), or all keys inside one channel (multi).
type KeyMode string

const (
	ModeSingle KeyMode = "single"
	ModeBatch  KeyMode = "batch"
	ModeMulti  KeyMode = "multi"
)

// KeyStatus is one key of a multi-key channel.
type KeyStatus struct {
	Index        int    `json:"index"`
	Status       Status `json:"status"`
	DisabledTime int64  `json:"disabled_time"`
	Reason       string `json:"reason"`
}

// KeyMaterial is a channel's key payload. Keys are the pool's secrets: they
// travel to the driver only, never into errors, logs or audit rows.
type KeyMaterial struct {
	Mode    KeyMode     `json:"mode"`
	Keys    []string    `json:"keys,omitempty"`
	KeyMode string      `json:"keyMode,omitempty"` // the upstream's multi-key split mode
	Status  []KeyStatus `json:"statuses,omitempty"`
}

// Joined is the keys as a channel-create body wants them: one string, one key
// per line for batch and multi.
func (k KeyMaterial) Joined() string {
	if len(k.Keys) == 0 {
		return ""
	}
	out := k.Keys[0]
	for _, key := range k.Keys[1:] {
		out += "\n" + key
	}
	return out
}

// Channel is one channel of a pool, in the canonical shape.
type Channel struct {
	ID           int          `dial:"id" json:"id"`
	Type         int          `dial:"type" json:"type"`
	Name         string       `dial:"name" json:"name"`
	Status       Status       `dial:"status" json:"status"`
	Group        string       `dial:"group" json:"group"`
	Models       []string     `dial:"models" json:"models"`
	Priority     int64        `dial:"priority" json:"priority"`
	Weight       int          `dial:"weight" json:"weight"`
	BaseURL      *string      `dial:"baseURL" json:"base_url,omitempty"`
	TestModel    *string      `dial:"testModel" json:"test_model,omitempty"`
	UsedQuota    int64        `dial:"usedQuota" json:"used_quota"`
	Balance      float64      `dial:"balance" json:"balance"`
	CreatedAt    int64        `dial:"createdAt" json:"created_at"`
	TestTime     int64        `dial:"testTime" json:"test_time"`
	ResponseTime int64        `dial:"responseTime" json:"response_time"`
	AutoBan      *bool        `dial:"autoBan" json:"auto_ban,omitempty"`
	MultiKey     KeyMaterial  `dial:"multiKey" json:"multi_key"`
	Extra        json.RawMessage `dial:"-" json:"extra,omitempty"` // unmapped upstream fields, kept verbatim
}

// Log is one usage row of a pool's log store, in the canonical shape.
type Log struct {
	ID                 int64  `dial:"id"`
	CreatedAt          int64  `dial:"createdAt"`
	Type               int    `dial:"type"` // the dialect's own log kinds; consume/refund semantics are the aggregation's
	ChannelID          int    `dial:"channelID"`
	ChannelName        string `dial:"channelName"`
	ModelName          string `dial:"modelName"`
	Quota              int64  `dial:"quota"`
	PromptTokens       int64  `dial:"promptTokens"`
	CompletionTokens   int64  `dial:"completionTokens"`
	UseTime            int64  `dial:"useTime"`
	IsStream           bool   `dial:"isStream"`
	Content            string `dial:"content"`
	Username           string `dial:"username"`
	TokenName          string `dial:"tokenName"`
	IP                 string `dial:"ip"`
	Group              string `dial:"group"`
	RequestID          string `dial:"requestID"`
	UpstreamRequestID  string `dial:"upstreamRequestID"`
	Other              string `dial:"other"`
}

// Unit is a pool's quota-to-dollar rate: QuotaPerUnit quota is one dollar.
type Unit struct {
	QuotaPerUnit float64
}

// Group is one routing group a pool knows. ID is 0 for dialects whose group
// list is plain names (new-api) — only object-row dialects carry it.
type Group struct {
	ID   int64
	Name string
}

// TestResult is a channel test as the pool reports it. A failed test is a
// result, not an error.
type TestResult struct {
	OK      bool
	Message string
	Seconds float64
}

// CreateInput is one channel-create call: the channel (with its keys) and the
// mode the pool should take. Batch semantics — one body, one key per line,
// many channels back — live in the driver, not in any mapping.
type CreateInput struct {
	Mode        KeyMode
	MultiKeyMode string
	Channel     Channel // MultiKey.Keys carries the key lines
}
