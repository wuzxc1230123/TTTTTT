package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-team/go-admin-core/v2/sdk/config"
)

// demoMode puts the process in demo mode for one test and puts it back.
func demoMode(t *testing.T, mode, msg string) {
	t.Helper()
	previousMode, previousMsg := config.ApplicationConfig.Mode, config.ApplicationConfig.DemoMsg
	t.Cleanup(func() {
		config.ApplicationConfig.Mode = previousMode
		config.ApplicationConfig.DemoMsg = previousMsg
	})
	config.ApplicationConfig.Mode, config.ApplicationConfig.DemoMsg = mode, msg
}

// Demo mode serves reads and the login pair, and refuses every other method.
// The generator's write-over-GET routes are gone with the module, so there is
// no route-pattern exception left to test - the method is the whole judgement.
func TestDemoRefusesEverythingThatWrites(t *testing.T) {
	const login = "/api/v1/login"
	for _, tc := range []struct {
		name        string
		method, uri string
		wantThrough bool
	}{
		{"a plain read", http.MethodGet, "/api/v1/dept", true},
		{"a write, by method", http.MethodPost, "/api/v1/dept", false},
		{"login is how a visitor gets in", http.MethodPost, login, true},
		{"logout", http.MethodPost, "/api/v1/logout", true},
		{"preflight", http.MethodOptions, "/api/v1/dept", true},
		{"a write to nothing at all", http.MethodPost, "/api/v1/__probe__", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := demoAllows(tc.method, tc.uri); got != tc.wantThrough {
				t.Errorf("demoAllows(%s %s) = %v, want %v", tc.method, tc.uri, got, tc.wantThrough)
			}
		})
	}
}

// A deployment that is not a demo runs its handlers for real.
func TestOutsideDemoModeNothingIsRefused(t *testing.T) {
	demoMode(t, "prod", "")
	gin.SetMode(gin.TestMode)

	const route = "/api/v1/dept"
	r := gin.New()
	r.Use(DemoEvn())
	r.GET(route, func(c *gin.Context) { c.String(http.StatusOK, "served") })
	r.POST(route, func(c *gin.Context) { c.String(http.StatusOK, "served") })

	for _, method := range []string{http.MethodGet, http.MethodPost} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, route, nil))
		if w.Body.String() != "served" {
			t.Errorf("%s answered %q; outside demo mode the handler must run", method, w.Body.String())
		}
	}
}

// The refusal has to come back as the demo message rather than a 403 or a 404:
// the front end shows it to the visitor, and the point of a demo host is that
// being turned away is explained.
func TestDemoRefusalCarriesTheConfiguredMessage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const route = "/api/v1/dept"

	for _, tc := range []struct {
		name, configured, want string
	}{
		{"configured", "come back tomorrow", "come back tomorrow"},
		// A deployment that never set application.demomsg keeps the answer it
		// already had; an empty setting must not become an empty message.
		{"not configured", "", defaultDemoMsg},
	} {
		t.Run(tc.name, func(t *testing.T) {
			demoMode(t, "demo", tc.configured)

			r := gin.New()
			r.Use(DemoEvn())
			r.POST(route, func(c *gin.Context) { c.String(http.StatusOK, "served") })

			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, route, nil))

			if w.Code != http.StatusOK {
				t.Errorf("answered %d, want 200 so the front end reads the body", w.Code)
			}
			if body := w.Body.String(); !strings.Contains(body, tc.want) {
				t.Errorf("body %q does not carry %q", body, tc.want)
			}
			if strings.Contains(w.Body.String(), "served") {
				t.Error("the handler ran; the request was supposed to be refused")
			}
		})
	}
}
