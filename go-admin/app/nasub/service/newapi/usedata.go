package newapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

// 站点全量用量序列（平台数据看板的数据源）：站点管理 API 的 /api/data/。
// new-api 侧按小时×模型聚合在 quota_data 表里（GetAllQuotaDates group by
// model_name, created_at），一行是一个模型在一个小时桶内的次数、token 与
// 配额；窗口两端都是闭区间，起点按整点对齐即可对齐桶。

// QuotaDataRow is one hour×model row of the site's /api/data/: CreatedAt is
// the hour bucket's Unix seconds, the rest are that hour's sums.
type QuotaDataRow struct {
	CreatedAt           int64  `json:"created_at"`
	ModelName           string `json:"model_name"`
	Count               int64  `json:"count"`
	Quota               int64  `json:"quota"`
	TokenUsed           int64  `json:"token_used"`
	CacheReadTokens     int64  `json:"cache_read_tokens"`
	CacheCreationTokens int64  `json:"cache_creation_tokens"`
}

// QuotaData reads the site's hour×model usage rows over a closed window.
// The board asks for the last 24h once per round; a site that predates
// /api/data/ errors here and the board rounds answer without its series.
func (c *Client) QuotaData(ctx context.Context, start, end int64) ([]QuotaDataRow, error) {
	path := fmt.Sprintf("/api/data/?start_timestamp=%d&end_timestamp=%d", start, end)
	env, err := c.doWithin(ctx, dataTimeout, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	var rows []QuotaDataRow
	if err := json.Unmarshal(env.Data, &rows); err != nil {
		return nil, fmt.Errorf("new-api GET /api/data/: unexpected data: %w", err)
	}
	return rows, nil
}
