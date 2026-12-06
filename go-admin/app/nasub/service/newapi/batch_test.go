package newapi

import (
	"encoding/json"
	"testing"
)

// 站点对批量状态的应答：new-api 回一个裸整数（改了几条）。此前按
// {changed,count} 这个对象形状解析，裸整数必然解析失败、方法恒返回 len(ids)
// ——调用方从此无从知道批量里有没改动的。
func TestBatchChangedReadsTheSitesAnswer(t *testing.T) {
	cases := []struct {
		name string
		data string
		want int
	}{
		{"new-api's bare count", `3`, 3},
		{"zero changed is a fact, not a fallback", `0`, 0},
		{"a wrapped count", `{"changed":2,"count":10}`, 2},
		{"an object that only counts what it touched", `{"count":7}`, 7},
		{"wrapped zero", `{"changed":0,"count":10}`, 0},
		{"the build says nothing", ``, -1},
		{"the build says null", `null`, -1},
		{"an empty object", `{}`, -1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := batchChanged(json.RawMessage(c.data))
			if err != nil {
				t.Fatalf("batchChanged(%s): %v", c.data, err)
			}
			if got != c.want {
				t.Fatalf("batchChanged(%s) = %d, want %d", c.data, got, c.want)
			}
		})
	}
	for _, bad := range []string{`"many"`, `{"changed":"two"}`, `[1,2]`} {
		if _, err := batchChanged(json.RawMessage(bad)); err == nil {
			t.Fatalf("batchChanged(%s) must refuse an answer it cannot read", bad)
		}
	}
}
