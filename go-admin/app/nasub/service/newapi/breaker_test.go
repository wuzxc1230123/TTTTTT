package newapi

import (
	"errors"
	"os"
	"testing"
)

// The breaker must stay off in this package's tests: they deliberately drive
// error paths, and a process-wide breaker tripping mid-package would flake
// every case after it. With the env guard off, breakerEnter answers (nil, nil)
// and calls pass straight through — that contract is what this file pins.
func TestMain(m *testing.M) {
	os.Setenv(BreakerEnvOff, "off")
	code := m.Run()
	os.Unsetenv(BreakerEnvOff)
	os.Exit(code)
}

func TestBreakerDisabledByEnv(t *testing.T) {
	c := NewClient("http://breaker-off.example", "pat")
	entry, err := c.breakerEnter()
	if err != nil {
		t.Fatalf("breaker must be off under %s=off, got err %v", BreakerEnvOff, err)
	}
	if entry != nil {
		t.Fatalf("breaker must be off under %s=off, got an entry", BreakerEnvOff)
	}
}

func TestBreakerTraceNilEntryNoop(t *testing.T) {
	// A disabled breaker hands call() a nil entry; tracing must be a no-op
	// for both shapes of failure (business refusal, transport error).
	breakerTrace(nil, &Rejected{Message: "no scope"})
	breakerTrace(nil, errors.New("transport exploded"))
}
