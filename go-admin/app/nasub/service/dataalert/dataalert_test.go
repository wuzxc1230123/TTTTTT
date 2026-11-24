package dataalert

import "testing"

// TestDroppedTolerance pins the shrink rule: any growth or equality is fine,
// a shrink below the tolerance (0.01 absolute, 0.1% relative — whichever is
// larger) is float noise, past it is a real regression.
func TestDroppedTolerance(t *testing.T) {
	cases := []struct {
		name       string
		oldV, newV float64
		want       bool
	}{
		{"growth", 100, 150, false},
		{"equal", 100, 100, false},
		{"tiny absolute noise", 0.5, 0.495, false},         // 0.005 < 0.01
		{"past absolute floor", 0.5, 0.48, true},           // 0.02 > 0.01
		{"tiny relative noise", 1_000_000, 999_500, false}, // 0.05% < 0.1%
		{"past relative floor", 1_000_000, 998_000, true},  // 0.2% > 0.1%
		{"drop to zero", 100, 0, true},
		{"zero baseline", 0, 0, false},
	}
	for _, c := range cases {
		if got := Dropped(c.oldV, c.newV); got != c.want {
			t.Errorf("%s: Dropped(%v, %v) = %v, want %v", c.name, c.oldV, c.newV, got, c.want)
		}
	}
}
