package middleware

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/gin-gonic/gin"
)

// sys_opera_log 是所有人可读的审计面。打码漏一个词，口令就原样躺进表里
// 给每个能开这个页的人看；打错一个词，日志就废了一条线索。下面的用例两
// 边都钉：敏感词表里的键必涂，普通键（authorName/tagName）必原样。

func TestSanitizeSensitiveJSON(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"password at top level",
			`{"username":"admin","password":"p@ss"}`,
			`{"username":"admin","password":"******"}`},
		{"keyRaw and token nested",
			`{"label":"批次A","spec":{"keyRaw":"sk-123","token":["t1","t2"]}}`,
			`{"label":"批次A","spec":{"keyRaw":"******","token":"******"}}`},
		{"camelCase splits words",
			`{"oldPassword":"a","newPassword":"b","apiKey":"sk-9"}`,
			`{"oldPassword":"******","newPassword":"******","apiKey":"******"}`},
		{"ordinary keys stay",
			`{"authorName":"张三","tagName":"x","sortKey":"id"}` /*sortKey 涂掉是接受的过度*/,
			`{"authorName":"张三","tagName":"x","sortKey":"******"}`},
		{"no sensitive keys returns the text untouched",
			`{ "a" : 1, "b" : [true, null, "x"] }`,
			`{ "a" : 1, "b" : [true, null, "x"] }`},
		{"null under a sensitive key stays null",
			`{"password":null,"username":"u"}`,
			`{"password":null,"username":"u"}`},
		{"array root",
			`[{"secret_key":"s"},{"note":"n"}]`,
			`[{"secret_key":"******"},{"note":"n"}]`},
		{"whole object value under a sensitive key is masked",
			`{"credentials":{"user":"u","pass":"p"}}`,
			`{"credentials":"******"}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := sanitizeSensitive(c.in)
			if c.name == "no sensitive keys returns the text untouched" {
				// 未命中时不重排版，保原文按字符串比较。
				if got != c.want {
					t.Errorf("sanitizeSensitive() = %s, want %s", got, c.want)
				}
				return
			}
			// 命中后经 json.Marshal 回写，键序按字母重排；按语义比较。
			var gotV, wantV interface{}
			if err := json.Unmarshal([]byte(got), &gotV); err != nil {
				t.Fatalf("sanitizeSensitive() = %s is not JSON: %v", got, err)
			}
			if err := json.Unmarshal([]byte(c.want), &wantV); err != nil {
				t.Fatalf("test want %s is not JSON: %v", c.want, err)
			}
			if !reflect.DeepEqual(gotV, wantV) {
				t.Errorf("sanitizeSensitive() = %s, want %s", got, c.want)
			}
		})
	}
}

func TestSanitizeSensitivePlainBodies(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"form pairs",
			"username=admin&password=secret123&remember=true",
			"username=admin&password=******&remember=true"},
		{"colon separator",
			"password: hunter2",
			"password: ******"},
		{"word containing key is not a key",
			"monkey=1&money=2",
			"monkey=1&money=2"},
		{"key=value at start of text",
			"key=sk-abc",
			"key=******"},
		{"boundary after punctuation",
			"x=1;token=abc,y=2",
			"x=1;token=******,y=2"},
		{"empty body untouched",
			"",
			""},
		{"non-JSON text without pairs untouched",
			"just some prose with the word monkey",
			"just some prose with the word monkey"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := sanitizeSensitive(c.in); got != c.want {
				t.Errorf("sanitizeSensitive() = %q, want %q", got, c.want)
			}
		})
	}
}

// Upload bodies are dropped, not masked: the bytes are file content, they
// carry no audit value, and a pasted key would otherwise survive masking as
// raw bytes.
func TestOperParamDropsMultipartBodies(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, ct := range []string{
		"multipart/form-data; boundary=----webkit",
		"application/json",
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/upload", nil)
		c.Request.Header.Set("Content-Type", ct)

		want := ""
		if ct == "application/json" {
			want = `{"password":"******"}`
		}
		if got := sanitizeOperParam(c, `{"password":"secret"}`); got != want {
			t.Errorf("content type %q: operParam = %q, want %q", ct, got, want)
		}
	}
}

// The whole row goes through the mask before it is queued: the response side
// can echo keys back just as the request side carries them in.
func TestOperaLogFieldsMaskParamAndResult(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/sys-user", nil)
	c.Request.Header.Set("Content-Type", "application/json")

	l := operaLogFields(c, "127.0.0.1", http.StatusOK, "/api/v1/sys-user", http.MethodPost,
		0, `{"password":"p1"}`, `{"data":{"apiKey":"sk-1"}}`, http.StatusOK)

	if l["operParam"] != `{"password":"******"}` {
		t.Errorf("operParam = %v, want the masked form", l["operParam"])
	}
	if l["jsonResult"] != `{"data":{"apiKey":"******"}}` {
		t.Errorf("jsonResult = %v, want the masked form", l["jsonResult"])
	}
}
