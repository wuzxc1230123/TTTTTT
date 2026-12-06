package syncinfra

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// The sync guardrail conformance kit. Not a runtime component — each domain
// implements its own sync and proves it against this suite from its own
// tests. The four contracts (docs/nasub-sync-architecture.md §护栏契约):
//
//  1. 预算守恒   reads go through the shared budget; no more than the
//     configured limit passes in one window.
//  2. fence 拒写 a writer that lost the lease must not write: the gated
//     apply answers ErrLeaseLost (and must not have persisted).
//  3. 幂等重放   replaying the same upstream content writes nothing the
//     second time (hash diff / unique keys / cursors).
//  4. 静默回退界 a quiet job's interval stretches monotonically from the
//     base up to a cap; any change snaps it back to the base.
//
// A domain adopts the kit from its own _test.go:
//
//	violations := syncinfra.AuditContract(syncinfra.SyncContract{
//		Name: "channel-cache", BudgetLimit: 3, Take: ..., Apply: ..., ...
//	})
//	for _, v := range violations {
//		t.Errorf("contract %s", v)
//	}
//
// The kit never runs at runtime and knows nothing about channels, logs or
// sites — it is the enforcement half of the contract, the documentation half
// lives in the architecture doc.

// SyncContract wires one domain's sync into the conformance suite. Every
// field is a seam the domain already has (budget entry, lease-gated apply,
// idempotent write, adaptive scheduler).
type SyncContract struct {
	// Name labels the violations ("contract [channel-cache] ...").
	Name string
	// BudgetLimit is the read-call budget the fixture wires into Take.
	BudgetLimit int
	// Take consumes one budgeted read permit; false = denied.
	Take func(ctx context.Context) bool
	// Apply performs one idempotent write round against the fixture's
	// storage. The fixture must arrange round 0 to see changed upstream
	// content (so something writes) and round 1 to replay it unchanged.
	Apply func(ctx context.Context, round int) (int, error)
	// ApplyFenced performs a write round whose lease has been taken over by
	// another writer; the contract expects ErrLeaseLost, not a silent write —
	// and not some other failure: a write that broke before reaching the gate
	// proves nothing about the gate.
	ApplyFenced func(ctx context.Context) error
	// Interval answers the scheduler's next interval after a round that
	// wrote `changed` rows, given the current interval.
	Interval func(cur time.Duration, changed int) time.Duration
	// BaseInterval / MaxInterval bound Interval.
	BaseInterval time.Duration
	MaxInterval  time.Duration
	// FixedRhythm is contract four's opt-out, for a domain whose interval is
	// a configured constant (the site pass, the request-log sync): there is
	// nothing to stretch. It has to be said here — a domain that simply left
	// Interval unwired reads as untested.
	FixedRhythm bool
}

// AuditContract runs the four contracts and returns one string per violation
// (empty slice = conforming). It never panics over a nil field: a missing
// probe is reported as a violation instead. What a round persisted is the
// domain's own closure to check — the kit sees only what the seams answer.
func AuditContract(ctx context.Context, c SyncContract) []string {
	var out []string
	label := func(format string, args ...any) string {
		name := c.Name
		if name == "" {
			name = "<unnamed>"
		}
		return name + ": " + fmt.Sprintf(format, args...)
	}

	// 契约一：预算守恒。
	switch {
	case c.Take == nil:
		out = append(out, label("预算守恒未测：Take 未接线"))
	case c.BudgetLimit <= 0:
		out = append(out, label("预算守恒未测：BudgetLimit 须 >0"))
	default:
		allowed := 0
		for i := 0; i < 2*c.BudgetLimit+3; i++ {
			if c.Take(ctx) {
				allowed++
			}
		}
		if allowed > c.BudgetLimit {
			out = append(out, label("预算守恒失守：限 %d 次的窗口放行了 %d 次", c.BudgetLimit, allowed))
		}
	}

	// 契约二：fence 拒写。
	switch {
	case c.ApplyFenced == nil:
		out = append(out, label("fence 拒写未测：ApplyFenced 未接线"))
	default:
		switch err := c.ApplyFenced(ctx); {
		case errors.Is(err, ErrLeaseLost): // the gate held
		case err == nil:
			out = append(out, label("fence 拒写失守：失去租约的写没有报错"))
		default:
			out = append(out, label("fence 拒写失守：失租的写以别的原因失败（%v），不是门禁挡下的", err))
		}
	}

	// 契约三：幂等重放。
	switch {
	case c.Apply == nil:
		out = append(out, label("幂等重放未测：Apply 未接线"))
	default:
		first, err := c.Apply(ctx, 0)
		if err != nil {
			out = append(out, label("幂等重放：首轮 Apply 失败: %v", err))
		} else if first <= 0 {
			out = append(out, label("幂等重放：夹具首轮应写入变更内容，实写 %d 行", first))
		} else {
			second, err := c.Apply(ctx, 1)
			if err != nil {
				out = append(out, label("幂等重放：重放轮 Apply 失败: %v", err))
			} else if second != 0 {
				out = append(out, label("幂等重放失守：相同内容重放写入 %d 行，应为 0", second))
			}
		}
	}

	// 契约四：静默回退界。
	switch {
	case c.FixedRhythm:
		if c.Interval != nil {
			out = append(out, label("静默回退：FixedRhythm 的域不该再接 Interval（接了就按拉伸域测）"))
		}
	case c.Interval == nil:
		out = append(out, label("静默回退未测：Interval 未接线"))
	case c.BaseInterval <= 0 || c.MaxInterval <= 0:
		out = append(out, label("静默回退未测：BaseInterval/MaxInterval 须 >0"))
	default:
		cur := c.BaseInterval
		stretched := false
		for i := 0; i < 64; i++ {
			next := c.Interval(cur, 0)
			if next > c.MaxInterval {
				out = append(out, label("静默回退失守：间隔 %v 越过上限 %v", next, c.MaxInterval))
				break
			}
			if next < cur {
				out = append(out, label("静默回退失守：静默轮间隔回缩 %v→%v", cur, next))
				break
			}
			if next == cur && next == c.MaxInterval {
				stretched = true // 到顶稳定
				break
			}
			if next == cur {
				out = append(out, label("静默回退失守：静默轮间隔不再增长（停在 %v）", cur))
				break
			}
			cur = next
		}
		if !stretched && cur <= c.BaseInterval {
			out = append(out, label("静默回退失守：从基准 %v 起静默轮没有拉伸", c.BaseInterval))
		}
		if got := c.Interval(c.MaxInterval, 1); got != c.BaseInterval {
			out = append(out, label("静默回退失守：有变更应回到基准 %v，实得 %v", c.BaseInterval, got))
		}
	}
	return out
}
