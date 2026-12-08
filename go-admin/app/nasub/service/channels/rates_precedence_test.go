package channels

import (
	"testing"

	"go-admin/app/nasub/models"
)

// The settle-rate precedence is written once (approvedRate) and read from two
// sides: the bills (RateIndex.Of) and the lists (EffectiveRates). These pin
// it from the list's side, where no database is needed — and check that both
// sides still answer alike, which is the whole point of sharing it.

func TestAChannelsRateGoesByItsBatchGroupThenItsTemplatesFirstEnabledOne(t *testing.T) {
	rc := rateContext{
		tplGroups:   map[int64][]int{7: {3, 4}, 8: {9}}, // 9 is not an enabled group
		supplyGroup: map[int]int{42: 4, 43: 0},          // batch 43 carries no group
		groupRate:   map[int]float64{3: 0.8, 4: 0.9},
		approved:    map[[2]int]float64{},
	}
	seven, eight := int64(7), int64(8)
	cases := map[string]struct {
		m    Mapping
		want float64
	}{
		"the batch's group wins over the template's":               {Mapping{SupplyID: 42, TemplateID: &seven}, 0.9},
		"a batch without a group falls back to the template":       {Mapping{SupplyID: 43, TemplateID: &seven}, 0.8},
		"a row from before batches goes by its template":           {Mapping{TemplateID: &seven}, 0.8},
		"the template's first ENABLED bound group is the fallback": {Mapping{TemplateID: &seven}, 0.8},
		"a template whose bound groups are all disabled":           {Mapping{TemplateID: &eight}, 1},
		"neither batch nor template":                               {Mapping{}, 1},
	}
	for name, c := range cases {
		if got := rc.of(c.m); got != c.want {
			t.Errorf("%s: rate = %v, want %v", name, got, c.want)
		}
	}
}

func TestTheOwnersOwnApprovedRateBeatsItsMastersWhichBeatsTheGroups(t *testing.T) {
	inBatch := Mapping{SupplyID: 42, OwnerUserID: 5, AdminID: 9}
	selfUploaded := Mapping{SupplyID: 42, OwnerUserID: 5, AdminID: 5}
	list := func(approved map[[2]int]float64) rateContext {
		return rateContext{supplyGroup: map[int]int{42: 3}, groupRate: map[int]float64{3: 0.8}, approved: approved}
	}
	cases := map[string]struct {
		m    Mapping
		rc   rateContext
		want float64
	}{
		"nobody applied: the group's rate":                 {inBatch, list(nil), 0.8},
		"the owner's own application":                      {inBatch, list(map[[2]int]float64{{5, 3}: 0.5}), 0.5},
		"the master agent's application covers the family": {inBatch, list(map[[2]int]float64{{9, 3}: 0.6}), 0.6},
		"the owner's own beats its master's":               {inBatch, list(map[[2]int]float64{{9, 3}: 0.6, {5, 3}: 0.5}), 0.5},
		"another family's application does not reach it":   {inBatch, list(map[[2]int]float64{{11, 3}: 0.1}), 0.8},
		"a zero application is no application":             {inBatch, list(map[[2]int]float64{{5, 3}: 0}), 0.8},
		"the master's application when the owner is its own master is not looked up twice": {
			selfUploaded, list(map[[2]int]float64{{5, 3}: 0.5}), 0.5},
	}
	for name, c := range cases {
		if got := c.rc.of(c.m); got != c.want {
			t.Errorf("%s: rate = %v, want %v", name, got, c.want)
		}
	}

	// 停用分组 = 未分组：面价 1，其上的申请折扣一并失效
	disabled := rateContext{supplyGroup: map[int]int{42: 3}, approved: map[[2]int]float64{{5, 3}: 0.5}}
	if got := disabled.of(inBatch); got != 1 {
		t.Errorf("a disabled group priced at %v, want the face rate 1", got)
	}

	// Both sides, one answer: the bill's index and the list's context resolve
	// each row alike.
	index := func(approved map[[2]int]float64) *RateIndex {
		return &RateIndex{groups: map[int]models.ChannelGroup{3: {Id: 3, Name: "g", SettleRate: 0.8}}, approved: approved}
	}
	for name, c := range cases {
		bill, groupName := index(c.rc.approved).Of(int(c.m.OwnerUserID), int(c.m.AdminID), 3)
		if bill != c.want || groupName != "g" {
			t.Errorf("%s: the bill prices it at %v (%s), the list at %v", name, bill, groupName, c.want)
		}
	}
}
