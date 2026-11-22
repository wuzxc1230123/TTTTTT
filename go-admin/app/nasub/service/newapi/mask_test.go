package newapi

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestMaskKeysHidesPortalTokens is migrated from new-api-sub query_test.go:
// a ptl_ token quoted in upstream text must not reach the page.
func TestMaskKeysHidesPortalTokens(t *testing.T) {
	token := "ptl_" + strings.Repeat("aB3-_", 8) + "xyz"
	if got := MaskKeys("rejected " + token + " here"); strings.Contains(got, "aB3") {
		t.Errorf("token not hidden: %s", got)
	}
}

func TestMaskKeysHidesQuotedUpstreamKeys(t *testing.T) {
	cases := []struct {
		name, in string
		secret   string
	}{
		{"openai style", `Incorrect API key provided: sk-proj-abcdefgh1234567890`, "sk-proj-abcdefgh"},
		{"named header", `x-api-key: "sk-live-QT81mYnzQKqZ"`, "sk-live"},
		{"bearer", `Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.SflKxwRJSMeKKF2QT4fwpMeJf36POk6yJV`, "SflKxwRJ"},
	}
	for _, c := range cases {
		if got := MaskKeys(c.in); strings.Contains(got, c.secret) {
			t.Errorf("%s: secret survived: %s", c.name, got)
		}
	}
}

// TestMaskJSONKeepsNonStringTokens is the reason maskJSON walks the strings
// only: an integer beyond float64 must come back exactly as written.
func TestMaskJSONKeepsNonStringTokens(t *testing.T) {
	in := `{"quota":9007199254740993,"note":"sk-abcdefgh1234567890"}` // 2^53+1, not a float64
	got := MaskJSON(in)
	if !strings.Contains(got, `"quota":9007199254740993`) {
		t.Errorf("integer changed: %s", got)
	}
	if strings.Contains(got, "sk-abcdefgh") {
		t.Errorf("key inside a JSON string not masked: %s", got)
	}
	if !json.Valid([]byte(got)) {
		t.Errorf("not valid JSON any more: %s", got)
	}
}

func TestOwnerOther(t *testing.T) {
	// Cases from new-api-sub other_test.go, kept with the code they check.
	cases := []struct {
		name, in, want string
	}{
		{"empty", "", ""},
		{"not json", "not json", "{}"},
		{"hidden key dropped", `{"reject_reason":"boom","frt":1.5}`, `{"frt":1.5}`},
		{"subscription prefix dropped", `{"subscription_balance":"12"}`, `{}`},
		{"nothing hidden stays", `{"frt":1.5}`, `{"frt":1.5}`},
	}
	for _, c := range cases {
		if got := OwnerOther(c.in); got != c.want {
			t.Errorf("%s: OwnerOther(%q) = %q, want %q", c.name, c.in, got, c.want)
		}
	}
}
