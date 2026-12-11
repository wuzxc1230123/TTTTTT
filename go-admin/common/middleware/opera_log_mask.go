package middleware

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode"
)

// 操作日志的敏感字段打码：sys_opera_log 是所有人可读的审计面，请求体与
// 响应体里出现的口令、密钥不能原样落库。打码发生在入队之前（这里），落库
// 侧（SaveOperaLog）只做截断，二者之间没有任何「存原文」的路径。

// maskedValue 是打码后的占位符：定长、无信息量，长度不回显原文长短。
const maskedValue = "******"

// sensitiveTokens 是键名的敏感词表：键名拆成小写词后任一词命中即整值打
// 码。词级匹配是为了不误伤——keyRaw 命中 key，authorName 拆出 author 不在
// 表里。宁可漏词（下面正则兜底）也不把 tagName 这类普通字段涂黑。
var sensitiveTokens = map[string]bool{
	"password":     true,
	"passwd":       true,
	"pwd":          true,
	"secret":       true,
	"token":        true,
	"key":          true,
	"keys":         true,
	"credential":   true,
	"credentials":  true,
	"auth":         true,
	"authorization": true,
	"captcha":      true,
	"sign":         true,
	"signature":    true,
}

// sensitivePlainRe 兜底非 JSON 体（表单编码、查询串样式的文本）：敏感词
// 开头的键值对整值打码。词前必须贴非字母数字边界，monkey=value 不算 key=。
var sensitivePlainRe = regexp.MustCompile(
	`(?i)((?:^|[^a-zA-Z0-9])(?:password|passwd|pwd|secret|token|key|credential|auth|captcha)[a-zA-Z0-9_]*\s*[=:]\s*)([^&\s"',;]+)`)

// sanitizeSensitive 把 body 里疑似口令/密钥的值替换为 ******。
//
// JSON 体走结构化打码（键名判词）；解析失败或非 JSON（表单编码、纯文本）
// 走正则兜底。空体原样返回。
func sanitizeSensitive(body string) string {
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return body
	}
	switch trimmed[0] {
	case '{', '[':
		if out, changed := maskJSONBody([]byte(trimmed)); changed {
			return out
		}
	}
	return sensitivePlainRe.ReplaceAllString(body, "${1}"+maskedValue)
}

// maskJSONBody 解析并打码一个 JSON 体。没有敏感键命中时原样返回原文本
// （不重排版，日志里的请求长相保持客户端发来的样子）；解析失败按非 JSON
// 处理，交给调用方的正则兜底。
func maskJSONBody(body []byte) (string, bool) {
	var v interface{}
	if err := json.Unmarshal(body, &v); err != nil {
		return "", false
	}
	if !maskJSONValue(v) {
		return "", false
	}
	out, err := json.Marshal(v)
	if err != nil {
		return "", false
	}
	return string(out), true
}

// maskJSONValue 就地打码并报告是否动过。map/slice 都是引用类型，动过的
// 地方无需层层回写。
func maskJSONValue(v interface{}) bool {
	changed := false
	switch t := v.(type) {
	case map[string]interface{}:
		for k, val := range t {
			if val == nil {
				continue // null 本身无信息量，不动
			}
			if keyIsSensitive(k) {
				t[k] = maskedValue
				changed = true
				continue
			}
			if maskJSONValue(val) {
				changed = true
			}
		}
	case []interface{}:
		for _, item := range t {
			if maskJSONValue(item) {
				changed = true
			}
		}
	}
	return changed
}

// keyIsSensitive 报告一个字段名是否指向敏感值：键名拆词（camelCase 驼峰
// 与一切非字母数字都是边界）后任一词命中词表即算。
func keyIsSensitive(key string) bool {
	for _, tok := range splitWords(key) {
		if sensitiveTokens[tok] {
			return true
		}
	}
	return false
}

// splitWords 把字段名拆成小写词："keyRaw"→[key raw]，"old_password"→
// [old password]，"APIKey"→[a p i key]。中文等其他字母按词内字符处理，
// 拆出来的词命中不了词表，等于放行。
func splitWords(key string) []string {
	var toks []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			toks = append(toks, cur.String())
			cur.Reset()
		}
	}
	for _, r := range key {
		switch {
		case unicode.IsUpper(r):
			flush()
			cur.WriteRune(unicode.ToLower(r))
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			cur.WriteRune(unicode.ToLower(r))
		default:
			flush()
		}
	}
	flush()
	return toks
}
