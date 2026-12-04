package channels

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/audit"
	"go-admin/app/nasub/service/newapi"
)

// 直接测官方（不经 New API）：本服务按渠道类型自己构造对上游官方的原始
// 请求（请求形状参考 new-api 各 adaptor 的测试实现），经这条渠道的出口
// 代理（渠道 setting 的中继代理 > 模板出口代理），用站点上的原始密钥逐一
// 请求官方，验证密钥本身是否有效。密钥不落库：从站点管理 API 现读现用
// （方案 B 不变）。没有可用代理时不发送，结果显示「暂时无法检测」——
// 直连会把本系统出口暴露给官方，且与渠道实际链路不一致。
//
// 类型支持（buildDirectRequest）：OpenAI/OpenRouter（OpenAI 兼容）、Azure、
// Anthropic、Gemini。AWS（SigV4）与 Vertex（服务账号换 token）暂不支持，
// 明确回「请用经 New API 测试」而不是给一个假结果。

// directTestTimeout bounds one official request (small max_tokens, streaming
// off): a healthy relay answers in seconds; a dead one eats the timeout.
const directTestTimeout = 30 * time.Second

// errDirectUnsupported marks the channel types this local tester cannot
// shape a request for yet.
var errDirectUnsupported = errors.New("该类型暂不支持直接测官方，请用「经 New API（真实链路）」测试")

// DirectKeyResult is one key's outcome of a direct-official test on one
// model: multi-key (聚合) channels get one row per key, single-key channels
// exactly one.
type DirectKeyResult struct {
	KeyIndex int     `json:"key_index"`
	Model    string  `json:"model"`
	OK       bool    `json:"ok"`
	Secs     float64 `json:"secs"`
	Msg      string  `json:"msg,omitempty"`
}

// directTesters are the channel types the local tester can shape a request
// for; anything else answers errDirectUnsupported.
func directSupported(ctype int) bool {
	switch ctype {
	case 1, 3, 14, 20, 24: // OpenAI, Azure, Anthropic, OpenRouter, Gemini
		return true
	}
	return false
}

// directDefaultBase is the official origin per type (new-api's defaults);
// a channel with its own base_url (中转口) always wins.
func directDefaultBase(ctype int) string {
	switch ctype {
	case 1:
		return "https://api.openai.com"
	case 14:
		return "https://api.anthropic.com"
	case 20:
		return "https://openrouter.ai/api"
	case 24:
		return "https://generativelanguage.googleapis.com"
	}
	return "" // Azure 只能随渠道的资源地址
}

// directReq is one shaped official request: endpoint, key-carrying headers
// (or key-in-URL for Gemini) and the minimal JSON body.
type directReq struct {
	url     string
	headers map[string]string
	body    any
}

// buildDirectRequest shapes the official test request per channel type —
// the local counterpart of new-api's adaptor tests: minimal chat/generate
// payloads, max_tokens capped, streaming off.
func buildDirectRequest(ctype int, chIn newapi.ChannelInput, model, content, key string) (*directReq, error) {
	base := strings.TrimRight(strings.TrimSpace(chIn.BaseURL), "/")
	if base == "" {
		base = directDefaultBase(ctype)
	}
	if base == "" {
		return nil, errors.New("渠道没有上游地址")
	}
	switch ctype {
	case 1, 20: // OpenAI 兼容（OpenAI / OpenRouter）
		return &directReq{url: base + "/v1/chat/completions",
			headers: map[string]string{"Authorization": "Bearer " + key},
			body: map[string]any{"model": model, "max_tokens": 16, "stream": false,
				"messages": []map[string]string{{"role": "user", "content": content}}}}, nil
	case 3: // Azure：资源地址随渠道（deployment 名默认取模型名，与 new-api 同口径）
		apiVer := strings.TrimSpace(chIn.Other)
		if apiVer == "" {
			apiVer = "2024-02-01"
		}
		return &directReq{url: fmt.Sprintf("%s/openai/deployments/%s/chat/completions?api-version=%s",
			base, url.PathEscape(model), url.QueryEscape(apiVer)),
			headers: map[string]string{"api-key": key},
			body: map[string]any{"max_tokens": 16, "stream": false,
				"messages": []map[string]string{{"role": "user", "content": content}}}}, nil
	case 14: // Anthropic Messages
		return &directReq{url: base + "/v1/messages",
			headers: map[string]string{"x-api-key": key, "anthropic-version": "2023-06-01"},
			body: map[string]any{"model": model, "max_tokens": 16,
				"messages": []map[string]string{{"role": "user", "content": content}}}}, nil
	case 24: // Gemini generateContent（密钥在 query 上）
		return &directReq{url: fmt.Sprintf("%s/v1beta/models/%s:generateContent?key=%s",
			base, url.PathEscape(model), url.QueryEscape(key)),
			body: map[string]any{"contents": []map[string]any{
				{"parts": []map[string]string{{"text": content}}}}}}, nil
	}
	return nil, errDirectUnsupported
}

// sendDirect fires one shaped request and reads the answer: a key is valid
// only when the official side answered 2xx with real content in it (an
// auth-failure shape is a result, not an error — the caller shows the msg).
func sendDirect(ctx context.Context, client *http.Client, dr *directReq) (float64, error) {
	raw, err := json.Marshal(dr.body)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, dr.url, bytes.NewReader(raw))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range dr.headers {
		req.Header.Set(k, v)
	}
	started := time.Now()
	resp, err := client.Do(req)
	secs := time.Since(started).Seconds()
	if err != nil {
		return secs, err
	}
	defer resp.Body.Close()
	var body bytes.Buffer
	_, _ = body.ReadFrom(io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode/100 != 2 {
		text := strings.ReplaceAll(strings.TrimSpace(body.String()), "\n", " ")
		if len(text) > 200 {
			text = text[:200]
		}
		return secs, fmt.Errorf("HTTP %d：%s", resp.StatusCode, text)
	}
	var probe struct {
		Choices    []json.RawMessage `json:"choices"`    // OpenAI 兼容
		Content    []json.RawMessage `json:"content"`    // Anthropic
		Candidates []json.RawMessage `json:"candidates"` // Gemini
	}
	if err := json.Unmarshal(body.Bytes(), &probe); err != nil {
		return secs, fmt.Errorf("响应不是 JSON：%s", firstLine(body.String()))
	}
	has := len(probe.Choices) > 0 || len(probe.Content) > 0 || len(probe.Candidates) > 0
	if !has {
		return secs, fmt.Errorf("响应缺少内容：%s", firstLine(body.String()))
	}
	return secs, nil
}

func firstLine(s string) string {
	line := strings.TrimSpace(strings.SplitN(strings.TrimSpace(s), "\n", 2)[0])
	if len(line) > 200 {
		line = line[:200]
	}
	return line
}

// directProxyOf resolves the channel's egress for official calls: the relay
// proxy frozen in its setting (supplier-filled or pool-assigned) first, the
// template's sealed egress second. Empty = 没有可用代理.
func directProxyOf(sp Spec) string {
	var st struct {
		Proxy string `json:"proxy"`
	}
	if sp.Extra.Setting != "" {
		_ = json.Unmarshal([]byte(sp.Extra.Setting), &st)
	}
	if strings.TrimSpace(st.Proxy) != "" {
		return strings.TrimSpace(st.Proxy)
	}
	if len(sp.ProxySealed) > 0 && runtime.Box() != nil {
		if plain, err := runtime.Box().ChannelKey.Open(ProxyField, sp.ProxySealed); err == nil {
			return strings.TrimSpace(string(plain))
		}
	}
	return ""
}

// directContent picks the friendly probe text when the caller left it empty
// (tokenrio 同款口径：hi! / 你好~ / ping 随机)。
func directContent(raw string) string {
	if s := strings.TrimSpace(raw); s != "" {
		return s
	}
	return []string{"hi!", "你好~", "ping"}[rand.Intn(3)]
}

// TestDirect runs 直接测官方 on one model: every key of the channel (read
// fresh off the pool, 方案 B) is dialed through the channel's egress against
// the official upstream, and each key reports its own outcome. Proxy-less
// channels are not sent at all — every row says 暂时无法检测.
func (s Service) TestDirect(ctx context.Context, c Caller, channelID int, model, content string, by int, byName string) ([]DirectKeyResult, error) {
	orm := runtime.Orm()
	t, err := s.operable(ctx, orm, c, channelID)
	if err != nil {
		return nil, err
	}
	l, err := lead(t, 0)
	if err != nil {
		return nil, err
	}
	sp := parseSpec(t.m.Spec)
	allowed := ModelList(sp.Models)
	if model == "" && len(allowed) > 0 {
		model = allowed[0]
	}
	if !slices.Contains(allowed, model) {
		return nil, errf(http.StatusBadRequest, "模型 %s 不在该渠道的清单里", model)
	}
	if !directSupported(sp.Type) {
		return nil, errDirectUnsupported
	}
	content = directContent(content)
	proxy := directProxyOf(sp)

	keys, err := directKeys(ctx, l)
	if err != nil {
		return nil, err
	}
	results := make([]DirectKeyResult, 0, len(keys))
	for i, key := range keys {
		r := DirectKeyResult{KeyIndex: i, Model: model}
		switch {
		case strings.TrimSpace(key) == "":
			r.Msg = "空密钥行，跳过"
		case proxy == "":
			r.Msg = "暂时无法检测（渠道没有可用的出口代理）"
		default:
			dr, berr := buildDirectRequest(sp.Type, sp.ChannelInput, model, content, key)
			if berr != nil {
				r.Msg = berr.Error()
				break
			}
			pctx, perr := newapi.WithProxy(ctx, proxy)
			if perr != nil {
				r.Msg = perr.Error()
				break
			}
			secs, derr := sendDirect(pctx, newapi.DirectClient(directTestTimeout), dr)
			r.Secs = secs
			if derr != nil {
				r.Msg = derr.Error()
			} else {
				r.OK = true
			}
		}
		results = append(results, r)
	}
	s.audit(ctx, by, byName, "channel.test_direct", t.m.ChannelID, audit.Detail{
		"pool_id": l.pool.ID, "model": model, "keys": len(keys),
		"ok": countOK(results), "proxied": proxy != ""})
	return results, nil
}

// directKeys reads the channel's key material off the pool it lives on: one
// entry per key (multi-key channels store them newline-joined). The keys
// exist only in flight — nothing here writes them anywhere.
func directKeys(ctx context.Context, l live) ([]string, error) {
	if l.p.NewAPIID == 0 {
		return nil, errf(http.StatusBadRequest, "渠道未在站点上线，无法直接测官方")
	}
	ck, ok := l.pool.API.(newapi.ChannelKeyAPI)
	if !ok {
		return nil, errf(http.StatusServiceUnavailable, "站点不支持读取渠道密钥，无法直接测官方")
	}
	raw, err := ck.ChannelKey(ctx, l.p.NewAPIID)
	if err != nil {
		return nil, UpstreamErr(err)
	}
	var keys []string
	for line := range strings.Lines(raw) {
		if line = strings.TrimSpace(line); line != "" {
			keys = append(keys, line)
		}
	}
	if len(keys) == 0 {
		return nil, errf(http.StatusServiceUnavailable, "站点未返回渠道密钥，无法直接测官方")
	}
	return keys, nil
}

func countOK(rs []DirectKeyResult) int {
	n := 0
	for _, r := range rs {
		if r.OK {
			n++
		}
	}
	return n
}
