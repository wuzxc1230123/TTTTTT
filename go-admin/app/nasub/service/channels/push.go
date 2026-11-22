package channels

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"time"
)

// 上号是异步落库（设计变更）：保存请求只做校验并把渠道行记成 pending，
// 由 worker 的推送队列按号池限速逐个推到 new-api 并回填远程 id（推造名
// 由标识生成，remark 用于断answer 后按标识找回）。

// nameAlphabet is the random suffix's alphabet: unambiguous letters and digits.
const nameAlphabet = "abcdefghjkmnpqrstuvwxyz23456789"

// PushName builds the channel name new-api knows a channel by: the label, the
// millisecond the name was built (年月日时分秒毫秒, 17 digits) and 4 random
// characters, joined with "-" so the parts read apart. Every push of the same
// label is its own channel.
func PushName(label string) string {
	now := time.Now()
	suffix := make([]byte, 4)
	for i := range suffix {
		n, _ := rand.Int(rand.Reader, big.NewInt(int64(len(nameAlphabet))))
		suffix[i] = nameAlphabet[n.Int64()]
	}
	return fmt.Sprintf("%s-%s%03d-%s", label, now.Format("20060102150405"), now.Nanosecond()/1e6, suffix)
}
