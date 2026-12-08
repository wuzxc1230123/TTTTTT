package worker

import (
	"context"

	"gorm.io/gorm"

	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/newapi"
)

// PoolOwnership is what a pool's refresh round needs to place the rows it
// reads: the pool's created placements by their site channel id — which
// local channel each is, and the name its bill-watch row carries. One read
// (channels.PoolIndex) covers the round; the site's ids are matched against
// it, and the local ids are what the cache and snapshot writes key on.
type PoolOwnership struct {
	ids  map[int]int    // site channel id → local channel id
	name map[int]string // site channel id → channel name
	// siteIDs are the placements' site ids in the index's own order: the
	// places that walk "every placement of the pool" keep that order.
	siteIDs []int
}

// loadOwnership reads poolID's created placements. The zero value (a failed
// load the caller did not handle) matches nothing: the reads of a nil map
// answer "not ours".
func loadOwnership(ctx context.Context, orm *gorm.DB, poolID int64) (PoolOwnership, error) {
	idx, err := channels.PoolIndex(ctx, orm, poolID)
	if err != nil {
		return PoolOwnership{}, err
	}
	own := PoolOwnership{ids: make(map[int]int, len(idx)), name: make(map[int]string, len(idx)),
		siteIDs: make([]int, 0, len(idx))}
	for _, e := range idx {
		own.ids[e.NewAPIID] = e.ChannelID
		own.name[e.NewAPIID] = e.Name
		own.siteIDs = append(own.siteIDs, e.NewAPIID)
	}
	return own, nil
}

// ours keeps the site channel ids that are this system's placements, in the
// order given.
func (o PoolOwnership) ours(siteIDs []int) []int {
	var mine []int
	for _, id := range siteIDs {
		if _, ok := o.ids[id]; ok {
			mine = append(mine, id)
		}
	}
	return mine
}

// watchDisabled opens the bill watch of every row the site shows disabled:
// the last minutes of a disabled channel's spend reach the site's ledger
// late, and the settlement reads the snapshot (channels.RegisterBillCheck).
func (o PoolOwnership) watchDisabled(ctx context.Context, orm *gorm.DB, poolID int64, rows map[int]*newapi.Channel) {
	for id, c := range rows {
		if c != nil && c.Status != 1 && o.ids[id] > 0 {
			channels.RegisterBillCheck(ctx, orm, poolID, id, o.ids[id], "disabled", o.name[id])
		}
	}
}
