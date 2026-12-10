// client_channel.go is the channel-push face of the client, ported back from
// git history (旧上号系统的 service/newapi/client.go)：上传密钥的推送 worker
// 用它在站点上建渠道——CreateChannel 是写入口，FindChannelByName 是歧义结
// 果（超时/5xx/断连）的按名找回，两者都靠推送名的唯一随机段兜底。
package newapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	log "github.com/go-admin-team/go-admin-core/v2/logger"
)

// createTimeout is the create-call budget: a multi_to_single channel inserts
// one ability row per key line, big batches take the site a while.
const createTimeout = 60 * time.Second

// Extra is the passthrough channel fields of POST /api/channel/. Tag 是上传
// 标签（一次提交一枚，站点渠道的索引把手）；本任务只回植 Tag 一项，其余
// 字段（setting/other/…）随消费方出现再回植。
type Extra struct {
	Tag string `json:"tag,omitempty"`
}

// ChannelInput is the channel object of POST /api/channel/.
type ChannelInput struct {
	Setting string `json:"setting,omitempty"`
	// Other 是渠道的杂项配置：vertex 分类上是部署地区（纯区域字符串或
	// {"default":...,"模型":...} JSON，站点侧 GetModelRegion 解析）。
	Other    string `json:"other,omitempty"`
	Type     int    `json:"type"`
	Key      string `json:"key"`
	Name     string `json:"name"`
	BaseURL  string `json:"base_url"`
	Models   string `json:"models"`
	Group    string `json:"group"`
	Priority int64  `json:"priority"`
	Weight   int    `json:"weight"`
	Status   int    `json:"status"`
	Remark   string `json:"remark"`
	Extra
}

// CreateRequest is the body of POST /api/channel/ (AddChannelRequest in
// new-api). Mode is single (one channel, one key) or multi_to_single (one
// channel holding every key line, split by MultiKeyMode).
type CreateRequest struct {
	Mode         string       `json:"mode"`
	MultiKeyMode string       `json:"multi_key_mode,omitempty"`
	Channel      ChannelInput `json:"channel"`
}

// IsConfirmedRejection reports whether err is the site refusing the request
// outright — new-api's explicit business failure (*Rejected), whatever
// envelope it arrived in: an HTTP 4xx with its message, or HTTP 200 with
// success=false (Status 0 — new-api's ApiError family answers this way; a
// validation or permission refusal never took effect just because the
// transport said 200). Whatever it was for cannot have taken effect, so no
// read-back is needed and a retry is pointless. A timeout, a 5xx, a dropped
// connection, a rate limit or a bare status without new-api's own words is
// an UNKNOWN outcome — the work may have been done.
func IsConfirmedRejection(err error) bool {
	var rej *Rejected
	return err != nil && errors.As(err, &rej)
}

// CreateChannel adds a channel and returns its new-api id(s). No ids with a
// nil error means new-api accepted the request but did not say which ids it
// used (released versions up to at least v1.0.0-rc.47 do not); the caller
// must look them up by name. A *Rejected error means nothing was created;
// any other error leaves the outcome unknown.
func (c *Client) CreateChannel(ctx context.Context, req CreateRequest) ([]int, error) {
	// 渠道 base_url 指向站点自身（同主机）时置空：远端 new-api 对自指地址
	// 的防环校验会拒绝，而 base_url 留空正是 new-api「使用本机」的标准
	// 语义——站点渠道本就回指站点自身。
	if ch := req.Channel; ch.BaseURL != "" && c.sameHost(ch.BaseURL) {
		req.Channel.BaseURL = ""
	}
	env, err := c.doWithin(ctx, createTimeout, http.MethodPost, "/api/channel/", req)
	if err != nil {
		return nil, err
	}
	var data struct {
		IDs []int `json:"ids"`
		ID  int   `json:"id"`
	}
	// 老版本部署的创建响应 data 字段缺失(空字节):Unmarshal 会报错,但渠道
	// 可能已建成功——不能在此提前放弃,交给下面的按名找回兜底。
	_ = json.Unmarshal(env.Data, &data)
	if len(data.IDs) == 0 && data.ID > 0 {
		return []int{data.ID}, nil
	}
	if len(data.IDs) == 0 && req.Channel.Name != "" {
		// 老版本 new-api 的创建响应不回包渠道 id，但渠道本身已建成功——
		// 不找回就同步报错，重试还会重复建。推送名含时间戳与随机数，全局
		// 唯一；站点的渠道搜索接口按 name 精确命中（LIKE %name%，唯一名即
		// 唯一行），一次点查完成找回。仍找不到 = 渠道真没建成，返回空交由
		// 调用方报错。
		rows, serr := c.searchChannelsByKeyword(ctx, req.Channel.Name)
		if serr != nil {
			log.Warnf("nasub create: id-less response, search by name %q failed: %v", req.Channel.Name, serr)
		} else {
			// 站点可能给渠道名加自己的前缀，包含匹配——推送名的时间戳+
			// 随机数段仍保证唯一性。
			found := namedAs(rows, req.Channel.Name)
			if len(found) > 0 {
				return found, nil
			}
		}
	}
	return data.IDs, nil
}

// FindChannelByName finds a channel by its (unique) push name — the read-back
// that turns an ambiguous push (timeout / 5xx / dropped connection) into
// either a success or a confirmed failure. Sites may prefix channel names
// with their own tag, so the match is containment on the unique
// timestamp+random segment, same as CreateChannel's id-less recovery.
func (c *Client) FindChannelByName(ctx context.Context, name string) (int, bool, error) {
	rows, err := c.searchChannelsByKeyword(ctx, name)
	if err != nil {
		return 0, false, err
	}
	if found := namedAs(rows, name); len(found) > 0 {
		return found[0], true, nil
	}
	return 0, false, nil
}

// sameHost reports whether raw points at the site's own address (scheme
// ignored, trailing slash trimmed, case-insensitive).
func (c *Client) sameHost(raw string) bool {
	trim := func(s string) string {
		s = strings.TrimSpace(strings.TrimRight(strings.TrimSpace(s), "/"))
		return strings.ToLower(strings.TrimPrefix(strings.TrimPrefix(s, "https://"), "http://"))
	}
	return trim(raw) == trim(c.base)
}

// searchChannelsByKeyword asks the site's channel search endpoint for every
// channel matching keyword (id, name, key or base_url LIKE). It is the
// back-compat path of CreateChannel: old deployments answer a create with no
// id, and the unique push name turns this endpoint into a point lookup.
func (c *Client) searchChannelsByKeyword(ctx context.Context, keyword string) ([]ListedChannel, error) {
	path := "/api/channel/search?keyword=" + url.QueryEscape(keyword) + "&id_sort=true"
	env, err := c.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	// 两种版本形状由 decodeSearch 判形读取（对象 {items,total} 或裸数组）。
	return decodeSearch(env.Data)
}

// ListedChannel is the one row the by-name lookups need: id and name.
type ListedChannel struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

func namedAs(rows []ListedChannel, name string) []int {
	var found []int
	for i := range rows {
		if strings.Contains(rows[i].Name, name) {
			found = append(found, rows[i].ID)
		}
	}
	return found
}

func decodeSearch(raw json.RawMessage) ([]ListedChannel, error) {
	trimmed := bytes.TrimSpace(raw)
	if bytes.HasPrefix(trimmed, []byte("{")) {
		var paged struct {
			Items []ListedChannel `json:"items"`
		}
		if err := json.Unmarshal(trimmed, &paged); err != nil {
			return nil, fmt.Errorf("new-api GET /api/channel/search: unexpected data: %w", err)
		}
		return paged.Items, nil
	}
	var rows []ListedChannel
	if err := json.Unmarshal(trimmed, &rows); err != nil {
		return nil, fmt.Errorf("new-api GET /api/channel/search: unexpected data: %w", err)
	}
	return rows, nil
}
