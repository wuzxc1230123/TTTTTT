package newapi

import (
	"encoding/json"
)

// Channel has the JSON shape of new-api's channel list, minus the key, remark
// and settings. Pointers are the columns new-api itself returns as nullable.
type Channel struct {
	ID                 int             `json:"id"`
	Type               int             `json:"type"`
	Name               string          `json:"name"`
	Status             int             `json:"status"`
	Group              string          `json:"group"`
	Models             string          `json:"models"`
	Priority           *int64          `json:"priority"`
	Weight             *int64          `json:"weight"`
	UsedQuota          int64           `json:"used_quota"`
	Balance            float64         `json:"balance"`
	BalanceUpdatedTime int64           `json:"balance_updated_time"`
	ResponseTime       int64           `json:"response_time"`
	TestTime           int64           `json:"test_time"`
	CreatedTime        int64           `json:"created_time"`
	BaseURL            *string         `json:"base_url"`
	Tag                *string         `json:"tag"`
	AutoBan            *int64          `json:"auto_ban"`
	ChannelInfo        json.RawMessage `json:"channel_info"`
	OtherInfo          string          `json:"other_info"`
}

// MultiKeySize is the number of keys of a multi-key channel, 0 for any other.
func (c Channel) MultiKeySize() int {
	var info struct {
		IsMultiKey   bool `json:"is_multi_key"`
		MultiKeySize int  `json:"multi_key_size"`
	}
	if json.Unmarshal(c.ChannelInfo, &info) != nil || !info.IsMultiKey {
		return 0
	}
	return info.MultiKeySize
}

// reasonClipRunes caps one per-key disable reason: the upstream error text can
// quote whole response bodies, and a 50-key channel must not blow up the
// cached row.
const reasonClipRunes = 200

// listChannelInfo is channel_info as new-api's channel list returns it. The
// per-key disable reasons are KEPT, each clipped — they are the child
// channel's errors and must ride the sync into the status tooltip (只删时间，
// 报错原因不能丢)。Anything unreadable becomes an empty object.
func listChannelInfo(raw string) json.RawMessage {
	var m map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &m) != nil || m == nil {
		return json.RawMessage("{}")
	}
	if reasons, ok := m["multi_key_disabled_reason"]; ok {
		m["multi_key_disabled_reason"] = clipKeyReasons(reasons)
	}
	delete(m, "multi_key_disabled_time")
	b, err := json.Marshal(m)
	if err != nil {
		return json.RawMessage("{}")
	}
	return b
}

// clipKeyReasons clips every per-key reason to reasonClipRunes runes. A shape
// the decoder doesn't recognise is returned unchanged — never destructive on
// unknown data.
func clipKeyReasons(raw json.RawMessage) json.RawMessage {
	var reasons map[string]string
	if json.Unmarshal(raw, &reasons) != nil {
		return raw
	}
	clipped := make(map[string]string, len(reasons))
	for k, v := range reasons {
		if runes := []rune(v); len(runes) > reasonClipRunes {
			v = string(runes[:reasonClipRunes])
		}
		clipped[k] = v
	}
	out, err := json.Marshal(clipped)
	if err != nil {
		return raw
	}
	return out
}
