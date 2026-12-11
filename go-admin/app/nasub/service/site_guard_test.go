package service

import (
	"testing"
	"time"
)

// 熔断退避棘轮复位（P2，全量审计 2026-12-11）：成功一次把 openFor 归零。
// 旧口径历史抖动把退避推到 10min 封顶后永不回落——此后每次跳闸都从顶格
// 起步，偶发抖动的站点长期忍受超长停抄（出账跟着让路）。成功后的下一次
// 跳闸必须从基础 30s 重新起步。
func TestSiteGuardOpenForResetsAfterSuccess(t *testing.T) {
	resetSiteGuard()
	base := time.Unix(1_800_000_000, 0)
	// 第一次跳闸：5 连败 → 开放 30s（openUntil = base+4+30）
	for i := 0; i < 5; i++ {
		ReportSite(2, false, base.Add(time.Duration(i)*time.Second))
	}
	if AllowSite(2, base.Add(33*time.Second)) {
		t.Fatal("breaker should be open at 33s after the first trip")
	}
	halfOpen := base.Add(35 * time.Second)
	if !AllowSite(2, halfOpen) {
		t.Fatal("breaker should half-open at 35s")
	}
	ReportSite(2, true, halfOpen) // 成功：复位计数 + 棘轮归零

	// 第二次跳闸：5 连败。修复后 openUntil = halfOpen+5+30（基础步长）；
	// 棘轮不复位的话是 halfOpen+5+60。
	for i := 0; i < 5; i++ {
		ReportSite(2, false, halfOpen.Add(time.Duration(i+1)*time.Second))
	}
	if AllowSite(2, halfOpen.Add(10*time.Second)) {
		t.Fatal("breaker should be open at 10s into the second trip")
	}
	// 判别点：halfOpen+36 落在基础 30s 的开放期之外、棘轮 60s 的开放期
	// 之内——修复后必须放行
	if !AllowSite(2, halfOpen.Add(36*time.Second)) {
		t.Fatal("second trip must re-arm from the base 30s（成功复位棘轮），不是棘轮后的 60s")
	}
}

// 熔断的常规形态回归：无成功穿插时退避照旧倍增（复位改动只影响成功
// 之后的下一次跳闸）——30s → 60s 的开放窗口在各自的跳闸时刻成立。
func TestSiteGuardBackoffStillDoubles(t *testing.T) {
	resetSiteGuard()
	base := time.Unix(1_800_000_000, 0)
	now := base
	for _, want := range []time.Duration{30 * time.Second, 60 * time.Second} {
		lastFail := now
		for i := 0; i < 5; i++ {
			ReportSite(3, false, now)
			lastFail = now
			now = now.Add(time.Second)
		}
		openUntil := lastFail.Add(want)
		if AllowSite(3, openUntil.Add(-time.Second)) {
			t.Fatalf("开放期 %v 结束前一秒仍在跳闸", want)
		}
		if !AllowSite(3, openUntil) {
			t.Fatalf("开放期 %v 结束应半开放行", want)
		}
		// 半开放行后继续失败（不 report 成功），退避翻倍进入下一轮
		now = openUntil
	}
}
