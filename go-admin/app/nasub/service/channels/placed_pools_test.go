package channels

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/go-admin-team/go-admin-core/v2/sdk"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/connection"
)

// 方案决策点 D2：供应商读到的站点面收窄到自己渠道所在的站点——渠道列表的
// 站点筛选（PoolNames）与首页看板（apis 侧 SupplierSites → board.View）同
// 一个口径。这里钉的是口径本身：谁算「在」，谁不算。

var placedDBRun atomic.Int64

func placedDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), placedDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Channel{}, &models.ChannelPlacement{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// seedPlaced lays out one channel per row of the table; the owner says whose
// channel it is, the rest how that channel sits (or does not sit) on a site.
type seedPlaced struct {
	owner   int
	channel int
	pool    int64
	gone    bool // the channel is soft-deleted
	dropped bool // the placement is soft-deleted
	parked  bool // the placement is parked (abandoned) but not deleted
}

func seedPlacedRows(t *testing.T, db *gorm.DB, rows ...seedPlaced) {
	t.Helper()
	// 软删标记走裸 UPDATE：DeletedAt 是 soft_delete 插件类型，字面量赋值绕路；
	// sqlite 把零值写成 NULL，而自动条件是 deleted_at = 0——活着的行也要补 0。
	mark := func(table, key string, id, deletedAt int64) {
		q := fmt.Sprintf("UPDATE %s SET deleted_at = ? WHERE %s = ?", table, key)
		if err := db.Exec(q, deletedAt, id).Error; err != nil {
			t.Fatalf("mark %s %d: %v", table, id, err)
		}
	}
	deleted := func(gone bool) int64 {
		if gone {
			return time.Now().UnixMilli()
		}
		return 0
	}
	for _, r := range rows {
		c := models.Channel{OwnerUserId: r.owner, AdminId: 1, Label: "标识", Name: fmt.Sprintf("c%d", r.channel)}
		c.Id = r.channel
		if err := db.Create(&c).Error; err != nil {
			t.Fatalf("seed channel %d: %v", r.channel, err)
		}
		p := models.ChannelPlacement{ChannelId: r.channel, PoolId: r.pool, State: models.PlacementCreated, Abandoned: r.parked}
		if err := db.Create(&p).Error; err != nil {
			t.Fatalf("seed placement %d/%d: %v", r.channel, r.pool, err)
		}
		mark("nasub_channel", "id", int64(r.channel), deleted(r.gone))
		mark("nasub_channel_placement", "channel_id", int64(r.channel), deleted(r.dropped))
	}
}

func poolIDs(set map[int64]struct{}) []int64 {
	out := []int64{}
	for id := range set {
		out = append(out, id)
	}
	return out
}

func samePools(a, b map[int64]struct{}) bool {
	if len(a) != len(b) {
		return false
	}
	for id := range a {
		if _, ok := b[id]; !ok {
			return false
		}
	}
	return true
}

// The site a supplier may see is the site one of their live channels sits on:
// parked placements still count (the channel did not leave the site), deleted
// placements and deleted channels do not. An unrestricted filter reads every
// owner's channels.
func TestPlacedPoolIDsIsWhereTheScopedChannelsSit(t *testing.T) {
	db := placedDB(t)
	seedPlacedRows(t, db,
		seedPlaced{owner: 7, channel: 101, pool: 1},
		seedPlaced{owner: 7, channel: 102, pool: 2},
		seedPlaced{owner: 7, channel: 103, pool: 3, dropped: true},
		seedPlaced{owner: 7, channel: 104, pool: 4, parked: true},
		seedPlaced{owner: 7, channel: 105, pool: 5, gone: true},
		seedPlaced{owner: 8, channel: 106, pool: 6},
	)
	ctx := context.Background()

	own, err := PlacedPoolIDs(ctx, db, Filter{UserID: 7})
	if err != nil {
		t.Fatalf("own: %v", err)
	}
	if !samePools(own, map[int64]struct{}{1: {}, 2: {}, 4: {}}) {
		t.Fatalf("owner 7 reads sites %v, want [1 2 4]（已删投放 3、已删渠道 5 不算，停泊投放 4 算）", poolIDs(own))
	}

	// A family (a master agent's sub-suppliers) reads as one owner set.
	family, err := PlacedPoolIDs(ctx, db, Filter{UserIDs: []int64{7, 8}})
	if err != nil {
		t.Fatalf("family: %v", err)
	}
	if !samePools(family, map[int64]struct{}{1: {}, 2: {}, 4: {}, 6: {}}) {
		t.Fatalf("family reads sites %v, want [1 2 4 6]", poolIDs(family))
	}

	// A deleted channel is out of the ordinary read, in when asked for.
	all, err := PlacedPoolIDs(ctx, db, Filter{})
	if err != nil {
		t.Fatalf("all: %v", err)
	}
	if !samePools(all, map[int64]struct{}{1: {}, 2: {}, 4: {}, 6: {}}) {
		t.Fatalf("unrestricted reads sites %v, want [1 2 4 6]", poolIDs(all))
	}
	withGone, err := PlacedPoolIDs(ctx, db, Filter{IncludeDeleted: true})
	if err != nil {
		t.Fatalf("with deleted: %v", err)
	}
	if !samePools(withGone, map[int64]struct{}{1: {}, 2: {}, 4: {}, 5: {}, 6: {}}) {
		t.Fatalf("IncludeDeleted reads sites %v, want [1 2 4 5 6]", poolIDs(withGone))
	}

	// No channel at all: an empty answer, not an error.
	none, err := PlacedPoolIDs(ctx, db, Filter{UserID: 99})
	if err != nil || len(none) != 0 {
		t.Fatalf("owner without channels: %v, %v", none, err)
	}
}

// Admins are not narrowed (nil = no narrowing). A supplier's scope that came
// back empty must read as no sites: the zero filter means "every channel",
// which handed to the board would show the whole platform.
func TestSupplierSitesNarrowsSuppliersAndFailsClosed(t *testing.T) {
	db := placedDB(t)
	seedPlacedRows(t, db,
		seedPlaced{owner: 7, channel: 101, pool: 1},
		seedPlaced{owner: 8, channel: 106, pool: 6},
	)
	ctx := context.Background()

	for name, c := range map[string]Caller{
		"full-data admin": {UserID: 1, AllData: true},
		"scoped admin":    {UserID: 2},
	} {
		got, err := SupplierSites(ctx, db, c)
		if err != nil || got != nil {
			t.Fatalf("%s: narrowing = %v, %v, want nil (not narrowed)", name, got, err)
		}
	}

	own, err := SupplierSites(ctx, db, Caller{UserID: 7, Supplier: true})
	if err != nil || !samePools(own, map[int64]struct{}{1: {}}) {
		t.Fatalf("supplier 7 reads sites %v, %v, want [1]", own, err)
	}
	family, err := SupplierSites(ctx, db, Caller{UserID: 7, Supplier: true, FamilyUserIDs: []int64{7, 8}})
	if err != nil || !samePools(family, map[int64]struct{}{1: {}, 6: {}}) {
		t.Fatalf("master agent reads sites %v, %v, want [1 6]", family, err)
	}

	empty, err := SupplierSites(ctx, db, Caller{Supplier: true})
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("a supplier whose scope resolved to nothing reads %v, %v, want an empty set (never nil)", empty, err)
	}
}

// pool-names is the channel list's site filter: a supplier gets only the
// sites their own channels sit on, admins every site. Before D2 the endpoint
// handed any supplier the platform's whole site list.
func TestPoolNamesGivesASupplierOnlyTheirOwnSites(t *testing.T) {
	db := placedDB(t)
	seedPlacedRows(t, db,
		seedPlaced{owner: 7, channel: 101, pool: 1},
		seedPlaced{owner: 7, channel: 102, pool: 3, parked: true},
		seedPlaced{owner: 8, channel: 106, pool: 2},
	)
	previousDB := sdk.Runtime.GetDbByTenant("*")
	sdk.Runtime.SetDbByTenant("*", db)
	t.Cleanup(func() { sdk.Runtime.SetDbByTenant("*", previousDB) })

	previousPools := runtime.SwapPools(connection.Fixed(
		&connection.Pool{ID: 1, Name: "一号站", AcceptNew: true},
		&connection.Pool{ID: 2, Name: "二号站", AcceptNew: true},
		&connection.Pool{ID: 3, Name: "三号站", AcceptNew: false},
		&connection.Pool{ID: 4, Name: "四号站", AcceptNew: true},
	))
	t.Cleanup(func() { runtime.SwapPools(previousPools) })

	ctx := context.Background()
	svc := Service{}

	got, err := svc.PoolNames(ctx, Caller{UserID: 7, Supplier: true})
	if err != nil {
		t.Fatalf("supplier: %v", err)
	}
	if len(got) != 2 || got[0]["id"] != int64(1) || got[1]["id"] != int64(3) {
		t.Fatalf("supplier reads %v, want sites 1 and 3 only（二号站是别人的渠道，四号站没人投放）", got)
	}
	// A site's flags travel unchanged with the row it narrows to.
	if got[1]["name"] != "三号站" || got[1]["accept_new"] != false || got[1]["enabled"] != true {
		t.Fatalf("site 3 row = %v, want its name with accept_new=false, enabled=true", got[1])
	}

	for name, c := range map[string]Caller{
		"full-data admin": {UserID: 1, AllData: true},
		"scoped admin":    {UserID: 2},
	} {
		all, err := svc.PoolNames(ctx, c)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(all) != 4 {
			t.Fatalf("%s reads %d sites, want all 4", name, len(all))
		}
	}
}
