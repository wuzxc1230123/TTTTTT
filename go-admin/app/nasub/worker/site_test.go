package worker

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/syncinfra"
)

// unitAPI 只答站点状态里的额度单位（probeSitePool 用到的唯一接口）。
type unitAPI struct {
	newapi.PoolAPI
	unit float64
}

func (f *unitAPI) Status(ctx context.Context) (float64, error) { return f.unit, nil }

var siteDBRun atomic.Int64

// 站点轮写额度单位：写门禁跑在写自己的事务上（续约与写入一起落），租约
// 被顶替后一个字都不写。
func TestSitePassWritesTheUnitUnderTheLease(t *testing.T) {
	ctx := context.Background()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), siteDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Pool{}, &models.WorkerLease{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	row := models.Pool{Name: "p", BaseUrl: "https://na.example", QuotaPerUnit: 1}
	if err := db.Create(&row).Error; err != nil {
		t.Fatalf("seed pool: %v", err)
	}
	var renewInTx atomic.Int64
	if err := db.Callback().Raw().After("gorm:raw").Register("test:lease_renewals", func(s *gorm.DB) {
		if !strings.Contains(s.Statement.SQL.String(), "nasub_worker_lease") {
			return
		}
		if _, inTx := s.Statement.ConnPool.(gorm.TxCommitter); inTx {
			renewInTx.Add(1)
		}
	}); err != nil {
		t.Fatalf("register the spy: %v", err)
	}

	budget, egress := syncinfra.NewStrictBudget(5, time.Hour), syncinfra.NewEgressPool(nil)
	holder := syncinfra.NewLeaseGuard(db)
	if ok, err := holder.Claim(ctx); err != nil || !ok {
		t.Fatalf("claim: ok=%v err=%v", ok, err)
	}
	unitOf := func(id int) float64 {
		t.Helper()
		var got models.Pool
		if err := db.First(&got, "id = ?", id).Error; err != nil {
			t.Fatalf("reload pool: %v", err)
		}
		return got.QuotaPerUnit
	}

	// 持有租约：单位落库，站点集里的这一台同步换新（换的是集里的指针，
	// 不是传入的那个结构）。
	pool := &connection.Pool{ID: int64(row.Id), QuotaPerUnit: 1, API: &unitAPI{unit: 500000}}
	set := connection.Fixed(pool)
	probeSitePool(ctx, db, holder, budget, egress, set, pool, row)
	if unitOf(row.Id) != 500000 || set.Get(int64(row.Id)).QuotaPerUnit != 500000 {
		t.Fatalf("unit = %d in the row, %v in the set, want 500000 in both", int64(unitOf(row.Id)), set.Get(int64(row.Id)).QuotaPerUnit)
	}
	if renewInTx.Load() != 1 {
		t.Fatalf("the lease was renewed %d times inside the write's transaction, want once — outside it, the renewal and the write do not land together", renewInTx.Load())
	}

	// 租约被顶替（另一个守卫没认领到）：不写。
	row.QuotaPerUnit = 500000
	pool = &connection.Pool{ID: int64(row.Id), QuotaPerUnit: 500000, API: &unitAPI{unit: 42}}
	probeSitePool(ctx, db, syncinfra.NewLeaseGuard(db), budget, egress, set, pool, row)
	if unitOf(row.Id) != 500000 {
		t.Fatalf("unit = %d in the row after a demoted writer's pass, want it left alone", int64(unitOf(row.Id)))
	}
}
