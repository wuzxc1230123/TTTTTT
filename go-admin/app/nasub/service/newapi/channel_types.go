package newapi

import (
	"encoding/json"
	"slices"
	"strings"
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
	TestModel          *string         `json:"test_model"`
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

// listChannelInfo is channel_info as new-api's channel list returns it: an
// object without the per-key disabled reasons and times, which can quote
// upstream errors. Anything unreadable becomes an empty object.
func listChannelInfo(raw string) json.RawMessage {
	var m map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &m) != nil || m == nil {
		return json.RawMessage("{}")
	}
	delete(m, "multi_key_disabled_reason")
	delete(m, "multi_key_disabled_time")
	b, err := json.Marshal(m)
	if err != nil {
		return json.RawMessage("{}")
	}
	return b
}

// Groups is the sorted set of the groups in channels' comma-separated lists.
func Groups(lists ...string) []string {
	out := []string{}
	for _, l := range lists {
		for g := range strings.SplitSeq(l, ",") {
			if g = strings.TrimSpace(g); g != "" {
				out = append(out, g)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}
