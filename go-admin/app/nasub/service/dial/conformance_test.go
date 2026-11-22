package dial

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go-admin/app/nasub/service/newapi"
)

// The conformance suite: the generic driver with the new-api preset runs
// against the same fake pool the proven newapi.Client runs against, and the
// two must answer the same things (design doc §9). This is what makes
// "descriptor instead of client.go" safe.

const (
	// NDJSON rows must each be one physical line, so the fixtures stay flat.
	fixChannel = `{"id":55,"type":14,"name":"ch-55","status":1,"group":"default","models":"GLM-5.3,GLM-4","priority":99,"weight":3,"used_quota":25000000,"balance":1.5,"created_time":1795114584,"test_time":1795114600,"response_time":930,"base_url":"https://bigmodel.fun","test_model":"GLM-5.3","auto_ban":1,"channel_info":{"is_multi_key":false},"other_info":"{}"}`
	fixLog1    = `{"id":1,"created_at":1795114584,"type":2,"channel":55,"channel_name":"ch-55","model_name":"GLM-5.3","quota":500000,"prompt_tokens":10,"completion_tokens":20,"use_time":3,"is_stream":false,"content":"hello","username":"admin","token_name":"tk","ip":"1.2.3.4","group":"default","request_id":"r1"}`
	fixLog2    = `{"id":2,"created_at":1795114585,"type":2,"channel":55,"channel_name":"ch-55","model_name":"GLM-5.3","quota":250000,"prompt_tokens":5,"completion_tokens":9,"use_time":2,"is_stream":true,"content":"","username":"admin","token_name":"tk","ip":"1.2.3.4","group":"default","request_id":"r2"}`
)

func newFakePool(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	env := func(w http.ResponseWriter, data string) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"success":true,"message":"","data":` + data + `,"time":1.5}`))
	}
	mux.HandleFunc("GET /api/status", func(w http.ResponseWriter, r *http.Request) {
		env(w, `{"quota_per_unit":500000}`)
	})
	mux.HandleFunc("GET /api/group/", func(w http.ResponseWriter, r *http.Request) {
		env(w, `["vip","default"]`)
	})
	mux.HandleFunc("GET /api/channel/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page_size") == "1" {
			env(w, `{"items":[],"total":0}`)
			return
		}
		env(w, `{"items":[`+fixChannel+`],"total":1}`)
	})
	mux.HandleFunc("GET /api/channel/55", func(w http.ResponseWriter, r *http.Request) {
		env(w, fixChannel)
	})
	mux.HandleFunc("POST /api/channel/", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		if body["mode"] != "single" || body["channel"] == nil {
			w.Write([]byte(`{"success":false,"message":"bad create"}`))
			return
		}
		env(w, `{"ids":[56]}`)
	})
	mux.HandleFunc("PUT /api/channel/", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if json.NewDecoder(r.Body).Decode(&body); body["id"] == nil {
			w.Write([]byte(`{"success":false,"message":"no id"}`))
			return
		}
		env(w, `null`)
	})
	mux.HandleFunc("DELETE /api/channel/55", func(w http.ResponseWriter, r *http.Request) {
		env(w, `null`)
	})
	mux.HandleFunc("POST /api/channel/55/status", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		if body["status"] == nil {
			w.Write([]byte(`{"success":false,"message":"no status"}`))
			return
		}
		env(w, `true`)
	})
	mux.HandleFunc("GET /api/channel/test/55", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("model") == "boom" {
			w.Write([]byte(`{"success":false,"message":"upstream error","time":0.4}`))
			return
		}
		w.Write([]byte(`{"success":true,"message":"","time":1.859}`))
	})
	mux.HandleFunc("GET /api/log/export", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(fixLog1 + "\n" + fixLog2 + "\n" + `{"success":true,"data":{"count":2}}` + "\n"))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// dialChannelOf folds a new-api channel row into the canonical shape, the way
// the business would once models migrate — the equivalence yardstick.
func dialChannelOf(t *testing.T, raw string) Channel {
	t.Helper()
	codec, err := NewCodec("cmp", map[string]FieldSpec{
		"id": {From: "$.id", Type: "int"}, "type": {From: "$.type", Type: "int"}, "name": {From: "$.name"},
		"status":     {From: "$.status", Enum: map[string]string{"1": "enabled", "2": "disabled", "3": "auto"}},
		"group":      {From: "$.group"},
		"models":     {From: "$.models", Split: ","},
		"priority":   {From: "$.priority", Type: "int64"},
		"weight":     {From: "$.weight", Type: "int"},
		"usedQuota":  {From: "$.used_quota", Type: "int64"},
		"balance":    {From: "$.balance", Type: "float"},
		"createdAt":  {From: "$.created_time", Type: "unixsec"},
		"testTime":   {From: "$.test_time", Type: "unixsec"},
		"responseTime": {From: "$.response_time", Type: "unixsec"},
		"baseURL":    {From: "$.base_url", Type: "string", EmptyAsNull: true},
		"testModel":  {From: "$.test_model", Type: "string", EmptyAsNull: true},
		"autoBan":    {From: "$.auto_ban", Type: "bool-ptr"},
		"multiKey":   {From: "$.channel_info.is_multi_key", Type: "bool", Default: false},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	row, err := codec.Decode(json.RawMessage(strings.Join(strings.Fields(raw), " ")))
	if err != nil {
		t.Fatal(err)
	}
	ch := channelOf(row)
	ch.Extra = nil
	return ch
}

func compareChannels(t *testing.T, want, got Channel) {
	t.Helper()
	checks := []struct {
		name string
		ok   bool
	}{{"ID", want.ID == got.ID}, {"Type", want.Type == got.Type}, {"Name", want.Name == got.Name},
		{"Status", want.Status == got.Status}, {"Group", want.Group == got.Group},
		{"Priority", want.Priority == got.Priority}, {"Weight", want.Weight == got.Weight},
		{"UsedQuota", want.UsedQuota == got.UsedQuota}, {"Balance", want.Balance == got.Balance},
		{"CreatedAt", want.CreatedAt == got.CreatedAt}, {"TestTime", want.TestTime == got.TestTime},
		{"ResponseTime", want.ResponseTime == got.ResponseTime},
		{"AutoBan", (want.AutoBan == nil) == (got.AutoBan == nil)},
		{"BaseURL", (want.BaseURL == nil) == (got.BaseURL == nil)},
		{"TestModel", (want.TestModel == nil) == (got.TestModel == nil)},
		{"Models", len(want.Models) == len(got.Models)}, {"MultiKey", want.MultiKey.Mode == got.MultiKey.Mode}}
	for _, c := range checks {
		if !c.ok {
			t.Fatalf("channel mismatch at %s:\n want %+v\n got  %+v", c.name, want, got)
		}
	}
	for i := range want.Models {
		if want.Models[i] != got.Models[i] {
			t.Fatalf("models: %v vs %v", want.Models, got.Models)
		}
	}
}

// TestConformance runs the generic driver and the proven newapi.Client over
// the same fake pool and requires the same answers.
func TestConformance(t *testing.T) {
	srv := newFakePool(t)
	desc, err := NewAPIDescriptor()
	if err != nil {
		t.Fatal(err)
	}
	drv, err := NewDriver(srv.URL, "nap_test", desc, Options{})
	if err != nil {
		t.Fatal(err)
	}
	client := newapi.NewClient(srv.URL, "nap_test")
	ctx := context.Background()

	t.Run("groups", func(t *testing.T) {
		fromClient, err := client.Groups(ctx)
		if err != nil {
			t.Fatal(err)
		}
		fromDial, err := drv.Groups(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(fromClient) != len(fromDial) {
			t.Fatalf("groups: %v vs %v", fromClient, fromDial)
		}
		for i := range fromClient {
			if fromClient[i] != fromDial[i].Name {
				t.Fatalf("groups: %v vs %v", fromClient, fromDial)
			}
		}
	})

	t.Run("unit", func(t *testing.T) {
		u, err := drv.Unit(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if u.QuotaPerUnit != 500000 {
			t.Fatalf("unit: %v", u)
		}
	})

	t.Run("channels", func(t *testing.T) {
		want := dialChannelOf(t, fixChannel)
		listed, total, err := client.RecentChannels(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		gotList, gotTotal, err := drv.ListChannels(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		if gotTotal != total || len(gotList) != len(listed) {
			t.Fatalf("list: total %d/%d len %d/%d", gotTotal, total, len(gotList), len(listed))
		}
		compareChannels(t, dialChannelOf(t, string(mustJSON(t, listed[0].Channel))), gotList[0])
		got, err := drv.GetChannel(ctx, 55)
		if err != nil {
			t.Fatal(err)
		}
		compareChannels(t, want, got)
	})

	t.Run("create", func(t *testing.T) {
		in := CreateInput{Mode: ModeSingle, Channel: Channel{
			Type: 14, Name: "ch-56", Group: "default", Models: []string{"GLM-5.3"},
			Priority: 99, Weight: 0, Status: StatusEnabled, BaseURL: strPtr("https://bigmodel.fun"),
			MultiKey: KeyMaterial{Mode: ModeSingle, Keys: []string{"sk-secret"}},
		}}
		ids, err := drv.Create(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		if len(ids) != 1 || ids[0] != 56 {
			t.Fatalf("create ids: %v", ids)
		}
		// the proven client must read the same result out of the same call shape
		fromClient, err := client.CreateChannel(ctx, newapi.CreateRequest{
			Mode: "single",
			Channel: newapi.ChannelInput{
				Type: 14, Name: "ch-56", Key: "sk-secret", Group: "default",
				Models: "GLM-5.3", Priority: 99, Status: 1, BaseURL: "https://bigmodel.fun",
			}})
		if err != nil {
			t.Fatal(err)
		}
		if len(fromClient) != 1 || fromClient[0] != 56 {
			t.Fatalf("client create ids: %v", fromClient)
		}
	})

	t.Run("update", func(t *testing.T) {
		if err := drv.Update(ctx, 55, "ch-55b", []string{"GLM-5.3"}, "GLM-5.3"); err != nil {
			t.Fatal(err)
		}
		if err := client.UpdateChannel(ctx, 55, "ch-55b", "GLM-5.3", "GLM-5.3"); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("setStatus", func(t *testing.T) {
		changed, err := drv.SetStatus(ctx, 55, StatusEnabled)
		if err != nil {
			t.Fatal(err)
		}
		if !changed {
			t.Fatal("setStatus: changed should be true")
		}
		clientChanged, err := client.SetStatus(ctx, 55, 1)
		if err != nil {
			t.Fatal(err)
		}
		if clientChanged != changed {
			t.Fatalf("setStatus: client %v vs dial %v", clientChanged, changed)
		}
	})

	t.Run("test", func(t *testing.T) {
		res, err := drv.TestChannel(ctx, 55, TestParams{Model: "GLM-5.3"})
		if err != nil {
			t.Fatal(err)
		}
		ok, msg, secs, err := client.TestChannel(ctx, 55, newapi.TestOptions{Model: "GLM-5.3"})
		if err != nil {
			t.Fatal(err)
		}
		if res.OK != ok || res.Message != msg || res.Seconds != secs {
			t.Fatalf("test: %+v vs ok=%v msg=%q secs=%v", res, ok, msg, secs)
		}
		failed, err := drv.TestChannel(ctx, 55, TestParams{Model: "boom"})
		if err != nil {
			t.Fatal(err)
		}
		if failed.OK || failed.Message != "upstream error" {
			t.Fatalf("failed test is a result: %+v", failed)
		}
	})

	t.Run("logExport", func(t *testing.T) {
		var fromDial []Log
		count, _, err := drv.ExportLogs(ctx, 0, time.Now().Unix(), func(l Log) error {
			fromDial = append(fromDial, l)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if count != 2 || len(fromDial) != 2 {
			t.Fatalf("log count: %d", count)
		}
		if fromDial[0].ID != 1 || fromDial[0].ChannelID != 55 || fromDial[0].Quota != 500000 ||
			fromDial[0].ChannelName != "ch-55" || fromDial[1].IsStream != true {
			t.Fatalf("logs: %+v", fromDial)
		}
		var fromClient []newapi.Log
		_, _, err = client.ExportLogs(ctx, 0, time.Now().Unix(), func(l newapi.Log) error {
			fromClient = append(fromClient, l)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(fromClient) != len(fromDial) {
			t.Fatalf("client logs: %d vs dial %d", len(fromClient), len(fromDial))
		}
		for i := range fromClient {
			if fromClient[i].ID != fromDial[i].ID || fromClient[i].Quota != fromDial[i].Quota ||
				fromClient[i].ChannelID != fromDial[i].ChannelID {
				t.Fatalf("log %d: %+v vs %+v", i, fromClient[i], fromDial[i])
			}
		}
	})

	t.Run("noChannel", func(t *testing.T) {
		if _, err := drv.GetChannel(ctx, 999); err == nil {
			t.Fatal("a missing channel must be an error")
		}
	})

	t.Run("delete", func(t *testing.T) {
		if err := drv.DeleteChannel(ctx, 55); err != nil {
			t.Fatal(err)
		}
		if err := client.DeleteChannel(ctx, 55); err != nil {
			t.Fatal(err)
		}
	})
}

func strPtr(s string) *string { return &s }
