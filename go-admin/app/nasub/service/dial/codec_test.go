package dial

import (
	"encoding/json"
	"testing"
)

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestCodecDecodeEnumsSplitsDefaults(t *testing.T) {
	codec, err := NewCodec("channelRow", map[string]FieldSpec{
		"id":       {From: "$.id", Type: "int"},
		"status":   {From: "$.status", Enum: map[string]string{"1": "enabled", "2": "disabled", "3": "auto"}, Default: "unknown"},
		"models":   {From: "$.models", Split: ",", Trim: true},
		"priority": {From: "$.priority", Type: "int64", Default: 0},
		"baseURL":  {From: "$.base_url", Type: "string", EmptyAsNull: true},
		"autoBan":  {From: "$.auto_ban", Type: "bool-ptr"},
		"multiKey": {From: "$.channel_info.is_multi_key", Type: "bool", Default: false},
	}, []string{"$.other_info"})
	if err != nil {
		t.Fatal(err)
	}
	row, err := codec.Decode([]byte(`{"id":55,"status":1,"models":" GLM-5.3 , GLM-4 ","base_url":"","auto_ban":1,
		"channel_info":{"is_multi_key":false},"other_info":"{}","remark":"dropped"}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := row.Int64("id"); got != 55 {
		t.Fatalf("id: %d", got)
	}
	if row.Str("status") != "enabled" {
		t.Fatalf("status: %q", row.Str("status"))
	}
	models := row.Strs("models")
	if len(models) != 2 || models[0] != "GLM-5.3" || models[1] != "GLM-4" {
		t.Fatalf("models: %v", models)
	}
	if row.Int64("priority") != 0 {
		t.Fatalf("priority default: %d", row.Int64("priority"))
	}
	if row.OptStr("baseURL") != nil {
		t.Fatalf("empty base_url should be null")
	}
	if ab := row.OptBool("autoBan"); ab == nil || !*ab {
		t.Fatalf("auto_ban 1 should decode to true")
	}
	if row.Bool("multiKey") {
		t.Fatalf("multiKey should be false")
	}
	if string(row.Extra) != `{"other_info":"{}"}` {
		t.Fatalf("keep: %s", row.Extra)
	}
}

func TestCodecUnknownEnumUsesDefault(t *testing.T) {
	codec, err := NewCodec("ch", map[string]FieldSpec{
		"status": {From: "$.status", Enum: map[string]string{"1": "enabled"}, Default: "unknown"},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	row, err := codec.Decode([]byte(`{"status":99}`))
	if err != nil {
		t.Fatal(err)
	}
	if row.Str("status") != "unknown" {
		t.Fatalf("status: %q", row.Str("status"))
	}
}

func TestCodecDecodeErrorWithoutDefault(t *testing.T) {
	codec, err := NewCodec("ch", map[string]FieldSpec{
		"status": {From: "$.status", Enum: map[string]string{"1": "enabled"}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = codec.Decode([]byte(`{"status":99}`)); err == nil {
		t.Fatal("unknown enum without default must error")
	}
}

func TestCodecRoundTrip(t *testing.T) {
	codec, err := NewCodec("row", map[string]FieldSpec{
		"id":     {From: "$.id", Type: "int64"},
		"status": {From: "$.status", Enum: map[string]string{"1": "enabled", "2": "disabled"}},
		"models": {From: "$.models", Split: ","},
		"flag":   {From: "$.flag", Type: "bool"},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := codec.Decode([]byte(`{"id":7,"status":1,"models":"a,b","flag":true}`))
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Int64("id") != 7 {
		t.Fatalf("id: %v", decoded.Values["id"])
	}
	encoded, err := codec.Encode(decoded.Values)
	if err != nil {
		t.Fatal(err)
	}
	again, err := codec.Decode(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if again.Int64("id") != 7 || again.Str("status") != "enabled" ||
		len(again.Strs("models")) != 2 || !again.Bool("flag") {
		t.Fatalf("round trip: %v / %s", again.Values, encoded)
	}
}

func TestCodecEncodeNestedPaths(t *testing.T) {
	codec, err := NewCodec("row", map[string]FieldSpec{
		"multiKey": {From: "$.channel_info.is_multi_key", Type: "bool"},
		"status":   {From: "$.status", Enum: map[string]string{"1": "enabled", "2": "disabled"}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	out, err := codec.Encode(map[string]any{"multiKey": true, "status": "disabled"})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	ci, _ := got["channel_info"].(map[string]any)
	if ci == nil || ci["is_multi_key"] != true {
		t.Fatalf("nested path: %s", out)
	}
	if v, ok := got["status"].(float64); !ok || v != 2 {
		t.Fatalf("enum encode: %s", out)
	}
}

func TestPathGetIndex(t *testing.T) {
	var root any
	if err := json.Unmarshal([]byte(`{"a":[{"b":3}]}`), &root); err != nil {
		t.Fatal(err)
	}
	v, ok := pathGet(root, "$.a[0].b")
	if !ok {
		t.Fatal("path miss")
	}
	if rowInt64(v) != 3 {
		t.Fatalf("got %v", v)
	}
}

// Scale 后必须是 int64：小数美元 ×1000000 变微美元，Row.Int64 只认 int64，
// 浮点残留会被读成 0（sub2api total_cost 费用归零的根因）。
// 三条取值路径（上游值 / 缺省走 Default / const）都必须过 scale。
func TestCodecDecodeFloatScaleToInt64(t *testing.T) {
	codec, err := NewCodec("logRow", map[string]FieldSpec{
		"quota":      {From: "$.total_cost", Type: "float", Scale: 1000000},
		"quotaInt":   {From: "$.quota_int", Type: "int64", Scale: 1000000},
		"quotaPure":  {From: "$.quota_pure", Type: "float", Scale: 1000000},
		"quotaDflt":  {From: "$.quota_missing", Type: "float", Scale: 1000000, Default: 0.5},
		"quotaConst": {Const: 0.025, Scale: 1000000},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	row, err := codec.Decode([]byte(`{"total_cost":0.045,"quota_int":100,"quota_pure":0.5}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := row.Int64("quota"); got != 45000 {
		t.Fatalf("quota（float 小数美元）: got %d want 45000", got)
	}
	if got := row.Int64("quotaInt"); got != 100000000 {
		t.Fatalf("quotaInt（int64 美元）: got %d want 100000000", got)
	}
	if got := row.Int64("quotaPure"); got != 500000 {
		t.Fatalf("quotaPure（float 半美元）: got %d want 500000", got)
	}
	if got := row.Int64("quotaDflt"); got != 500000 {
		t.Fatalf("quotaDflt（Default 缺省路径也要过 scale）: got %d want 500000", got)
	}
	if got := row.Int64("quotaConst"); got != 25000 {
		t.Fatalf("quotaConst（const 路径也要过 scale）: got %d want 25000", got)
	}
}
