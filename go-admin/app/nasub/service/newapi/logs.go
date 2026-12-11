// logs.go is the log-reading face of the client (自 git 历史的 newapi/logs.go
// 回植精简)：密钥请求日志的定时同步用它按增量窗口翻站点的日志清单（一趟
// 全类型，消费/错误由同步侧按行类型分Route）。/api/log/export 流式导出随
// 消费方出现再回植；/api/log/stat 聚合在 stats.go（看板用）。
package newapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// LogRow is one log of the site's admin list. ID 会在把日志放 ClickHouse 的
// 部署上缺席（0）——同步侧用负的 content 哈希顶替。ChannelID 是站点自己
// 的渠道 id（JSON 键是 "channel"）。查询结构沿用 stats.go 的 LogQuery。
type LogRow struct {
	ID               int64  `json:"id"`
	CreatedAt        int64  `json:"created_at"`
	Type             int    `json:"type"`
	Content          string `json:"content"`
	TokenName        string `json:"token_name"`
	ModelName        string `json:"model_name"`
	Quota            int64  `json:"quota"`
	PromptTokens     int64  `json:"prompt_tokens"`
	CompletionTokens int64  `json:"completion_tokens"`
	UseTime          int64  `json:"use_time"`
	IsStream         bool   `json:"is_stream"`
	ChannelID        int    `json:"channel"`
}

// new-api's log types, in its own numbering (它自己注释：勿重编号).
const (
	// LogTypeUnknown is new-api's "no type filter" (0): the window query reads
	// every type and the sync routes consume/error by the row's own Type.
	LogTypeUnknown = 0
	LogTypeConsume = 2
)

// LogPage reads one page of the admin log list over [start, end] — newest
// first, with the total count the window holds. Older deployments answer a
// bare array (no items/total envelope): the total is unknown and reads as
// -1 —— 调用方只能以「不满页」判窗尽，满页必须继续翻（裸数组的页长顶
// total 会让首满页就被判成窗口读完，100 行后的行永远丢在窗口里）。
func (c *Client) LogPage(ctx context.Context, q LogQuery) ([]LogRow, int64, error) {
	if q.Page < 1 {
		q.Page = 1
	}
	if q.PageSize <= 0 {
		q.PageSize = 100
	}
	path := fmt.Sprintf("/api/log/?p=%d&page_size=%d&type=%d&start_timestamp=%d&end_timestamp=%d",
		q.Page, q.PageSize, q.Type, q.Start, q.End)
	env, err := c.doWithin(ctx, callTimeout, http.MethodGet, path, nil)
	if err != nil {
		return nil, 0, err
	}
	var paged struct {
		Items []LogRow `json:"items"`
		Total int64    `json:"total"`
	}
	if err := json.Unmarshal(env.Data, &paged); err == nil && paged.Items != nil {
		return paged.Items, paged.Total, nil
	}
	// 裸数组形态：没有总数可谈
	var rows []LogRow
	if err := json.Unmarshal(env.Data, &rows); err != nil {
		return nil, 0, fmt.Errorf("new-api GET /api/log/: unexpected data: %w", err)
	}
	return rows, -1, nil
}

// ErrExportUnsupported indicates the upstream deployment does not expose
// /api/log/export or denies the current role access to it (403/404/405),
// signaling the sync to fall back cleanly to LogPage without error spam.
var ErrExportUnsupported = errors.New("new-api log export unsupported")

// ExportStat is what a finished export says about itself. Lines is how many
// log lines were read; Reported is the count the final envelope claims, -1
// when the envelope carried none.
type ExportStat struct {
	Lines    int
	Reported int
}

// 流式导出的内存护栏（全量审计 2026-12-11 P1）：单行与整流各有字节上限。
// 真实日志行几 KB 顶天（Content 512、模型名 128），单行超限的唯一解释是
// 上游异常或恶意——无上限地累积一行无换行的 GB 级数据会把整个进程 OOM
// （三支 worker 舰队同进程陪葬）；整流上限与信封路径的响应体上限同量
// 级，是 60s 超时之外的内存边界。包级 var 让测试可以调小演练。
var (
	exportLineMax   = 4 << 20  // 单行 NDJSON 4MB
	exportStreamMax = 32 << 20 // 一条导出流累计 32MB
)

// StreamLogs streams the site's log rows (all types — the sync routes consume
// from error by the row's own Type) in [start, end] via GET /api/log/export —
// one NDJSON line per log, a single call with no 100-row pagination. fn's
// error ends the stream and is the answer. The sync falls back to LogPage on
// ErrExportUnsupported.
func (c *Client) StreamLogs(ctx context.Context, start, end int64, fn func(LogRow) error) (ExportStat, error) {
	stat, err := c.streamOnce(ctx, start, end, fn)
	if err != nil && stat.Lines == 0 && c.loginMode && IsStatus(err, http.StatusUnauthorized) {
		// access JWT 被站点吊销在流中途：一行未交就强制重登一次再试
		c.loginMu.Lock()
		c.jwt = ""
		c.loginMu.Unlock()
		stat, err = c.streamOnce(ctx, start, end, fn)
	}
	return stat, err
}

// streamOnce performs one export and hands every log line to fn.
func (c *Client) streamOnce(ctx context.Context, start, end int64, fn func(LogRow) error) (ExportStat, error) {
	ctx, cancel := context.WithTimeout(ctx, dataTimeout)
	defer cancel()
	stat := ExportStat{Reported: -1}
	auth, err := c.authHeader(ctx)
	if err != nil {
		return stat, err
	}
	path := fmt.Sprintf("/api/log/export?start_timestamp=%d&end_timestamp=%d&type=%d", start, end, LogTypeUnknown)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return stat, err
	}
	req.Header.Set("Authorization", auth)
	resp, err := c.http.Do(req)
	if err != nil {
		return stat, fmt.Errorf("new-api GET %s: %w", path, err)
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusNotFound, http.StatusForbidden, http.StatusMethodNotAllowed:
		return stat, ErrExportUnsupported
	case http.StatusTooManyRequests:
		return stat, &RateLimitedError{Method: http.MethodGet, Path: path, Msg: "rate limited", RetryAfter: parseRetryAfter(resp)}
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		// 流不是信封：首段字节就是站点的答复（密钥已打码）
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return stat, &StatusError{Method: http.MethodGet, Path: path, Status: resp.StatusCode,
			Msg: MaskKeys(strings.TrimSpace(string(raw)))}
	}

	// NDJSON 逐行。最后一行是信封 {"success":true,"data":{"count":N}}。
	br := bufio.NewReaderSize(resp.Body, 64*1024)
	finished := false
	total := 0
	for {
		line, rerr := readExportLine(br)
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			return stat, fmt.Errorf("new-api GET %s: stream: %w", path, rerr)
		}
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		// 整流预算：单连接 60s 封顶之外的内存边界，防异常站点无限喂流
		if total += len(line); total > exportStreamMax {
			return stat, fmt.Errorf("new-api export: stream exceeded %d bytes", exportStreamMax)
		}
		var item struct {
			Success *bool  `json:"success"`
			Message string `json:"message"`
			Data    *struct {
				Count *int `json:"count"`
			} `json:"data"`
			LogRow
		}
		if err := json.Unmarshal(line, &item); err != nil {
			return stat, fmt.Errorf("new-api export: invalid JSON row")
		}
		if finished {
			return stat, fmt.Errorf("new-api export: data after completion")
		}
		if item.Success != nil {
			if !*item.Success {
				msg := strings.ToLower(item.Message)
				if strings.Contains(msg, "disabled") || strings.Contains(msg, "permission") || strings.Contains(msg, "not found") {
					return stat, ErrExportUnsupported
				}
				return stat, &Rejected{Method: http.MethodGet, Path: path, Message: MaskKeys(item.Message)}
			}
			if item.Data == nil || item.Data.Count == nil || *item.Data.Count < 0 {
				return stat, fmt.Errorf("new-api export: missing completion count")
			}
			stat.Reported = *item.Data.Count
			finished = true
			continue
		}
		if item.CreatedAt <= 0 {
			return stat, fmt.Errorf("new-api export: missing log timestamp")
		}
		stat.Lines++
		if err := fn(item.LogRow); err != nil {
			return stat, err
		}
	}
	if !finished {
		return stat, fmt.Errorf("new-api export: missing completion envelope")
	}
	return stat, nil
}

// readExportLine reads one NDJSON line without its newline; a line that
// outgrows the buffer is scanned to its end and returned whole (the reader
// would otherwise stall forever on one oversized row)——但累积有单行上限
// exportLineMax：超限即报错，不让一行无换行的异常数据把内存吃穿。
func readExportLine(br *bufio.Reader) ([]byte, error) {
	var out []byte
	for {
		chunk, err := br.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			out = append(out, chunk...)
			if len(out) > exportLineMax {
				return nil, fmt.Errorf("new-api export: oversized row (>%d bytes)", exportLineMax)
			}
			continue
		}
		if err != nil {
			if errors.Is(err, io.EOF) && len(chunk) > 0 {
				out = append(out, chunk...)
				return out, nil
			}
			return nil, err
		}
		out = append(out, chunk...)
		return out, nil
	}
}
