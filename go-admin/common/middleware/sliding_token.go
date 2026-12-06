package middleware

import (
	"strings"
	"time"

	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"
	"github.com/gin-gonic/gin"
	jwtlib "github.com/golang-jwt/jwt/v5"
)

// NewTokenHeader carries a re-signed token to the SPA. The frontend interceptor
// (go-admin-ui src/utils/request.ts) swaps its stored token for this value, so
// a user who keeps working never sees 6401; one who walks away expires at the
// old token's exp as usual.
const NewTokenHeader = "New-Token"

// SlidingToken wraps the whole route chain and re-issues the caller's token
// into the response once it passes its half-life.
//
// It must be registered globally (InitMiddleware), NOT per route group: global
// middleware runs ahead of every group's authMiddleware.MiddlewareFunc(), so
// by the time c.Next() returns here the group chain has finished and either
// stored the authenticated claims on the context or not. One registration
// therefore covers all ~25 groups that mount JWT auth themselves, plus every
// route that mounts none (login, captcha, static files) — those never see
// claims and fall through the claims check below.
//
// Expired tokens need no special case: core's middlewareImpl rejects them
// before setting JwtPayloadKey, so an expired caller looks like any
// unauthenticated request here and the 6401 body-code path is untouched.
func SlidingToken(mw *jwt.GinJWTMiddleware) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()

		if token := reissueToken(mw, c); token != "" {
			c.Header(NewTokenHeader, token)
		}
	}
}

// reissueToken answers a fresh token for an authenticated request that is
// past its token's half-life, or "" when the current token is fine.
//
// Two gates decide:
//
//   - Half-life (exp - now <= Timeout/2): signing on every request would burn
//     CPU on busy pages for no benefit; one renewal per token half keeps the
//     header rare while guaranteeing an active user's token never lapses.
//   - Absolute cap (now - orig_iat < MaxRefresh): sliding renewal must not
//     turn a stolen token into eternal access — the very reason the old
//     /refresh_token route was removed (issue #820). orig_iat stays fixed
//     across renewals, so past the cap no further re-issues happen and the
//     token dies at its own exp. Longest possible lifetime is therefore
//     Timeout + MaxRefresh.
//
// Claims are copied verbatim (identity, role, ...) — every claims consumer
// (nasub supplier_guard, audit) reads the context copy, not the string, so a
// byte-identical payload keeps them compatible.
func reissueToken(mw *jwt.GinJWTMiddleware, c *gin.Context) string {
	// This app signs symmetrically (AuthInit sets Key only, core defaults the
	// algorithm to HS256); a public-key setup would need privKey here, which
	// nothing in this repo configures. Skip rather than mis-sign.
	if !strings.HasPrefix(mw.SigningAlgorithm, "HS") {
		return ""
	}

	raw, ok := c.Get(jwt.JwtPayloadKey)
	if !ok {
		return "" // no auth middleware on this route, or the token was rejected
	}
	claims, ok := raw.(jwt.MapClaims)
	if !ok {
		return ""
	}

	timeoutSec := int64(mw.Timeout / time.Second)
	if timeoutSec <= 0 {
		return ""
	}
	now := mw.TimeFunc().Unix()
	exp, ok := claims.Int64("exp")
	if !ok || exp-now > timeoutSec/2 {
		return "" // still inside the first half-life
	}

	maxRefreshSec := int64(mw.MaxRefresh / time.Second)
	origIat, ok := claims.Int64("orig_iat")
	if !ok || now-origIat >= maxRefreshSec {
		return "" // past the absolute cap (or cap disabled): let it expire
	}

	newToken := jwtlib.NewWithClaims(jwtlib.GetSigningMethod(mw.SigningAlgorithm), jwtlib.MapClaims{})
	newClaims := newToken.Claims.(jwtlib.MapClaims)
	for k, v := range claims {
		newClaims[k] = v
	}
	newClaims["exp"] = now + timeoutSec
	// orig_iat rides along in the copy loop and deliberately keeps its
	// original value: resetting it would push the cap forward on every
	// renewal and make the cap unreachable (issue #820 all over again).

	signed, err := newToken.SignedString(mw.Key)
	if err != nil {
		// A signing failure must not fail the request that already succeeded.
		return ""
	}
	return signed
}
