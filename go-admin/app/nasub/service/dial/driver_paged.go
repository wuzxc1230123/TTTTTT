package dial

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"time"
)

// exportLogsPaged serves dialects whose usage log is a paginated JSON list
// with no time filter (sub2api's /admin/usage). Pages are walked fully and
// every row is handed to fn — the logstore's unique key makes repeated pulls
// idempotent, so the window arguments are intentionally ignored: these
// dialects cannot filter by time server-side, and a cursor that has already
// swept past a brand-new row would drop it forever.
func (d *Driver) exportLogsPaged(ctx context.Context, start, end int64, fn func(Log) error) (count int, served time.Time, err error) {
	spec := d.desc.Modules.Logs
	op := spec.Export
	codec, ok := d.codecs[op.Row]
	if !ok {
		return 0, served, fmt.Errorf("dial: log row codec %q is not defined", op.Row)
	}
	pageSize := spec.PageSize
	if pageSize <= 0 {
		pageSize = 50
	}

	const maxPages = 400 // 保险丝：单轮最多 400 页
	for page := 1; page <= maxPages; page++ {
		op := op // op 是值，渲染前替换 {{page}}/{{pageSize}}
		rendered := OpSpec{Method: op.Method, Path: op.Path, DataPath: op.DataPath}
		env, err := d.call(ctx, rendered, map[string]any{"page": page, "pageSize": pageSize}, nil)
		if err != nil {
			return count, served, err
		}
		var data any
		dec := json.NewDecoder(bytes.NewReader(whole(env.Data)))
		dec.UseNumber()
		if err := dec.Decode(&data); err != nil {
			return count, served, fmt.Errorf("pool log page %d: %w", page, err)
		}
		var rows []any
		if v, ok := pathGet(data, spec.RowsPath); ok {
			rows, _ = v.([]any)
		}
		log.Printf("dial paged: page=%d rows=%d dataHead=%.80s", page, len(rows), string(whole(env.Data)))
		if len(rows) == 0 {
			return count, served, nil
		}
		for _, r := range rows {
			b, err := json.Marshal(r)
			if err != nil {
				return count, served, err
			}
			row, err := codec.Decode(b)
			if err != nil {
				return count, served, fmt.Errorf("pool log page %d: %w", page, err)
			}
			lg := logOf(row)
			lg.Content = d.mask(lg.Content)
			lg.Other = d.mask(lg.Other)
			// 方言没有时间过滤参数（如 sub2api），只能全量拉取；窗口外
			// 的行也照常入库——logstore 的唯一键保证幂等，不会重复计数。
			if err := fn(lg); err != nil {
				return count, served, err
			}
			count++
		}
		if len(rows) < pageSize {
			return count, served, nil // 最后一页
		}
	}
	return count, served, nil
}

func orStr(v, def string) string {
	if v == "" {
		return def
	}
	return v
}
