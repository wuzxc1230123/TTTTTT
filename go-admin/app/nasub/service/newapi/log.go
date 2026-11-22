package newapi

import (
	"encoding/json"
	"regexp"
)

// TestTokenName is the token name new-api gives a channel test; a test has no
// end user, so its token name stays when the end user is hidden.
const TestTokenName = "Model test"

// Log is a row of new-api's logs table. ChannelName, PoolID and PoolName are
// filled by the caller from its own mapping.
type Log struct {
	PoolID            int64  `json:"pool_id"`
	PoolName          string `json:"pool_name,omitempty"`
	ID                int64  `json:"id"`
	CreatedAt         int64  `json:"created_at"`
	Type              int    `json:"type"`
	ChannelID         int    `json:"channel_id"`
	ChannelName       string `json:"channel_name"`
	ModelName         string `json:"model_name"`
	Quota             int64  `json:"quota"`
	// QuotaUSD is Quota in dollars, divided on the backend: a field named Usd
	// really divides before it reaches the frontend (readside's rule).
	QuotaUSD float64 `json:"quota_usd"`
	PromptTokens      int64  `json:"prompt_tokens"`
	CompletionTokens  int64  `json:"completion_tokens"`
	UseTime           int64  `json:"use_time"`
	IsStream          bool   `json:"is_stream"`
	Content           string `json:"content"`
	UserID            int64  `json:"user_id"`
	Username          string `json:"username"`
	TokenID           int64  `json:"token_id"`
	TokenName         string `json:"token_name"`
	IP                string `json:"ip"`
	Group             string `json:"group"`
	RequestID         string `json:"request_id"`
	UpstreamRequestID string `json:"upstream_request_id"`
	Other             string `json:"other"`
}

// peerAddr matches the addresses in Go's network errors. new-api stores those as
// they are in other.stream_status, and the far end of a failed write to a client
// is that client: write tcp 172.18.0.3:3000->203.0.113.7:51324: write: broken pipe.
var peerAddr = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b|\[[0-9A-Fa-f.]*:[0-9A-Fa-f.]*:[0-9A-Fa-f:.]*(?:%[^\]\s]*)?\]`)

// hideEndUser leaves what anyone but a super may see of a log: nothing about who
// made the request, and other as OwnerOther has it, without addresses. A channel
// test has no end user, so its token name stays.
func (l *Log) hideEndUser() {
	l.UserID, l.Username, l.TokenID, l.IP = 0, "", 0, ""
	if l.TokenName != TestTokenName {
		l.TokenName = ""
	}
	l.Other = maskJSON(OwnerOther(l.Other), func(s string) string { return peerAddr.ReplaceAllString(s, hidden) })
}

const (
	hidden = "••••" // the page's own stand-in for hidden values
	// keyChar is what a key is made of: printable ASCII without quotes or
	// backslashes, so quoted JSON around a key and text in another script end it.
	keyChar = `[^\x00-\x20\x7f-\x{10FFFF}"'\\]`
)

// quotedKey matches what upstream errors quote of an API key, masked or not.
// shortcut: known key formats only, add a format here when an upstream quotes another.
var quotedKey = regexp.MustCompile(
	// An escape of JSON quoted in the text starts a word too: \n ends in a letter.
	`(?:\b|\\[bfnrt]|\\u[0-9a-fA-F]{4})(?:` +
		// Masked forms count: sk-proj-****abcd, sk-abc...wxyz.
		`(?:sk[-_]|rk[-_]|gsk_|nap_|ptl_)[-*.\w]{5,}[-*\w]` +
		// These prefixes also start model and library names: xai-grok-beta, pplx-70b-online, hf_hub_download.
		`|(?:xai-|pplx-|hf_|r8_|fw_|jina_)[A-Za-z0-9]{20}[-\w]*` +
		`|AIza[-\w]{10,}` +
		// A JWT, which a Codex access_token is.
		`|eyJ[-\w]+(?:\.[-\w]+)+` +
		// A word is no token (Bearer auth, bearer token.), nor is a placeholder (Bearer <token>).
		`|(?i:bearer\s+)` + keyChar + `*(?:[-0-9#$%&*+/=@^_|~]|[.,:;!?)\]}>][A-Za-z0-9])` + keyChar + `*` +
		`)` +
		// A value named as a secret, whose name stays: x-api-key: v, api_key=v, "api_key":"v", ?key=v,
		// and OpenAI's "Incorrect API key provided: v", which relays copy.
		`|((?i:(?:api|access|secret)[-_]?key|(?:access|refresh|auth)[-_]?token|(?:api|app|client)[-_]?secret|api key provided|[?&](?:key|token))` +
		`[\\"']*\s*[:=]\s*[\\"']*)[^\x00-\x20\x7f-\x{10FFFF}"'\\,;&<>(){}\[\]]+`)

// MaskKeys hides the API keys that text from new-api or an upstream quotes. Text
// that is JSON and must stay so goes through maskJSON.
func MaskKeys(s string) string {
	return quotedKey.ReplaceAllString(s, "${1}"+hidden)
}

// jsonString matches a string of a valid JSON text.
var jsonString = regexp.MustCompile(`"(?:[^"\\]|\\.)*"`)

// maskJSON runs mask over the strings of a JSON text and leaves the rest as
// written, so integers beyond a float64's range survive. Masking the raw text
// would not do: \n and \u003e end in a word character, which hides the start of
// what follows, and a match can start on the letter of an escape and invalidate
// it. Text that is not JSON is masked as a whole.
func maskJSON(s string, mask func(string) string) string {
	if !json.Valid([]byte(s)) {
		return mask(s)
	}
	return jsonString.ReplaceAllStringFunc(s, func(tok string) string {
		var text string
		_ = json.Unmarshal([]byte(tok), &text) // cannot fail on a string of valid JSON
		masked := mask(text)
		if masked == text {
			return tok
		}
		out, _ := json.Marshal(masked) // cannot fail on a string
		return string(out)
	})
}
