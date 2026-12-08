// Package naslog is the worker-side log vocabulary: one renderer for the
// context keys (pool= channel= supply= job=) that let an operator pull every
// line of one entity out of the log with a plain grep. The free text after
// the prefix stays free text — the keys are the contract.
//
// worker 侧日志的上下文键统一渲染：pool=/channel=/supply=/job= 前缀让
// `grep "pool=12"` 一次捞全某站点的所有行——此前同一实体散落在
// "pool %d"、"in pool %d"、"job %d" 等各种句式里，串不起来。
package naslog

import (
	"fmt"
	"strings"
)

// KV renders ordered key/value pairs as "k=v k=v" (empty string when no
// pairs). Odd trailing arguments are ignored, so a conditional pair can be
// appended without an if: naslog.KV("pool", id, "job", jobID).
func KV(kv ...any) string {
	var b strings.Builder
	for i := 0; i+1 < len(kv); i += 2 {
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(fmt.Sprint(kv[i]))
		b.WriteByte('=')
		b.WriteString(fmt.Sprint(kv[i+1]))
	}
	return b.String()
}
