package newapi

import (
	"cmp"
	"errors"
	"iter"
	"slices"
)

// LogStat is the strip above the log table: consumption whatever the filter
// asked for, the last minute's request and token counts, and the most
// requests in flight at once in that minute (what a log's use_time says of
// one, 0 meaning under a second — new-api writes a log when a request ends
// and keeps no count of the running ones, so those are not seen yet).
type LogStat struct {
	Quota int64 `json:"quota"`
	// QuotaUSD is Quota in dollars at the home pool's unit, the money the
	// strip's 费用 shows. Set by the caller, which knows the home unit.
	QuotaUSD    float64 `json:"quota_usd"`
	RPM         int64   `json:"rpm"`
	TPM         int64   `json:"tpm"`
	Concurrency int64   `json:"concurrency"`
}

// SumUsage is the strip for usage of several sources, as of now.
func SumUsage(parts []Usage, now int64) LogStat {
	var st LogStat
	var spans [][2]int64
	for _, u := range parts {
		st.Quota += u.Quota
		st.TPM += u.Tokens
		st.RPM += int64(len(u.Spans))
		spans = append(spans, u.Spans...)
	}
	st.Concurrency = peakConcurrency(spans, now-60, now)
	return st
}

func peakConcurrency(spans [][2]int64, from, to int64) int64 {
	delta := make([]int64, to-from+2)
	for _, s := range spans {
		first, last := max(s[0]-max(s[1], 1)+1, from), min(s[0], to)
		if first <= last {
			delta[first-from]++
			delta[last-from+1]--
		}
	}
	var running, peak int64
	for _, d := range delta {
		running += d
		peak = max(peak, running)
	}
	return peak
}

// MergeLogs is rows [offset, offset+size) of the pools' logs together. Each
// part is that pool's first offset+size rows, PoolID set.
func MergeLogs(parts [][]Log, offset, size int) []Log {
	all := slices.Concat(parts...)
	slices.SortFunc(all, logOrder)
	all = all[min(offset, len(all)):min(offset+size, len(all))]
	if all == nil {
		return []Log{}
	}
	return all
}

type statKey struct {
	hour        int64
	channel     int
	model, user string
}

func sumStats(parts [][]StatRow) []StatRow {
	at := map[statKey]int{}
	out := []StatRow{}
	for _, rows := range parts {
		for _, r := range rows {
			k := statKey{r.CreatedAt, r.ChannelID, r.ModelName, r.Username}
			i, ok := at[k]
			if !ok {
				at[k] = len(out)
				out = append(out, r)
				continue
			}
			o := &out[i]
			o.Count += r.Count
			o.Quota += r.Quota
			o.TokenUsed += r.TokenUsed
			o.CacheReadTokens += r.CacheReadTokens
			o.CacheCreationTokens += r.CacheCreationTokens
		}
	}
	return out
}

// MergeStats adds up the Stats or UserStats rows of several pools by hour and
// model or end user, in their order.
func MergeStats(parts [][]StatRow) []StatRow {
	out := sumStats(parts)
	slices.SortFunc(out, func(a, b StatRow) int {
		return cmp.Or(cmp.Compare(a.CreatedAt, b.CreatedAt), cmp.Compare(a.ModelName, b.ModelName), cmp.Compare(a.Username, b.Username))
	})
	return out
}

// errStopExport ends an export MergeExport no longer reads.
var errStopExport = errors.New("export stopped")

// MergeExport runs exports, each a pool's ExportLogs with PoolID set, and calls
// fn with all their rows in the order of MergeLogs. The first error of an
// export or of fn ends it.
func MergeExport(exports []func(fn func(Log) error) error, fn func(Log) error) error {
	type head struct {
		next func() (Log, bool)
		err  *error
		cur  Log
		ok   bool
	}
	heads := make([]*head, len(exports))
	for i, export := range exports {
		h := &head{err: new(error)}
		next, stop := iter.Pull(func(yield func(Log) bool) {
			err := export(func(l Log) error {
				if !yield(l) {
					return errStopExport
				}
				return nil
			})
			if !errors.Is(err, errStopExport) {
				*h.err = err
			}
		})
		defer stop()
		h.next = next
		h.cur, h.ok = next()
		heads[i] = h
	}
	for {
		var first *head
		for _, h := range heads {
			if !h.ok {
				if *h.err != nil {
					return *h.err
				}
				continue
			}
			if first == nil || logOrder(h.cur, first.cur) < 0 {
				first = h
			}
		}
		if first == nil {
			return nil
		}
		if err := fn(first.cur); err != nil {
			return err
		}
		first.cur, first.ok = first.next()
	}
}
