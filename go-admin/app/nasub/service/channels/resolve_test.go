package channels

import (
	"encoding/json"
	"testing"
)

// merged 的失联合成行：没有站点缓存可透传时，把 placement 留存的
// cached_publication 注入 other_info，失联页明细的状态列才有远端原因。

func TestMergedInjectsCachedPublication(t *testing.T) {
	const pub = `{"supplier_publication":{"state":"config_invalid","note_code":"multi_key_publication_unsupported"}}`
	m := Mapping{ChannelID: 42, Name: "x", WantStatus: 1, Spec: json.RawMessage(`{}`),
		Placements: []Placement{
			{PoolID: 72, Seq: 2, State: "created"}, // 无留存，跳过
			{PoolID: 71, Seq: 1, State: "created", CachedPublication: pub},
		}}
	c, exists := merged(nil, target{m: m})
	if exists {
		t.Fatal("row without lives/down must not claim existence")
	}
	if c.OtherInfo != pub {
		t.Fatalf("other_info = %q, want the kept publication (lead placement first)", c.OtherInfo)
	}
}

func TestMergedWithoutPublicationLeavesOtherInfoEmpty(t *testing.T) {
	m := Mapping{ChannelID: 43, Name: "y", WantStatus: 1, Spec: json.RawMessage(`{}`),
		Placements: []Placement{{PoolID: 71, Seq: 1, State: "created"}}}
	c, _ := merged(nil, target{m: m})
	if c.OtherInfo != "" {
		t.Fatalf("other_info = %q, want empty", c.OtherInfo)
	}
}
