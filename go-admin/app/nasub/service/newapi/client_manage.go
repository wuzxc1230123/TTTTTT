// client_manage.go is the channel-management face of the client (自 git 历史
// 回植)：密钥的停用/启用、换钥、配置重推、撤下与连通性测试用它改站点上
// 已建成的渠道；状态回读对账用 ChannelPage 翻渠道清单。
package newapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// testTimeout is the channel-test budget: a test runs a real model call.
const testTimeout = 120 * time.Second

// UpdateChannel patches the name, models and the priority captured at upload.
func (c *Client) UpdateChannel(ctx context.Context, id int, name, models string, priority *int) error {
	_, err := c.do(ctx, http.MethodPut, "/api/channel/", struct {
		ID       int    `json:"id"`
		Name     string `json:"name"`
		Models   string `json:"models"`
		Priority *int   `json:"priority,omitempty"`
	}{id, name, models, priority})
	return err
}

// SetKey patches a channel's key (empty key is omitted — new-api's update is
// a patch, absent fields keep their values); the current name/models ride
// along. Tag 属于 Extra 一并带上，重推后站点渠道的批次把手不变。
func (c *Client) SetKey(ctx context.Context, id int, key, name, models, tag string) error {
	_, err := c.do(ctx, http.MethodPut, "/api/channel/", struct {
		ID     int    `json:"id"`
		Name   string `json:"name"`
		Models string `json:"models"`
		Key    string `json:"key,omitempty"`
		Extra
	}{id, name, models, key, Extra{Tag: tag}})
	return err
}

// DeleteChannel is idempotent: new-api does not fail on a missing id.
func (c *Client) DeleteChannel(ctx context.Context, id int) error {
	_, err := c.do(ctx, http.MethodDelete, fmt.Sprintf("/api/channel/%d", id), nil)
	return err
}

// SetStatus sets 1 (enabled) or 2 (manually disabled). changed is new-api's
// answer, false when the channel already had that status but also, with
// success=true, when its memory cache has not learned a new channel yet and
// nothing happened.
func (c *Client) SetStatus(ctx context.Context, id, status int) (changed bool, err error) {
	path := fmt.Sprintf("/api/channel/%d/status", id)
	env, err := c.do(ctx, http.MethodPost, path, map[string]int{"status": status})
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal(env.Data, &changed); err != nil {
		return false, fmt.Errorf("new-api POST %s: unexpected data: %w", path, err)
	}
	return changed, nil
}

// TestOptions are the optional parameters of a channel test.
type TestOptions struct {
	Model        string `json:"model"`
	EndpointType string `json:"endpoint_type"`
	Stream       bool   `json:"stream"`
}

// TestChannel runs new-api's channel test. A failed test (success=false)
// is a result, not an error.
func (c *Client) TestChannel(ctx context.Context, id int, opts TestOptions) (ok bool, msg string, secs float64, err error) {
	q := url.Values{}
	if opts.Model != "" {
		q.Set("model", opts.Model)
	}
	if opts.EndpointType != "" {
		q.Set("endpoint_type", opts.EndpointType)
	}
	if opts.Stream {
		q.Set("stream", "true")
	}
	path := fmt.Sprintf("/api/channel/test/%d", id)
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	env, err := c.call(ctx, testTimeout, http.MethodGet, path, nil)
	if err != nil {
		return false, "", 0, err
	}
	return env.Success, env.Message, env.Time, nil
}

// ListedChannelRow is one row of the admin channel list with the fields the
// state reconciliation reads: id, name, status (1 enabled / 2 manually
// disabled / 3 automatically disabled) and the site's own used-quota counter.
type ListedChannelRow struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	Status    int    `json:"status"`
	UsedQuota int64  `json:"used_quota"`
}

// Channel reads the actual state when an idempotent status write says that
// nothing changed. A successful transport alone is not a status acknowledgement.
func (c *Client) Channel(ctx context.Context, id int) (ListedChannelRow, error) {
	env, err := c.do(ctx, http.MethodGet, fmt.Sprintf("/api/channel/%d", id), nil)
	if err != nil {
		return ListedChannelRow{}, err
	}
	var row ListedChannelRow
	if err := json.Unmarshal(env.Data, &row); err != nil {
		return row, fmt.Errorf("new-api channel state: %w", err)
	}
	if row.ID != id {
		return row, fmt.Errorf("new-api channel state: unexpected channel id")
	}
	return row, nil
}

// ChannelPage reads one page of the admin channel list (id sort), newest id
// first, with the window's total. The reconciliation walks it until it has
// seen every channel this system created.
func (c *Client) ChannelPage(ctx context.Context, page, pageSize int) ([]ListedChannelRow, int64, error) {
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 100
	}
	path := fmt.Sprintf("/api/channel/?p=%d&page_size=%d&id_sort=true", page, pageSize)
	env, err := c.doWithin(ctx, dataTimeout, http.MethodGet, path, nil)
	if err != nil {
		return nil, 0, err
	}
	var data struct {
		Items []ListedChannelRow `json:"items"`
		Total int64              `json:"total"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		return nil, 0, fmt.Errorf("new-api GET /api/channel/: unexpected data: %w", err)
	}
	return data.Items, data.Total, nil
}

// SetProxy routes this client's management calls through an egress proxy
// (http/https CONNECT or socks5(h)). The client is built per round, so a
// per-client transport costs nothing shared. Empty clears it.
func (c *Client) SetProxy(raw string) error {
	tr := c.http.Transport
	if tr == nil {
		tr = http.DefaultTransport
	}
	base, ok := tr.(*http.Transport)
	if !ok {
		return fmt.Errorf("management transport does not support proxy configuration")
	}
	clone := base.Clone()
	clone.Proxy = nil // Empty means direct, independently of environment proxies.
	if raw != "" {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "socks5" && u.Scheme != "socks5h") {
			return fmt.Errorf("代理地址须为 http(s):// 或 socks5(h)://host[:port]")
		}
		clone.Proxy = http.ProxyURL(u)
	}
	c.http.Transport = clone
	return nil
}
