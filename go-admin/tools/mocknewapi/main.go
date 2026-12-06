// mocknewapi is a local fake new-api site for data demos and pipeline tests:
// `go run ./tools/mocknewapi serve` starts a management API that answers every
// call the nasub sync worker makes (probe/list/search/by-id/log tail/log-stat/
// create/update/status/delete), with a spend simulator that grows channels'
// used_quota over time — the numbers the 批次渠道明细 columns show arrive via
// the real sync pipeline (CacheStates/WriteSnapshots), not by hand-inserted
// rows. `go run ./tools/mocknewapi seed` registers the site as a pool and
// seeds one 批次 (supply) with three channels placed on it — the local rows
// start with empty snapshots, so the page stays at zero until the worker
// pulls the figures from this mock. See seed.go for the seed's shape.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// mock defaults: the seeder writes the same token/pool id, so both sides line
// up without configuration.
const (
	defaultAddr  = "127.0.0.1:9911"
	defaultToken = "mock-token"
	defaultQPU   = 500000 // new-api's default quota per unit ($1 = 500000)
	seedPoolID   = 901
	seedPrefix   = "MOCK-"
	seedCount    = 3
	seedFirstID  = 101 // the mock's channel ids for the seeded placements
	// seedLostFirstID 是离线渠道演示投放的站点 id 段起点（201 起，与常规
	// 演示的 101–103 错开）：演示站点并不真正持有这些 id——离线批次的
	// 数据全部落在本地快照列，站点同步对这些行的点读会 404 并留 last_error，
	// 不影响失联渠道页的纯读演示。
	seedLostFirstID = 201
)

// mockCh is one channel the site knows: the wire shape plus what the site
// keeps server-side (the key never leaves, like a real new-api).
type mockCh struct {
	newapiChannel
	key string
}

// newapiChannel mirrors newapi.Channel's JSON (the client parses by tag), so
// the mock answers with exactly the field names the worker reads.
type newapiChannel struct {
	ID          int    `json:"id"`
	Type        int    `json:"type"`
	Name        string `json:"name"`
	Status      int    `json:"status"`
	Group       string `json:"group"`
	Models      string `json:"models"`
	Priority    *int64 `json:"priority"`
	Weight      *int64 `json:"weight"`
	UsedQuota   int64  `json:"used_quota"`
	Remark      string `json:"remark"`
	CreatedTime int64  `json:"created_time"`
	BaseURL     *string `json:"base_url"`
	OtherInfo   string `json:"other_info"`
}

type mockSite struct {
	mu       sync.Mutex
	token    string
	qpu      float64
	channels map[int]*mockCh
	nextID   int
	logs     []logEntry // consume-log entries the tail endpoint answers
	spend    int64      // quota added per channel per tick (0 disables)
}

type logEntry struct {
	Channel   int   `json:"channel"`
	CreatedAt int64 `json:"created_at"`
}

type envelope struct {
	Success bool        `json:"success"`
	Message string      `json:"message"`
	Data    any         `json:"data"`
	Time    float64     `json:"time"`
}

func ok(data any) envelope      { return envelope{Success: true, Message: "", Data: data, Time: float64(time.Now().Unix())} }
func fail(msg string) envelope  { return envelope{Success: false, Message: msg} }

func main() {
	// 子命令在前：把 "seed"/"serve" 从 os.Args 摘掉，flag.Parse 才能见到
	// 它后面的旗标（flag.Parse 遇到第一个非旗标参数即停）。
	sub := ""
	if len(os.Args) > 1 && (os.Args[1] == "seed" || os.Args[1] == "serve") {
		sub = os.Args[1]
		os.Args = append([]string{os.Args[0]}, os.Args[2:]...)
	}
	if sub == "seed" {
		seed()
		return
	}
	var (
		addr  = flag.String("addr", defaultAddr, "listen address")
		token = flag.String("token", defaultToken, "PAT the nasub pool must carry")
		step  = flag.Int64("spend-step", 1200, "quota added per enabled channel per tick (0 = static)")
		tick  = flag.Duration("spend-tick", time.Minute, "spend simulator interval")
		qpu   = flag.Float64("quota-per-unit", defaultQPU, "quota_per_unit reported by /api/status")
	)
	flag.Parse()
	s := &mockSite{token: *token, qpu: *qpu, channels: map[int]*mockCh{}, nextID: seedFirstID + seedCount}
	s.seedDefaults()
	if *step > 0 {
		go s.spendLoop(*step, *tick)
	}
	mux := http.NewServeMux()
	s.routes(mux)
	log.Printf("mock new-api on http://%s (token %q, quota_per_unit %.0f, spend %d/tick)", *addr, *token, *qpu, *step)
	log.Fatal(http.ListenAndServe(*addr, mux))
}

// seedDefaults plants the three channels the seeder's placements point at:
// ids 101..103 with matching remarks (the system's recovery key) and a
// starting used_quota each — the local rows begin empty, the sync brings
// these over.
func (s *mockSite) seedDefaults() {
	now := time.Now().Unix()
	starts := []int64{250000, 400000, 60000} // $0.50 / $0.80 / $0.12 at 500000 qpu
	for i := 0; i < seedCount; i++ {
		id := seedFirstID + i
		s.channels[id] = &mockCh{newapiChannel: newapiChannel{
			ID: id, Type: 1, Name: fmt.Sprintf("mock-ch-%d", i+1), Status: 1,
			Group: "default", Models: "gpt-4o,gpt-4o-mini",
			UsedQuota: starts[i], Remark: fmt.Sprintf("portal:u1:mock%03d", i+1),
			CreatedTime: now - 3600,
		}, key: "sk-mock"}
	}
}

// spendLoop grows every enabled channel's usage and logs the spend, so the
// worker's log tail sees activity and the page's 已用 column moves live.
func (s *mockSite) spendLoop(step int64, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for range t.C {
		s.mu.Lock()
		now := time.Now().Unix()
		for id, c := range s.channels {
			if c.Status == 1 {
				c.UsedQuota += step
				s.logs = append(s.logs, logEntry{Channel: id, CreatedAt: now})
			}
		}
		s.mu.Unlock()
	}
}

func (s *mockSite) routes(mux *http.ServeMux) {
	mux.HandleFunc("/api/", s.guard(s.api))
	mux.HandleFunc("/__mock/state", s.stateDump)
	mux.HandleFunc("/__mock/usage", s.setUsage)
}

// guard is the PAT check: everything under /api/ must carry the token the
// pool was registered with (the client always sends Authorization).
func (s *mockSite) guard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+s.token {
			writeJSON(w, http.StatusUnauthorized, fail("无效的令牌"))
			return
		}
		next(w, r)
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *mockSite) stateDump(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*newapiChannel, 0, len(s.channels))
	for _, c := range s.channels {
		out = append(out, &c.newapiChannel)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	writeJSON(w, http.StatusOK, out)
}

// setUsage pins one channel's used_quota by hand: POST {"id":101,"quota":999999}.
func (s *mockSite) setUsage(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID    int   `json:"id"`
		Quota int64 `json:"quota"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.ID <= 0 {
		writeJSON(w, http.StatusBadRequest, fail("body: {id, quota}"))
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c, has := s.channels[in.ID]
	if !has {
		writeJSON(w, http.StatusNotFound, fail("no such channel"))
		return
	}
	c.UsedQuota = in.Quota
	writeJSON(w, http.StatusOK, ok(&c.newapiChannel))
}

// api dispatches the management endpoints the nasub client calls.
func (s *mockSite) api(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimSuffix(r.URL.Path, "/")
	q := r.URL.Query()
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case path == "/api/status":
		writeJSON(w, http.StatusOK, ok(map[string]any{"quota_per_unit": s.qpu, "version": "v1.0.0-mock"}))
	case path == "/api/group/":
		writeJSON(w, http.StatusOK, ok([]string{"default"}))
	case path == "/api/channel" && r.Method == http.MethodGet,
		path == "/api/channel/search" && r.Method == http.MethodGet:
		s.listChannels(w, q) // same shape; /search just allows a bigger page_size
	case path == "/api/channel" && r.Method == http.MethodPost:
		s.createChannel(w, r)
	case path == "/api/channel" && r.Method == http.MethodPut:
		s.updateChannel(w, r)
	case path == "/api/channel/status/batch" && r.Method == http.MethodPost:
		s.batchStatus(w, r)
	case strings.HasPrefix(path, "/api/channel/") && strings.HasSuffix(path, "/status") && r.Method == http.MethodPost:
		seg := strings.TrimSuffix(strings.TrimPrefix(path, "/api/channel/"), "/status")
		id, _ := strconv.Atoi(seg)
		var in struct {
			Status int `json:"status"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		c, has := s.channels[id]
		if !has {
			writeJSON(w, http.StatusOK, fail("record not found"))
			return
		}
		changed := c.Status != in.Status
		c.Status = in.Status
		writeJSON(w, http.StatusOK, ok(changed))
	case strings.HasPrefix(path, "/api/channel/test/"):
		id, _ := strconv.Atoi(path[len("/api/channel/test/"):])
		if _, has := s.channels[id]; !has {
			writeJSON(w, http.StatusOK, fail("record not found"))
			return
		}
		writeJSON(w, http.StatusOK, ok(map[string]any{"time": 0.12, "message": "mock ok", "rcode": 200}))
	case path == "/api/log/stat" && r.Method == http.MethodGet:
		chID, _ := strconv.Atoi(q.Get("channel"))
		quota := int64(0)
		if c, has := s.channels[chID]; has {
			quota = c.UsedQuota
		}
		writeJSON(w, http.StatusOK, ok(map[string]any{"quota": quota, "rpm": 0, "tpm": 0}))
	case path == "/api/log" && r.Method == http.MethodGet:
		s.logTail(w, q)
	default:
		if id, err := strconv.Atoi(path[strings.LastIndex(path, "/")+1:]); err == nil && strings.HasPrefix(path, "/api/channel") {
			s.channelByID(w, id)
			return
		}
		writeJSON(w, http.StatusNotFound, fail("unknown mock endpoint: "+path))
	}
}

// listChannels answers the paged list: status 1 = enabled, 0 = disabled
// (manual and auto together), absent = all. The probe reads total and
// type_counts off the same envelope; the rotation pages items. ids descend,
// like new-api's id_sort default.
func (s *mockSite) listChannels(w http.ResponseWriter, q url.Values) {
	status := q.Get("status")
	page, _ := strconv.Atoi(q.Get("p"))
	size, _ := strconv.Atoi(q.Get("page_size"))
	if size <= 0 {
		size = 10
	}
	if page <= 0 {
		page = 1
	}
	ids := make([]int, 0, len(s.channels))
	for id, c := range s.channels {
		switch status {
		case "1":
			if c.Status != 1 {
				continue
			}
		case "0":
			if c.Status == 1 {
				continue
			}
		}
		ids = append(ids, id)
	}
	sort.Sort(sort.Reverse(sort.IntSlice(ids)))
	typeCounts := map[string]int{}
	for _, c := range s.channels {
		if status == "" || (status == "1" && c.Status == 1) || (status == "0" && c.Status != 1) {
			typeCounts[strconv.Itoa(c.Type)]++
		}
	}
	lo := (page - 1) * size
	items := make([]*newapiChannel, 0, size)
	for i := lo; i < len(ids) && i < lo+size; i++ {
		items = append(items, &s.channels[ids[i]].newapiChannel)
	}
	writeJSON(w, http.StatusOK, ok(map[string]any{
		"items": items, "total": len(ids), "type_counts": typeCounts}))
}

// createChannel stores the pushed channel and answers its id (mode=batch
// would mint one channel per key line; the demo seeds single-mode).
func (s *mockSite) createChannel(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Mode    string `json:"mode"`
		Channel struct {
			Type   int    `json:"type"`
			Key    string `json:"key"`
			Name   string `json:"name"`
			Models string `json:"models"`
			Group  string `json:"group"`
			Remark string `json:"remark"`
		} `json:"channel"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSON(w, http.StatusOK, fail("bad body: "+err.Error()))
		return
	}
	id := s.nextID
	s.nextID++
	s.channels[id] = &mockCh{newapiChannel: newapiChannel{
		ID: id, Type: in.Channel.Type, Name: in.Channel.Name, Status: 1,
		Group: cmpOr(in.Channel.Group, "default"), Models: in.Channel.Models,
		Remark: in.Channel.Remark, CreatedTime: time.Now().Unix(),
	}, key: in.Channel.Key}
	writeJSON(w, http.StatusOK, ok(map[string]any{"ids": []int{id}}))
}

// updateChannel is new-api's patch: fields present keep their values.
func (s *mockSite) updateChannel(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID     int    `json:"id"`
		Name   string `json:"name"`
		Models string `json:"models"`
		Status *int   `json:"status"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSON(w, http.StatusOK, fail("bad body: "+err.Error()))
		return
	}
	c, has := s.channels[in.ID]
	if !has {
		writeJSON(w, http.StatusOK, fail("record not found"))
		return
	}
	if in.Name != "" {
		c.Name = in.Name
	}
	if in.Models != "" {
		c.Models = in.Models
	}
	if in.Status != nil {
		c.Status = *in.Status
	}
	writeJSON(w, http.StatusOK, ok(true))
}

// batchStatus answers how many actually moved.
func (s *mockSite) batchStatus(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IDs    []int `json:"ids"`
		Status int   `json:"status"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSON(w, http.StatusOK, fail("bad body: "+err.Error()))
		return
	}
	changed := 0
	for _, id := range in.IDs {
		if c, has := s.channels[id]; has && c.Status != in.Status {
			c.Status = in.Status
			changed++
		}
	}
	writeJSON(w, http.StatusOK, ok(map[string]any{"changed": changed, "count": len(in.IDs)}))
}

// channelByID answers one channel, or new-api's not-found shape for a gone id.
func (s *mockSite) channelByID(w http.ResponseWriter, id int) {
	c, has := s.channels[id]
	if !has {
		writeJSON(w, http.StatusOK, fail("record not found"))
		return
	}
	writeJSON(w, http.StatusOK, ok(&c.newapiChannel))
}

// logTail answers the consume-log window the targeted refresh reads: only
// entries the spend simulator wrote (type 2).
func (s *mockSite) logTail(w http.ResponseWriter, q url.Values) {
	start, _ := strconv.ParseInt(q.Get("start_timestamp"), 10, 64)
	end, _ := strconv.ParseInt(q.Get("end_timestamp"), 10, 64)
	items := make([]logEntry, 0, len(s.logs))
	for _, e := range s.logs {
		if e.CreatedAt >= start && e.CreatedAt <= end {
			items = append(items, e)
		}
	}
	writeJSON(w, http.StatusOK, ok(map[string]any{"items": items, "total": len(items)}))
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
