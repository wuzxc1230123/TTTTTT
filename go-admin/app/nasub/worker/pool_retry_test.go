package worker

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/secret"
)

type poolLoader func(context.Context, *gorm.DB, *secret.Box) (*connection.Pools, error)

// emptySetRetry 是一个空集合上的重开节拍，读库与换入都记下来。
func emptySetRetry(t *testing.T, loaded *connection.Pools, err error) (poolRetrier, *int, *[]*connection.Pools) {
	t.Helper()
	loads, fills := 0, []*connection.Pools{}
	r := poolRetrier{
		live: func() *connection.Pools { return nil },
		load: poolLoader(func(context.Context, *gorm.DB, *secret.Box) (*connection.Pools, error) {
			loads++
			return loaded, err
		}),
		fill: func(p *connection.Pools) bool {
			fills = append(fills, p)
			return true
		},
	}
	return r, &loads, &fills
}

// 站点集的重开节拍。集合为空（启动时那一笔读失败，或还没配站点）时读库
// 重载，换入 runtime；集合在时只重开其中失联的站点。
func TestPoolRetryReloadsAnEmptySet(t *testing.T) {
	loaded := connection.Fixed(&connection.Pool{ID: 1})
	r, loads, fills := emptySetRetry(t, loaded, nil)
	r.once(context.Background(), nil, nil)
	if *loads != 1 {
		t.Fatalf("the empty set was read %d times, want once", *loads)
	}
	if len(*fills) != 1 || (*fills)[0] != loaded {
		t.Fatalf("filled with %v, want the loaded set", *fills)
	}
}

// 读不出来就保持为空，下一拍再读：启动时数据库没就绪留下的空集正是靠这个
// 回来，此前没有任何路径再读它。
func TestPoolRetryStaysEmptyWhenTheRowsCannotBeRead(t *testing.T) {
	r, loads, fills := emptySetRetry(t, connection.Fixed(&connection.Pool{ID: 1}), errors.New("app database is down"))
	r.once(context.Background(), nil, nil)
	if *loads != 1 {
		t.Fatalf("read %d times, want the one attempt", *loads)
	}
	if len(*fills) != 0 {
		t.Fatalf("filled with %v: a set that could not be read must not be swapped in", *fills)
	}
}

// 集合在时不重载整集：重载会把管理员正在保存的站点换成按旧行读出来的一集；
// 失联的站点逐个重开，行读不出来（这里没有表）就跳过。
func TestPoolRetryLeavesALiveSetToRetryOnce(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	live := connection.Fixed(&connection.Pool{ID: 95}, &connection.Pool{ID: 96, Reason: "连接失败"})
	r := poolRetrier{
		live: func() *connection.Pools { return live },
		load: poolLoader(func(context.Context, *gorm.DB, *secret.Box) (*connection.Pools, error) {
			t.Error("a live set must be retried in place, not reloaded")
			return nil, nil
		}),
		fill: func(*connection.Pools) bool {
			t.Error("nothing to fill: the set is live")
			return false
		},
	}
	r.once(context.Background(), db, nil)
	if live.Get(96).Reason != "连接失败" {
		t.Fatalf("the down pool = %+v, want left as it was when its row cannot be read", live.Get(96))
	}
}
