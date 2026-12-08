package connection

import "testing"

// 站点集未装载时（启动读库失败、重试轮接手之前）runtime.Pools() 为 nil：读它
// 的请求此前死在 nil 解引用上——模板保存走到「站点是否在线」那一步就是一个
// （service.Templates.validate）。四个读法对 nil 一律答「没有」，与读到的空集
// 同一个意思。
func TestAPoolSetThatWasNeverLoadedReadsAsEmpty(t *testing.T) {
	var none *Pools
	if none.Get(1) != nil || none.Home() != nil || none.List() != nil {
		t.Fatal("a set that was never loaded must read as empty, not panic")
	}
	none.RefreshQuotaPerUnit(1, 500000) // nothing to refresh: must not panic

	set := Fixed(&Pool{ID: 2, QuotaPerUnit: 1}, &Pool{ID: 1})
	set.RefreshQuotaPerUnit(2, 9)
	if set.Get(2).QuotaPerUnit != 9 || set.Get(1).QuotaPerUnit != 0 || set.Get(3) != nil {
		t.Fatalf("a loaded set: pool 2 = %+v, pool 1 = %+v, pool 3 = %v", set.Get(2), set.Get(1), set.Get(3))
	}
	if set.Home() == nil || set.Home().ID != 2 || len(set.List()) != 2 {
		t.Fatalf("a loaded set: home = %v, %d pools", set.Home(), len(set.List()))
	}
}
