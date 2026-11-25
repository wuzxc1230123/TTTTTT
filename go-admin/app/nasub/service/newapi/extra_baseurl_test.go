package newapi

import (
	"encoding/json"
	"testing"
)

// base_url 的口径：省略协议自动补 https，带了协议只认 http(s)。
func TestParseExtraBaseURL(t *testing.T) {
	cases := []struct {
		name, in, want string
		wantErr        bool
	}{
		{"scheme-less becomes https", `{"base_url":"docs-001.openai.azure.com"}`, "https://docs-001.openai.azure.com", false},
		{"https kept as is", `{"base_url":"https://docs-001.openai.azure.com"}`, "https://docs-001.openai.azure.com", false},
		{"http kept as is", `{"base_url":"http://intra.example.com"}`, "http://intra.example.com", false},
		{"surrounding space trimmed", `{"base_url":"  docs-001.openai.azure.com  "}`, "https://docs-001.openai.azure.com", false},
		{"ftp rejected", `{"base_url":"ftp://x"}`, "", true},
		{"empty stays empty", `{}`, "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			x, err := ParseExtra(json.RawMessage(c.in))
			if c.wantErr {
				if err == nil {
					t.Fatalf("want error, got base_url=%q", x.BaseURL)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if x.BaseURL != c.want {
				t.Fatalf("base_url = %q, want %q", x.BaseURL, c.want)
			}
		})
	}
}

// Vertex 部署区域的包装口径：裸区域包成 {"default":...}，JSON 对象原样。
func TestNormalizeVertexRegion(t *testing.T) {
	cases := []struct{ in, want string }{
		{"us-central1", `{"default":"us-central1"}`},
		{"  us-central1  ", `{"default":"us-central1"}`},
		{`{"default":"us-central1","m":"europe-west1"}`, `{"default":"us-central1","m":"europe-west1"}`},
		{"", ""},
	}
	for _, c := range cases {
		if got := NormalizeVertexRegion(c.in); got != c.want {
			t.Errorf("NormalizeVertexRegion(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
