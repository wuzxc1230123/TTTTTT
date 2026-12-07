package channels

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"time"
)

// 上号是同步推送（方案 B，见 createMatched）：密钥只随请求飞行、不落库，提交
// 时逐命中并行推到 new-api，推成功的按远端 id 记成 created；没推出去的命中
// 不落库——处置是补齐（RetryOfSupply，带上密钥重新提交那几个命中）。推送名
// 的随机后缀是唯一性所在：站点响应没带回 id 时按推送名读回确认；remark
// （归属＋随机数）在站点面板上标出这条渠道是谁的。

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
