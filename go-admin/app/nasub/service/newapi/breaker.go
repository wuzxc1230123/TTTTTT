package newapi

import (
	"errors"
	"log"
	"os"
	"sync"
	"time"

	"github.com/alibaba/sentinel-golang/api"
	"github.com/alibaba/sentinel-golang/core/base"
	"github.com/alibaba/sentinel-golang/core/circuitbreaker"
)

// The upstream circuit breaker's shape: half of a 30s window failing (with at
// least 20 requests) opens the breaker for 30s, then three probes decide
// whether to close it again. The dependency was already in go.mod; this makes
// client.call's sustained-failure modes (site down, sustained 429s, timeouts)
// stop burning the read budget on a dead site and back off in one place.
const (
	breakerStatWindow   = 30 * time.Second
	breakerMinRequests  = 20
	breakerErrorRatio   = 0.5
	breakerRetryTimeout = 30 * time.Second
	breakerProbeNum     = 3
)

// BreakerEnvOff is the escape hatch: NASUB_BREAKER=off disables the breaker
// entirely (unit tests hit httptest servers with deliberate error paths and
// must not trip a process-wide breaker across cases).
const BreakerEnvOff = "NASUB_BREAKER"

// BreakerOpenError answers a call the breaker blocked: the pool's recent
// calls failed over threshold, and the request never left the process.
type BreakerOpenError struct {
	Resource string
}

func (e *BreakerOpenError) Error() string {
	return "new-api circuit breaker open (recent calls failing): " + e.Resource
}

var (
	breakerOnce  sync.Once
	breakerReady bool
	breakerRules sync.Map // resource -> rule loaded
)

func initBreaker() {
	breakerOnce.Do(func() {
		if os.Getenv(BreakerEnvOff) == "off" {
			return
		}
		if err := api.InitDefault(); err != nil {
			log.Printf("new-api: 熔断器初始化失败，跳过（请求不过熔断）: %v", err)
			return
		}
		breakerReady = true
	})
}

// breakerResource is one pool's breaker name: the base URL is unique per pool
// (nasub_pool.base_url uniqueIndex), so it scopes the failure domain exactly.
func (c *Client) breakerResource() string {
	return "nasub:upstream:" + c.base
}

// breakerEnter returns the sentinel entry for one upstream call (nil, nil
// when the breaker is disabled), loading the resource's rule on first use.
// A non-nil error means the breaker is open: the caller must not send.
func (c *Client) breakerEnter() (*base.SentinelEntry, error) {
	initBreaker()
	if !breakerReady {
		return nil, nil
	}
	res := c.breakerResource()
	if _, loaded := breakerRules.LoadOrStore(res, true); !loaded {
		rules := []*circuitbreaker.Rule{{
			Resource:                     res,
			Strategy:                     circuitbreaker.ErrorRatio,
			Threshold:                    breakerErrorRatio,
			StatIntervalMs:               uint32(breakerStatWindow.Milliseconds()),
			StatSlidingWindowBucketCount: 6,
			MinRequestAmount:             breakerMinRequests,
			RetryTimeoutMs:               uint32(breakerRetryTimeout.Milliseconds()),
			ProbeNum:                     breakerProbeNum,
		}}
		if _, err := circuitbreaker.LoadRulesOfResource(res, rules); err != nil {
			log.Printf("new-api: 熔断规则加载失败 %s: %v（该站点暂不过熔断）", res, err)
		}
	}
	e, blk := api.Entry(res)
	if blk != nil {
		return nil, &BreakerOpenError{Resource: res}
	}
	return e, nil
}

// breakerTrace counts a failed call toward the breaker — except business
// refusals (Rejected): upstream answered "no" in new-api's own words, the
// site is up; a PAT without scope or a bad request is ours to fix and must
// not read as an outage.
func breakerTrace(e *base.SentinelEntry, err error) {
	if e == nil || err == nil {
		return
	}
	var rej *Rejected
	if errors.As(err, &rej) {
		return
	}
	api.TraceError(e, err)
}
