package channels

import "testing"

// unreachable 把两种「站点上没有它」分开说：创建失败的投放从未到达站点（处置
// 是重新上号），被站点删掉的渠道是另一回事。站点不可读、还在推送、有活投放
// 的渠道都不归它管。
func TestUnreachableTellsAFailedCreationFromADeletion(t *testing.T) {
	for name, tc := range map[string]struct {
		t    target
		want error
	}{
		"creation failed":          {target{m: Mapping{Placements: []Placement{{State: "failed"}}}}, errCreateFailed},
		"deleted on the site":      {target{m: Mapping{Placements: []Placement{{State: "created"}}}}, errGone},
		"no placement at all":      {target{}, errGone},
		"pool down, not gone":      {target{m: Mapping{Placements: []Placement{{State: "created"}}}, down: []int64{9}}, nil},
		"still pushing":            {target{m: Mapping{Placements: []Placement{{State: "pending"}}}}, nil},
		"live":                     {target{m: Mapping{Placements: []Placement{{State: "created"}}}, lives: []live{{}}}, nil},
		"failed beside a live one": {target{m: Mapping{Placements: []Placement{{State: "failed"}, {State: "created"}}}, lives: []live{{}}}, nil},
	} {
		if got := tc.t.unreachable(); got != tc.want {
			t.Errorf("%s: unreachable() = %v, want %v", name, got, tc.want)
		}
	}
}
