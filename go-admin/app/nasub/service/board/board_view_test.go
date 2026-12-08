package board

import (
	"testing"
)

// 方案决策点 D2：供应商的看板只出自己渠道所在的站点，合计也只算这些站点；
// 平台合计（every site）不是他们的读数。站点行本身保持全站口径（看板没有
// 供应商切面）， narrowed 的是「哪些站点」而不是「站点上的数字」。

func viewSites(pkg *Package) []int64 {
	out := []int64{}
	for _, s := range pkg.Sites {
		out = append(out, s.PoolID)
	}
	return out
}

func intsEqual(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func siteRow(id int64, up, stale bool, requests int64, usd float64) SiteBoard {
	return SiteBoard{PoolID: id, Name: "站", Up: up, Stale: stale, Requests: requests,
		Tokens: requests * 10, QuotaUsd: usd, Rpm: requests / 60, Tpm: requests * 5, OnlineAccounts: 1}
}

func upSitesOf(t Totals) (int64, int64, float64, int64, int64, int) {
	return t.Requests, t.Tokens, t.QuotaUsd, t.Rpm, t.Tpm, t.OnlineAccounts
}

// The stored package is shared by every reader on a replica: View must copy,
// never edit in place — a supplier's narrowing must not trim the platform's
// own copy of the sites list.
func TestViewNarrowsToTheAllowedSitesAndSumsOnlyThose(t *testing.T) {
	pkg := &Package{GeneratedAt: 7, WindowHours: 48, Sites: []SiteBoard{
		siteRow(1, true, false, 100, 1.5),
		siteRow(2, true, false, 200, 2.5),
		siteRow(3, false, false, 300, 3.5), // down: 平台合计也不算它
		siteRow(4, true, true, 400, 4.5),   // stale: 保留行，合计不算
	}, Totals: Totals{Requests: 300, Tokens: 3000, QuotaUsd: 4, Rpm: 5, Tpm: 50, OnlineAccounts: 2}}
	allowed := map[int64]struct{}{2: {}, 3: {}, 4: {}}

	view := View(pkg, allowed)

	if !intsEqual(viewSites(view), []int64{2, 3, 4}) {
		t.Fatalf("narrowed view holds sites %v, want [2 3 4]", viewSites(view))
	}
	req, tok, usd, rpm, tpm, online := upSitesOf(view.Totals)
	if req != 200 || tok != 2000 || usd != 2.5 || rpm != 3 || tpm != 1000 || online != 1 {
		t.Fatalf("narrowed totals = requests %d tokens %d usd %v rpm %d tpm %d online %d, want site 2 alone（3 掉线、4 停摆都不算）",
			req, tok, usd, rpm, tpm, online)
	}
	// generated_at / window_hours 随视图走，前端轮询版本不变。
	if view.GeneratedAt != 7 || view.WindowHours != 48 {
		t.Fatalf("view lost its stamps: generated_at=%d window=%d", view.GeneratedAt, view.WindowHours)
	}

	// 原包不动：平台合计与站点清单保持 worker 写下的样子。
	if !intsEqual(viewSites(pkg), []int64{1, 2, 3, 4}) {
		t.Fatalf("View mutated the stored package's sites: %v", viewSites(pkg))
	}
	req, tok, usd, _, _, online = upSitesOf(pkg.Totals)
	if req != 300 || tok != 3000 || usd != 4 || online != 2 {
		t.Fatalf("View mutated the stored package's totals: requests %d tokens %d usd %v online %d", req, tok, usd, online)
	}
}

// allowed nil = 未收窄的读者（管理员）：原包原样返回——不是副本，也不该是。
func TestViewLeavesUnnarrowedReadersAlone(t *testing.T) {
	pkg := &Package{GeneratedAt: 7, Sites: []SiteBoard{siteRow(1, true, false, 100, 1)}}
	if got := View(pkg, nil); got != pkg {
		t.Fatalf("a nil allowed set must return the package itself, got a different value")
	}
	if got := View(nil, map[int64]struct{}{1: {}}); got != nil {
		t.Fatalf("View of no package = %v, want nil", got)
	}
}

// A supplier whose scope resolved to nothing: an empty sites list, zero
// totals — never the platform's package.
func TestViewOfNoSitesIsEmptyNotThePlatform(t *testing.T) {
	pkg := &Package{GeneratedAt: 7, Sites: []SiteBoard{siteRow(1, true, false, 100, 1)},
		Totals: Totals{Requests: 100, Tokens: 1000, QuotaUsd: 1, Rpm: 1, Tpm: 10, OnlineAccounts: 1}}

	view := View(pkg, map[int64]struct{}{})
	if len(view.Sites) != 0 {
		t.Fatalf("a supplier with no placements reads %d sites, want an empty list", len(view.Sites))
	}
	req, tok, usd, rpm, tpm, online := upSitesOf(view.Totals)
	if req != 0 || tok != 0 || usd != 0 || rpm != 0 || tpm != 0 || online != 0 {
		t.Fatalf("a supplier with no placements reads totals %+v, want all zero", view.Totals)
	}
}

// TotalsOf 是平台合计与供应商视图共同的加法：只有 up 且未停摆的站点计入。
func TestTotalsOfSumsUpAndFreshSitesOnly(t *testing.T) {
	got := TotalsOf([]SiteBoard{
		siteRow(1, true, false, 100, 1.5),
		siteRow(2, false, false, 200, 2),
		siteRow(3, true, true, 300, 3),
	})
	req, tok, usd, rpm, tpm, online := upSitesOf(got)
	if req != 100 || tok != 1000 || usd != 1.5 || rpm != 1 || tpm != 500 || online != 1 {
		t.Fatalf("totals = %v, want site 1 alone", got)
	}
	if got.QuotaUsd != 1.5 {
		t.Fatalf("quota_usd = %v, want 1.5 (quantize6 of the sum)", got.QuotaUsd)
	}
}

// The scope stamp names the site set: a supplier's board version only moves
// with the platform's data; their site set moves with their channels. Both
// have to match for an unchanged answer.
func TestScopeStampAndSettled(t *testing.T) {
	if got := ScopeStamp(map[int64]struct{}{3: {}, 1: {}, 20: {}}); got != "1,3,20" {
		t.Fatalf("ScopeStamp = %q, want \"1,3,20\" (sorted, comma-joined)", got)
	}
	if got := ScopeStamp(map[int64]struct{}{}); got != "" {
		t.Fatalf("ScopeStamp of an empty set = %q, want \"\"", got)
	}

	pkg := &Package{GeneratedAt: 7, Sites: []SiteBoard{siteRow(1, true, false, 100, 1)}}
	cases := []struct {
		name     string
		version  string
		hasScope string
		pkg      *Package
		scope    string
		settled  bool
	}{
		{"same version and scope", "7", "1", pkg, "1", true},
		{"same version, no scope", "7", "", pkg, "", true},
		{"scope moved (a channel reached another site)", "7", "1,2", pkg, "1", false},
		{"package moved", "6", "1", pkg, "1", false},
		{"version not a number", "x", "1", pkg, "1", false},
		{"no package", "7", "", nil, "", false},
	}
	for _, tc := range cases {
		if got := Settled(tc.version, tc.hasScope, tc.pkg, tc.scope); got != tc.settled {
			t.Fatalf("%s: Settled = %v, want %v", tc.name, got, tc.settled)
		}
	}
}
