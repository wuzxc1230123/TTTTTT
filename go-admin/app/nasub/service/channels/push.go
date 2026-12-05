package channels

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"time"
)

// 上号是异步落库（设计变更）：保存请求只做校验并把渠道行记成 pending，
// 由 worker 的推送队列按站点限速逐个推到 new-api 并回填远程 id（推造名
// 由批次名称生成，remark 用于断answer 后按标识找回）。

// nameAlphabet is the random suffix's alphabet: unambiguous letters and digits.
const nameAlphabet = "abcdefghjkmnpqrstuvwxyz23456789"

// PushName builds a name by the rule 「标识-日期-时间-随机码」: the label,
// YYYYMMDD, HHMMSS and 4 random characters, dash-joined. It names both the
// 上传批次 itself (nasub_supply.label, generated once per submission) and
// every channel the batch pushed (each hit calls its own — independent
// date/time and nonce). The random suffix is the uniqueness the id-less
// create recovery leans on (client.CreateChannel's by-name point lookup on
// old deployments). Seed cap: 标识 ≤ 40 chars (validLabel) keeps the name ≤
// 61 runes, inside new-api's 128 and the label column's 64.
func PushName(label string) string {
	now := time.Now()
	suffix := make([]byte, 4)
	for i := range suffix {
		n, _ := rand.Int(rand.Reader, big.NewInt(int64(len(nameAlphabet))))
		suffix[i] = nameAlphabet[n.Int64()]
	}
	return fmt.Sprintf("%s-%s-%s", label, now.Format("20060102-150405"), string(suffix))
}
