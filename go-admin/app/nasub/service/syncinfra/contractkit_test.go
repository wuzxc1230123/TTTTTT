package syncinfra

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// The kit's own proof: a reference job wired from the real guardrail pieces
// (Budget, LeaseGuard, an idempotent upsert) conforms with zero violations,
// and a job that breaks each contract is caught, one violation each.

var kitRun atomic.Int64

func kitDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), kitRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.Exec(`CREATE TABLE contract_rows (id INTEGER PRIMARY KEY, v INTEGER)`).Error; err != nil {
		t.Fatalf("create fixture table: %v", err)
	}
	if err := db.AutoMigrate(&workerLeaseRow{}); err != nil {
		t.Fatalf("migrate lease: %v", err)
	}
	return db
}

// conformingJob wires the four real guardrail pieces into a minimal sync.
func conformingJob(t *testing.T, db *gorm.DB) SyncContract {
	t.Helper()
	ctx := context.Background()
	budget := NewStrictBudget(3, time.Minute)
	lease := NewLeaseGuard(db)
	if ok, err := lease.Claim(ctx); err != nil || !ok {
		t.Fatalf("reference lease claim: ok=%v err=%v", ok, err)
	}
	// A successor steals the lease (the original writer stalled past its TTL).
	if err := db.Exec(`UPDATE nasub_worker_lease SET lease_until = ? WHERE id = 1`,
		time.Now().Add(-time.Second).Unix()).Error; err != nil {
		t.Fatalf("expire lease: %v", err)
	}
	thief := NewLeaseGuard(db)
	if ok, err := thief.Claim(ctx); err != nil || !ok {
		t.Fatalf("thief claim: ok=%v err=%v", ok, err)
	}

	return SyncContract{
		Name:        "reference",
		BudgetLimit: 3,
		Take: func(ctx context.Context) bool {
			return budget.Allow(ctx, 1, 0, 1)
		},
		Apply: func(ctx context.Context, round int) (int, error) {
			// 幂等写：同一行，OnConflict DoNothing——第二遍零写入。
			q := db.WithContext(ctx).Exec(
				`INSERT INTO contract_rows (id, v) VALUES (1, 1) ON CONFLICT DO NOTHING`)
			return int(q.RowsAffected), q.Error
		},
		ApplyFenced: func(ctx context.Context) error {
			// 失去租约的写者：fence 续约失败，按契约放弃并报错。
			if !lease.Fence(ctx) {
				return ErrLeaseLost
			}
			return nil
		},
		Interval: func(cur time.Duration, changed int) time.Duration {
			if changed > 0 {
				return time.Minute
			}
			if next := cur * 2; next <= 30*time.Minute {
				return next
			}
			return 30 * time.Minute
		},
		BaseInterval: time.Minute,
		MaxInterval:  30 * time.Minute,
	}
}

func TestContractKitReferenceJobConforms(t *testing.T) {
	violations := AuditContract(context.Background(), conformingJob(t, kitDB(t)))
	if len(violations) != 0 {
		t.Fatalf("reference job must conform, got %d violations: %v", len(violations), violations)
	}
}

func TestContractKitCatchesViolations(t *testing.T) {
	ctx := context.Background()
	violating := SyncContract{
		Name:        "careless",
		BudgetLimit: 2,
		Take: func(ctx context.Context) bool {
			return true // 无预算：永远放行
		},
		Apply: func(ctx context.Context, round int) (int, error) {
			return 1, nil // 每轮都重写：幂等失守
		},
		ApplyFenced: func(ctx context.Context) error {
			return nil // 失租后静默写：fence 失守
		},
		Interval: func(cur time.Duration, changed int) time.Duration {
			return time.Minute // 永不拉伸：静默回退失守
		},
		BaseInterval: time.Minute,
		MaxInterval:  30 * time.Minute,
	}
	violations := AuditContract(ctx, violating)
	if len(violations) < 4 {
		t.Fatalf("violating job must trip all four contracts, got %d: %v", len(violations), violations)
	}
	for _, want := range []string{"预算守恒", "fence 拒写", "幂等重放", "静默回退"} {
		found := false
		for _, v := range violations {
			if strings.Contains(v, want) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("violation %q not reported, got: %v", want, violations)
		}
	}
}

// Unwired fields must report as violations, never panic.
func TestContractKitUnwiredReportsNotPanics(t *testing.T) {
	violations := AuditContract(context.Background(), SyncContract{Name: "unwired"})
	if len(violations) != 4 {
		t.Fatalf("unwired contract must report 4 gaps, got %d: %v", len(violations), violations)
	}
}

// A fenced write that fails for another reason (the storage broke before the
// gate was ever reached) proves nothing about the gate: reported, with its
// cause, like a write that went through silently.
func TestContractKitRefusesAnUnrelatedFailure(t *testing.T) {
	c := conformingJob(t, kitDB(t))
	c.ApplyFenced = func(ctx context.Context) error { return errors.New("disk full") }
	violations := AuditContract(context.Background(), c)
	if len(violations) != 1 || !strings.Contains(violations[0], "fence 拒写失守") || !strings.Contains(violations[0], "disk full") {
		t.Fatalf("an unrelated failure of the fenced write must be reported with its cause, got: %v", violations)
	}
}

// A domain on a fixed rhythm says so: contract four is then not a gap, and
// the other three still hold. Wiring Interval on top of the declaration is
// reported — such a domain is to be measured as a stretching one.
func TestContractKitFixedRhythmIsADeclaration(t *testing.T) {
	ctx := context.Background()
	// A fresh reference job per case: its Apply writes a row the first time
	// and only the first time.
	fixedJob := func() SyncContract {
		c := conformingJob(t, kitDB(t))
		c.Name, c.Interval, c.FixedRhythm = "site-pass", nil, true
		return c
	}
	if violations := AuditContract(ctx, fixedJob()); len(violations) != 0 {
		t.Fatalf("a declared fixed rhythm must conform, got: %v", violations)
	}

	undeclared := fixedJob()
	undeclared.FixedRhythm = false
	violations := AuditContract(ctx, undeclared)
	if len(violations) != 1 || !strings.Contains(violations[0], "静默回退未测") {
		t.Fatalf("an unwired Interval without the declaration must report the gap, got: %v", violations)
	}

	both := fixedJob()
	both.Interval = func(cur time.Duration, changed int) time.Duration { return time.Minute }
	violations = AuditContract(ctx, both)
	if len(violations) != 1 || !strings.Contains(violations[0], "FixedRhythm") {
		t.Fatalf("a declared fixed rhythm with an Interval wired must be reported, got: %v", violations)
	}
}
