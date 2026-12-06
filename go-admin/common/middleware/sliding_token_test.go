package middleware

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"
	"github.com/gin-gonic/gin"
	jwtlib "github.com/golang-jwt/jwt/v5"
)

// The tests build a real core middleware and real signed tokens rather than
// injecting fake claims: the interesting behavior lives in how SlidingToken
// observes what the group-level auth middleware decided (claims present or
// not, 6401 abort), and only a live chain exercises that.
const slidingTestKey = "sliding-token-test-key-0123456789abcdef"

func newSlidingTestMW(t *testing.T, timeout, maxRefresh time.Duration) *jwt.GinJWTMiddleware {
	t.Helper()
	mw, err := jwt.New(&jwt.GinJWTMiddleware{
		Realm:         "test zone",
		Key:           []byte(slidingTestKey),
		Timeout:       timeout,
		MaxRefresh:    maxRefresh,
		TokenLookup:   "header: Authorization",
		TokenHeadName: "Bearer",
	})
	if err != nil {
		t.Fatalf("build jwt middleware: %v", err)
	}
	return mw
}

// signedToken mints a token the way core's TokenGenerator does: unix-second
// exp/orig_iat over the standard login claims shape (see handler.PayloadFunc).
func signedToken(t *testing.T, mw *jwt.GinJWTMiddleware, exp, origIat int64) string {
	t.Helper()
	token := jwtlib.NewWithClaims(jwtlib.SigningMethodHS256, jwtlib.MapClaims{
		"identity": float64(7),
		"nice":     "tester",
		"rolekey":  "admin",
		"exp":      exp,
		"orig_iat": origIat,
	})
	signed, err := token.SignedString(mw.Key)
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}
	return signed
}

// slidingTestRouter mirrors InitMiddleware's shape: SlidingToken globally,
// core's auth middleware on the group.
func slidingTestRouter(mw *jwt.GinJWTMiddleware) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(SlidingToken(mw))
	r.Group("/api").Use(mw.MiddlewareFunc()).GET("/ping", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"code": 200})
	})
	return r
}

func slidingGet(r *gin.Engine, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/ping", nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// parseNewToken validates the header token's signature and returns its claims.
func parseNewToken(t *testing.T, mw *jwt.GinJWTMiddleware, token string) jwtlib.MapClaims {
	t.Helper()
	parsed, err := jwtlib.Parse(token, func(t *jwtlib.Token) (interface{}, error) {
		return mw.Key, nil
	})
	if err != nil {
		t.Fatalf("New-Token does not parse: %v", err)
	}
	return parsed.Claims.(jwtlib.MapClaims)
}

func bodyCode(t *testing.T, w *httptest.ResponseRecorder) float64 {
	t.Helper()
	var body struct {
		Code float64 `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body %q: %v", w.Body.String(), err)
	}
	return body.Code
}

func TestSlidingTokenReissuesPastHalfLife(t *testing.T) {
	mw := newSlidingTestMW(t, 120*time.Second, 7*24*time.Hour)
	r := slidingTestRouter(mw)
	now := time.Now().Unix()

	w := slidingGet(r, signedToken(t, mw, now+30, now-3600)) // 30s left, half-life is 60s
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	newToken := w.Header().Get(NewTokenHeader)
	if newToken == "" {
		t.Fatal("no New-Token header past half-life")
	}

	claims := parseNewToken(t, mw, newToken)
	if got := claims["identity"]; got != float64(7) {
		t.Errorf("identity = %v, want 7 (claims must survive verbatim)", got)
	}
	if got, _ := claims["orig_iat"].(float64); got != float64(now-3600) {
		t.Errorf("orig_iat = %v, want %d (renewal must not move the cap)", got, now-3600)
	}
	newExp, ok := claims["exp"].(float64)
	if !ok || newExp < float64(now+119) || newExp > float64(now+121) {
		t.Errorf("exp = %v, want ~%d (now + full Timeout)", newExp, now+120)
	}
}

func TestSlidingTokenKeepsFreshTokenSilent(t *testing.T) {
	mw := newSlidingTestMW(t, 120*time.Second, 7*24*time.Hour)
	r := slidingTestRouter(mw)
	now := time.Now().Unix()

	w := slidingGet(r, signedToken(t, mw, now+120, now-10)) // full lifetime left
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if got := w.Header().Get(NewTokenHeader); got != "" {
		t.Errorf("New-Token = %q inside first half-life, want none", got)
	}
}

func TestSlidingTokenStopsAtAbsoluteCap(t *testing.T) {
	mw := newSlidingTestMW(t, 120*time.Second, 7*24*time.Hour)
	r := slidingTestRouter(mw)
	now := time.Now().Unix()

	// Past half-life but issued 8 days ago: the MaxRefresh cap forbids renewal
	// and the token must be allowed to die at its own exp.
	w := slidingGet(r, signedToken(t, mw, now+30, now-8*24*3600))
	if got := w.Header().Get(NewTokenHeader); got != "" {
		t.Errorf("New-Token = %q past the absolute cap, want none", got)
	}
}

func TestSlidingTokenSkipsUnauthenticated(t *testing.T) {
	mw := newSlidingTestMW(t, 120*time.Second, 7*24*time.Hour)
	r := slidingTestRouter(mw)

	// No token: core answers 401 through the default Unauthorized; sliding
	// must stay silent on routes it cannot authenticate.
	w := slidingGet(r, "")
	if code := bodyCode(t, w); code != 401 {
		t.Fatalf("body code = %v, want 401", code)
	}
	if got := w.Header().Get(NewTokenHeader); got != "" {
		t.Errorf("New-Token = %q on unauthenticated request, want none", got)
	}
}

func TestSlidingTokenSkipsExpiredToken(t *testing.T) {
	mw := newSlidingTestMW(t, 120*time.Second, 7*24*time.Hour)
	r := slidingTestRouter(mw)
	now := time.Now().Unix()

	// Expired: golang-jwt v5 rejects it at parse time, so core answers with
	// the generic body code 401 (its explicit 6401 branch is only reachable
	// on the exp==now boundary) — either way the SPA's promptRelogin covers
	// both codes, and the sliding layer must neither re-sign nor disturb it.
	w := slidingGet(r, signedToken(t, mw, now-1, now-3600))
	if code := bodyCode(t, w); code != 401 {
		t.Fatalf("body code = %v, want 401", code)
	}
	if got := w.Header().Get(NewTokenHeader); got != "" {
		t.Errorf("New-Token = %q on expired token, want none", got)
	}
}
