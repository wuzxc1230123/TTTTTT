package newapi

import (
	"encoding/json"
	"regexp"
)

// TestTokenName is the token name new-api gives a channel test.
const TestTokenName = "Model test"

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
