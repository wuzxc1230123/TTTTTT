package channels

import (
	"context"
	"testing"

	jwtsdk "github.com/go-admin-team/go-admin-core/v2/sdk"

	"go-admin/app/nasub/models"
)

// LIKE 的入参按字面匹配：名称里的 % 与 _ 不是通配符。此前渠道列表的关键字与
// 归属、异常台账的两处名称筛选都是裸拼 "%"+入参+"%"——输入 "_" 命中一切单
// 字符位、"%" 命中全部，筛选形同虚设（上传主表早已走 EscapeLike）。
func TestListFiltersTakeWildcardsInTheKeywordAsLiteral(t *testing.T) {
	db := anomalyDB(t)
	if err := db.AutoMigrate(&models.ChannelPlacement{}); err != nil {
		t.Fatalf("migrate placements: %v", err)
	}
	ctx := context.Background()
	if err := db.Exec(`INSERT INTO sys_user (user_id, username) VALUES (7, 'gys_a'), (8, 'gysxa')`).Error; err != nil {
		t.Fatal(err)
	}
	batch := models.Supply{Label: "batch_2026"}
	plain := models.Supply{Label: "batchx2026"}
	for _, s := range []*models.Supply{&batch, &plain} {
		if err := db.Create(s).Error; err != nil {
			t.Fatalf("seed supply %s: %v", s.Label, err)
		}
	}
	chs := []models.Channel{
		{Name: "name_1", SupplyId: &batch.Id, OwnerUserId: 7, AdminId: 7},
		{Name: "namex1", SupplyId: &plain.Id, OwnerUserId: 8, AdminId: 8},
	}
	for i := range chs {
		if err := db.Create(&chs[i]).Error; err != nil {
			t.Fatalf("seed channel %s: %v", chs[i].Name, err)
		}
	}
	anoms := []models.ChannelAnomaly{
		{ChannelId: chs[0].Id, PoolId: 9, Kind: AnomalyQuotaDrop, Fingerprint: "l1", ChannelName: "name_1", OwnerUserId: 7, AdminId: 7, Detail: "{}"},
		{ChannelId: chs[1].Id, PoolId: 9, Kind: AnomalyQuotaDrop, Fingerprint: "l2", ChannelName: "namex1", OwnerUserId: 7, AdminId: 7, Detail: "{}"},
	}
	for i := range anoms {
		if err := db.Create(&anoms[i]).Error; err != nil {
			t.Fatalf("seed anomaly %d: %v", i, err)
		}
	}
	previous := jwtsdk.Runtime.GetDbByTenant("*")
	jwtsdk.Runtime.SetDbByTenant("*", db)
	t.Cleanup(func() { jwtsdk.Runtime.SetDbByTenant("*", previous) })

	// 渠道列表：关键字（渠道名与批次名）、归属。
	listed := func(f Filter) int {
		t.Helper()
		ms, err := Mappings(ctx, db, f)
		if err != nil {
			t.Fatalf("list %+v: %v", f, err)
		}
		return len(ms)
	}
	if n := listed(Filter{Name: "name_1"}); n != 1 {
		t.Fatalf("keyword name_1 listed %d channels, want the one whose name has the underscore", n)
	}
	if n := listed(Filter{Name: "name_"}); n != 1 {
		t.Fatalf("keyword name_ listed %d channels, want 1 — the underscore is literal, it must not match namex1", n)
	}
	if n := listed(Filter{Name: "batch_"}); n != 1 {
		t.Fatalf("batch keyword batch_ listed %d channels, want 1", n)
	}
	if n := listed(Filter{OwnerLike: "gys_"}); n != 1 {
		t.Fatalf("owner gys_ listed %d channels, want 1", n)
	}
	if n := listed(Filter{Name: "%"}); n != 0 {
		t.Fatalf("keyword %% listed %d channels, want none — a bare %% matches no name", n)
	}
	if n := listed(Filter{Name: "name%"}); n != 0 {
		t.Fatalf("keyword name%% listed %d channels, want none", n)
	}

	// 异常台账：渠道名称与批次名称两处筛选同一把尺。
	anomalies := func(q AnomaliesQuery) int {
		t.Helper()
		_, n, err := (Service{}).ListAnomalies(ctx, Caller{UserID: 1, AllData: true}, q)
		if err != nil {
			t.Fatalf("anomalies %+v: %v", q, err)
		}
		return int(n)
	}
	if n := anomalies(AnomaliesQuery{ChannelName: "name_"}); n != 1 {
		t.Fatalf("channel name_ matched %d anomalies, want 1", n)
	}
	if n := anomalies(AnomaliesQuery{ChannelName: "_"}); n != 1 {
		t.Fatalf("a bare underscore matched %d anomalies, want only the one name that has an underscore — not every name", n)
	}
	if n := anomalies(AnomaliesQuery{SupplyLabel: "batch_"}); n != 1 {
		t.Fatalf("batch batch_ matched %d anomalies, want 1", n)
	}
}
