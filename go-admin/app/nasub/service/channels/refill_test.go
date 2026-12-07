package channels

import (
	"context"
	"testing"

	"go-admin/app/nasub/models"
)

// refillBatch 播种一个「首次提交部分失败」的批次：home 的命中成功，far 的
// 推送失败（没落库）。far 随后恢复可用。caller 8 是供应商，7 是管理员自己。
func refillBatch(t *testing.T, caller int64) (*submissionEnv, int) {
	t.Helper()
	env := seedSubmission(t, false,
		models.Template{Name: "A", ChannelType: 1, BaseUrl: "https://a.example", Models: "a,b"},
		models.Template{Name: "B", ChannelType: 1, BaseUrl: "https://b.example", Models: "a,b", PoolId: 902},
	)
	if caller == 8 {
		env.makeSupplier(t, models.LevelSupplier)
	}
	ctx := context.Background()
	env.far.failCreate = true
	first, err := Create(ctx, env.db, caller, false, CreateRequest{Label: "batch", Type: 1, GroupID: env.group.Id,
		Models: "a,b", Mode: "single", Key: "sk-first", RequestId: "req-first"})
	if err != nil || len(first.Channels) != 1 {
		t.Fatalf("first submission = %d channels, %v; want the home hit alone", len(first.Channels), err)
	}
	env.far.failCreate = false
	return env, first.SupplyID
}

func (e *submissionEnv) templateID(t *testing.T, name string) int64 {
	t.Helper()
	var row models.Template
	if err := e.db.Select("id", "name").Where("name = ?", name).First(&row).Error; err != nil {
		t.Fatalf("read template %s: %v", name, err)
	}
	return int64(row.Id)
}

// templatesOf answers the template ids of a batch's channels, in id order.
func (e *submissionEnv) templatesOf(t *testing.T, supplyID int) []int64 {
	t.Helper()
	var rows []struct{ TemplateID int64 }
	if err := e.db.Raw(`SELECT template_id FROM nasub_channel WHERE supply_id = ? AND deleted_at = 0 ORDER BY id`,
		supplyID).Scan(&rows).Error; err != nil {
		t.Fatalf("read the batch's channels: %v", err)
	}
	out := make([]int64, len(rows))
	for i, r := range rows {
		out[i] = r.TemplateID
	}
	return out
}

// 补齐只补缺。分组的每个启用模板都会重新命中——包括第一次就已经建出来的那
// 些，照单全收等于把同一把密钥在同一站点再建一遍。批次下已有「正常」渠道
// 的命中不再建；同一份补齐请求重发（网络重试）时上一份已经收敛，答「无需
// 补齐」，站点零推送。
func TestRetryRefillsOnlyWhatTheBatchLacks(t *testing.T) {
	env, supplyID := refillBatch(t, 8)
	ctx := context.Background()
	a, b := env.templateID(t, "A"), env.templateID(t, "B")
	retry := CreateRequest{Label: "batch", Type: 1, GroupID: env.group.Id,
		Models: "a,b", Mode: "single", Key: "sk-first", RequestId: "req-retry", RetryOfSupply: supplyID}

	res, err := Create(ctx, env.db, 8, false, retry)
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	if got := env.templatesOf(t, supplyID); len(res.Channels) != 1 || len(got) != 2 || got[0] != a || got[1] != b {
		t.Fatalf("after the retry the batch holds %d channels with templates %v (this round made %d); want A once and B once",
			len(got), got, len(res.Channels))
	}
	if len(env.home.pushed) != 1 || len(env.far.pushed) != 2 {
		t.Fatalf("pushes: home %d, far %d; want home's one and far's failed-then-made two",
			len(env.home.pushed), len(env.far.pushed))
	}

	if _, err := Create(ctx, env.db, 8, false, retry); !isStatus(err, 400) {
		t.Fatalf("the same retry sent again = %v; want 400, nothing left to refill", err)
	}
	if len(env.home.pushed) != 1 || len(env.far.pushed) != 2 || len(env.templatesOf(t, supplyID)) != 2 {
		t.Fatalf("the repeated retry pushed something: home %d, far %d, channels %v",
			len(env.home.pushed), len(env.far.pushed), env.templatesOf(t, supplyID))
	}
}

// 管理员补自己的批次走得通：批次主人就是调用者时按「本人」解析归属。此前
// 一律点名批次主人当代上号的对象，而管理员不是供应商——自己的批次永远
// 「所选用户不是供应商」。
func TestRetryOfTheAdministratorsOwnBatchWorks(t *testing.T) {
	env, supplyID := refillBatch(t, 7)
	ctx := context.Background()
	res, err := Create(ctx, env.db, 7, false, CreateRequest{Label: "batch", Type: 1, GroupID: env.group.Id,
		Models: "a,b", Mode: "single", Key: "sk-first", RequestId: "req-retry", RetryOfSupply: supplyID})
	if err != nil || len(res.Channels) != 1 {
		t.Fatalf("retry of the administrator's own batch = %d channels, %v; want the missing hit", len(res.Channels), err)
	}
	var row models.Channel
	if err := env.db.First(&row, res.Channels[0].ID).Error; err != nil {
		t.Fatalf("read the refilled channel: %v", err)
	}
	if row.OwnerUserId != 7 || row.AdminId != 7 || row.SupplyId == nil || *row.SupplyId != supplyID {
		t.Fatalf("the refilled channel belongs to owner %d / admin %d / batch %v; want 7 / 7 / %d",
			row.OwnerUserId, row.AdminId, row.SupplyId, supplyID)
	}
}

// 已删的命中不复活（补齐不把删掉的渠道带回来）；失联的命中照补——失联页
// 的那把尺子量出来的就是缺口。
func TestRetryLeavesDeletedHitsAloneAndRefillsLostOnes(t *testing.T) {
	env, supplyID := refillBatch(t, 7)
	ctx := context.Background()
	a, b := env.templateID(t, "A"), env.templateID(t, "B")
	submit := func(requestID string) CreateRequest {
		return CreateRequest{Label: "batch", Type: 1, GroupID: env.group.Id,
			Models: "a,b", Mode: "single", Key: "sk-first", RequestId: requestID, RetryOfSupply: supplyID}
	}

	// home 的那条被删了：补齐只补 far
	var home models.Channel
	if err := env.db.Where("supply_id = ? AND template_id = ?", supplyID, a).First(&home).Error; err != nil {
		t.Fatalf("read the home channel: %v", err)
	}
	if err := SoftDeleteChannel(ctx, env.db, home.Id, 7); err != nil {
		t.Fatalf("soft-delete the home channel: %v", err)
	}
	res, err := Create(ctx, env.db, 7, false, submit("req-retry-1"))
	if err != nil || len(res.Channels) != 1 || len(env.home.pushed) != 1 {
		t.Fatalf("retry with a deleted hit = %d channels, %v (home pushed %d); want far alone",
			len(res.Channels), err, len(env.home.pushed))
	}

	// far 的那条改成失联（渠道意图与批次不一致）：照补
	if err := env.db.Model(&models.Channel{}).Where("supply_id = ? AND template_id = ?", supplyID, b).
		Update("want_status", 2).Error; err != nil {
		t.Fatalf("make the far channel lost: %v", err)
	}
	res, err = Create(ctx, env.db, 7, false, submit("req-retry-2"))
	if err != nil || len(res.Channels) != 1 || len(env.home.pushed) != 1 || len(env.far.pushed) != 3 {
		t.Fatalf("retry with a lost hit = %d channels, %v (home pushed %d, far %d); want far refilled alone",
			len(res.Channels), err, len(env.home.pushed), len(env.far.pushed))
	}
	if got := env.templatesOf(t, supplyID); len(got) != 2 || got[0] != b || got[1] != b {
		t.Fatalf("live channels of the batch = templates %v; want the lost far one and its refill", got)
	}
}
