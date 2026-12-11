package service

import (
	"testing"
	"time"

	"go-admin/app/nasub/models"
)

func TestStateReadbackTierTransitions(t *testing.T) {
	const now = int64(1_800_000_000)
	base := models.SupplyKeyChannel{
		WantStatus: models.SupplyKeyStatusOn, CachedStatus: models.SiteChannelStatusEnabled,
		StateReadStatus: models.StateReadHealthy, StateSnapshotChangedAt: now,
	}
	if got := deriveStateReadStatus(base, now+int64(stateReadIdleAfter/time.Second)); got != models.StateReadIdle {
		t.Fatalf("enabled unchanged state after idle threshold = %q, want idle", got)
	}
	if got := deriveStateReadStatus(base, now+int64(stateReadDeepIdleAfter/time.Second)); got != models.StateReadDeepIdle {
		t.Fatalf("enabled unchanged state after deep-idle threshold = %q, want deep_idle", got)
	}

	disabled := models.SupplyKeyChannel{
		WantStatus: models.SupplyKeyStatusOff, CachedStatus: models.SiteChannelStatusDisabled,
		StateReadStatus: models.StateReadHealthy, StateSnapshotChangedAt: now,
	}
	problemAt := now + int64(stateReadProblemAfter/time.Second)
	if got := deriveStateReadStatus(disabled, problemAt); got != models.StateReadProblem {
		t.Fatalf("confirmed disabled state after five reads = %q, want problem", got)
	}
	disabled.StateReadStatus = models.StateReadProblem
	disabled.StateReadChangedAt = problemAt
	if got := deriveStateReadStatus(disabled, problemAt+int64(stateReadMoribundAfter/time.Second)); got != models.StateReadMoribund {
		t.Fatalf("problem after one hour = %q, want moribund", got)
	}
	if got := deriveStateReadStatus(disabled, now+int64(stateReadDeadAfter/time.Second)); got != models.StateReadDead {
		t.Fatalf("confirmed disabled state after one day = %q, want dead", got)
	}

	errorRow := models.SupplyKeyChannel{
		WantStatus: models.SupplyKeyStatusOn, CachedStatus: models.SiteChannelStatusAuto,
		StateReadStatus: models.StateReadHealthy, StateSnapshotChangedAt: now,
		StateReadErrorSince: now,
	}
	problemAt = now + int64(stateReadProblemAfter/time.Second)
	if got := deriveStateReadStatus(errorRow, problemAt); got != models.StateReadProblem {
		t.Fatalf("read error after five reads = %q, want problem", got)
	}
	errorRow.StateReadStatus = models.StateReadProblem
	errorRow.StateReadChangedAt = problemAt
	if got := deriveStateReadStatus(errorRow, now+int64(5*24*time.Hour/time.Second)); got != models.StateReadMoribund {
		t.Fatalf("error row after five days = %q, want moribund and never dead", got)
	}
}
