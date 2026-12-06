package runtime

import (
	"bytes"
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/go-admin-team/go-admin-core/v2/sdk"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/secret"
)

// runtime 的站点集只有四个入口（Pools / Reload / FillIfEmpty / SwapPools），此前零测试。

var rtDBRun atomic.Int64

// resetRuntime 把 runtime 指到一张测试库上（nil = 应用库没接），测试结束
// 还原进程级状态。
func resetRuntime(t *testing.T, db *gorm.DB) {
	t.Helper()
	previous := sdk.Runtime.GetDbByTenant("*")
	oldBox := the.box
	sdk.Runtime.SetDbByTenant("*", db)
	t.Cleanup(func() {
		sdk.Runtime.SetDbByTenant("*", previous)
		the.pools.Store(nil)
		the.box = oldBox
	})
}

func rtBox(t *testing.T) *secret.Box {
	t.Helper()
	box, err := secret.New(bytes.Repeat([]byte{0x5a}, 32))
	if err != nil {
		t.Fatalf("secret.New: %v", err)
	}
	return box
}

func rtDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), rtDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Pool{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// FillIfEmpty 只在集合仍为空时换入：worker 的重开节拍靠它把启动时没读出来
// 的站点集带回来，而不会盖掉期间管理员保存触发的 Reload 换上的新一集。
func TestFillIfEmptySwapsOnlyWhileEmpty(t *testing.T) {
	resetRuntime(t, nil)
	first := connection.Fixed(&connection.Pool{ID: 1})
	second := connection.Fixed(&connection.Pool{ID: 1, Name: "edited"}, &connection.Pool{ID: 2})

	if swapped := FillIfEmpty(first); !swapped || Pools() != first {
		t.Fatalf("FillIfEmpty on the empty set = %v, Pools() = %v, want the set swapped in", swapped, Pools())
	}
	if FillIfEmpty(second) || Pools() != first {
		t.Fatalf("FillIfEmpty on a live set swapped %v in: a newer set owned by Reload must be left alone", Pools())
	}
}

// 最后一个站点删掉之后 Reload 必须清空集合。「尚未配置」是带原因的
// ErrUnavailable，此前用 != 认它，永远当成真失败：记一条「重载站点失败」
// 就返回，被删的站点留在内存里直到重启。
func TestReloadClearsTheSetWhenNoPoolIsStored(t *testing.T) {
	resetRuntime(t, rtDB(t))
	the.box = rtBox(t)
	the.pools.Store(connection.Fixed(&connection.Pool{ID: 1}))

	Reload(context.Background())
	if got := Pools(); got != nil {
		t.Fatalf("Pools() = %v after the last pool went away, want the empty set", got)
	}
}

// 读不出来（应用库没接）时重载保持原集不动：一次读失败不能把在用的站点
// 全部清掉。
func TestReloadKeepsTheSetWhenTheRowsCannotBeRead(t *testing.T) {
	resetRuntime(t, nil)
	the.box = rtBox(t)
	live := connection.Fixed(&connection.Pool{ID: 1, Name: "p1"})
	the.pools.Store(live)

	Reload(context.Background())
	if got := Pools(); got != live {
		t.Fatalf("Pools() = %v, want the live set kept through a failed reload", got)
	}
}

// 打不开的站点带着原因进集合，不挡其余，也不让重载整体失败。
func TestReloadCarriesTheReasonOfAPoolThatCannotOpen(t *testing.T) {
	db := rtDB(t)
	row := models.Pool{Name: "p1", BaseUrl: "https://na.example"} // 没有凭据：解不开
	if err := db.Create(&row).Error; err != nil {
		t.Fatalf("seed pool: %v", err)
	}
	resetRuntime(t, db)
	the.box = rtBox(t)
	the.pools.Store(nil)

	Reload(context.Background())
	got := Pools()
	if got == nil {
		t.Fatal("Pools() = nil: a pool that cannot open must still be in the set, with its Reason")
	}
	p := got.Get(int64(row.Id))
	if p == nil || p.Reason == "" || p.API != nil {
		t.Fatalf("pool = %+v, want no API and a Reason", p)
	}
}

// SwapPools 是 Reload 的存储步：换入并交出被换下的那一套，测试据此在站点
// 集上装自己的替身、结束时装回原样——进程级状态不留痕。
func TestSwapPoolsHandsBackTheSetItReplaced(t *testing.T) {
	resetRuntime(t, nil)
	first, second := connection.Fixed(&connection.Pool{ID: 1}), connection.Fixed(&connection.Pool{ID: 2})

	if prev := SwapPools(first); prev != nil || Pools() != first {
		t.Fatalf("swap into the empty set answered %v, Pools() = %v; want nil and the new set", prev, Pools())
	}
	if prev := SwapPools(second); prev != first || Pools() != second {
		t.Fatalf("second swap answered %v, Pools() = %v; want the first set handed back", prev, Pools())
	}
	if prev := SwapPools(nil); prev != second || Pools() != nil {
		t.Fatalf("restoring answered %v, Pools() = %v; want the second set handed back and none live", prev, Pools())
	}
}
