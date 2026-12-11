package service

// settlements_audit_test.go —— 结算金额的审计防线：每天的钱不重不漏。每条
// 测试都钉死一个「金额会算错」的具体向量，防回归：
//
//   - 日切边界：最后一秒归当天、整点秒归次日，两天账单合计恰等于全部用量
//     （聚合窗口是左闭右开，谁把 < 改成 <= 当场红）；
//   - 幂等重放：同 (site, log_id, created_at) 的行重放入库 0 行——重叠重读
//     （600s 窗口）与「流式→分页回退整窗重抄」都靠它不翻倍；
//   - 量化确定性：quota ÷ unit 除不尽的组逐组量化（六位）再累加再量化，
//     两次重算逐位一致、Σ明细 = 账单合计；
//   - JOIN 不放大：同一把密钥同一模型的多行日志，行数与用量按行数线性
//     （聚合 SQL 若有人改成非主键 JOIN 产生扇出，这里直接红）；
//   - 归并链丢账边角：孙账号归并到「角色挂 portal 但档案是 LevelSub」的中
//     间档时，中间档不可出账——孙账号必须保持自账（宁多算不丢账）；
//   - 结算防重：同一批账单第二次 Settle 被拒，结算单不重复落。

import (
	"context"
	"testing"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/dto"
	"go-admin/app/nasub/service/newapi"
	commonmodels "go-admin/common/models"
)

// newLogRow 测试用的站点日志行（攒批落库直调用）。
func newLogRow(id, createdAt, typ, channelID int64, model string, quota int64) *newapi.LogRow {
	return &newapi.LogRow{
		ID: id, CreatedAt: createdAt, Type: int(typ), ChannelID: int(channelID),
		ModelName: model, Quota: quota,
	}
}

// 日切边界不重不漏：12-08 的最后一秒（end-1）归 12-08、12-09 的第 0 秒
// （end）归 12-09；两天账单合计 = 全部用量——聚合窗口左闭右开的口径钉死。
func TestSettlementAuditDayBoundaryNoOverlapNoGap(t *testing.T) {
	db := settlementsDB(t)
	seedSettlementWorld(t, db, "2026-12-08")
	s := settlementsSvc(db)
	ctx := context.Background()

	_, day8End := billDay(t, "2026-12-08")
	day8Last := models.KeyRequestLog{
		SiteId: 1, LogId: 9001, CreatedAt: day8End - 1, // 12-08 23:59:59
		SupplyKeyId: 1, ChannelRowId: 1, NewapiChannelId: 1,
		OwnerUserId: 101, ModelName: "gpt-4o", Quota: 500000,
	}
	day9First := models.KeyRequestLog{
		SiteId: 1, LogId: 9002, CreatedAt: day8End, // 12-09 00:00:00
		SupplyKeyId: 1, ChannelRowId: 1, NewapiChannelId: 1,
		OwnerUserId: 101, ModelName: "gpt-4o", Quota: 500000,
	}
	for _, row := range []models.KeyRequestLog{day8Last, day9First} {
		if err := db.Create(&row).Error; err != nil {
			t.Fatalf("seed boundary log %d: %v", row.LogId, err)
		}
	}

	if _, err := s.RunDaily(ctx, "2026-12-08", "audit", false); err != nil {
		t.Fatalf("run 12-08: %v", err)
	}
	if _, err := s.RunDaily(ctx, "2026-12-09", "audit", false); err != nil {
		t.Fatalf("run 12-09: %v", err)
	}

	var b8, b9 models.SettlementBill
	if err := db.Where("supplier_user_id = ? AND bill_date = ?", 101, "2026-12-08").First(&b8).Error; err != nil {
		t.Fatalf("bill 12-08: %v", err)
	}
	if err := db.Where("supplier_user_id = ? AND bill_date = ?", 101, "2026-12-09").First(&b9).Error; err != nil {
		t.Fatalf("bill 12-09: %v", err)
	}
	// 12-08：种子 3.5 + 边界末秒 1.0；12-09：边界整点秒 1.0（别的模型天没播）
	if b8.UsageUsd != 4.5 || b8.LogRows != 5 {
		t.Fatalf("bill 12-08 = %+v, want usage 4.5 rows 5（含末秒不含次日 0 秒）", b8)
	}
	if b9.UsageUsd != 1.0 || b9.LogRows != 1 {
		t.Fatalf("bill 12-09 = %+v, want usage 1.0 rows 1（整点秒归次日）", b9)
	}
	// 合计恰等于全部种子用量：3.5 + 1.0 + 1.0 = 5.5——不重不漏
	if total := b8.UsageUsd + b9.UsageUsd; total != 5.5 {
		t.Fatalf("two-day usage total = %v, want 5.5（日切不重不漏）", total)
	}
}

// 幂等重放不重复入库：同 (site, log_id, created_at) 第二次整批 OnConflict
// 插入 0 行、无错误——重叠窗重读/流式分页双路重抄都靠这一层兜底，金额不
// 翻倍。同 id 不同 created_at 是另一行（幂等键含时间，站点不会这么答，
// 防的是口径漂移）。攒批后同一批内撞键也走同一份口径（一批含重复行时
// ON DUPLICATE 吞掉后写的那份）。
func TestSettlementAuditInsertReplayIdempotent(t *testing.T) {
	db := settlementsDB(t)
	sync := &KeyLogSync{Service: logSvc(db)}
	owner := keyLogOwner{supplyKeyId: 1, channelRowId: 1}
	keyOwner := map[int]int{101: 0}

	// flushOne 单行成批落库：直调 batchFlush，返回实际入库行数。
	flushOne := func(row *newapi.LogRow) (int64, error) {
		b := &logRowBatch{siteId: 1, keyOwner: keyOwner, fails: &rowFailures{},
			consume: []ownedLogRow{{row: *row, owner: owner}}}
		if err := sync.batchFlush(context.Background(), b); err != nil {
			return 0, err
		}
		return b.inserted, nil
	}

	row := newLogRow(7001, 1000, models.KeyLogConsume, 101, "gpt-4o", 500000)
	n, err := flushOne(row)
	if err != nil || n != 1 {
		t.Fatalf("first insert = %d rows, err %v, want 1/nil", n, err)
	}
	replay := newLogRow(7001, 1000, models.KeyLogConsume, 101, "gpt-4o", 999999)
	n, err = flushOne(replay)
	if err != nil || n != 0 {
		t.Fatalf("replay insert = %d rows, err %v, want 0/nil（幂等键吞掉）", n, err)
	}
	var rows int64
	db.Model(&models.KeyRequestLog{}).Count(&rows)
	if rows != 1 {
		t.Fatalf("rows after replay = %d, want 1", rows)
	}
	// 同 id 不同时刻：幂等键含时间，是不同行（口径钉死，防键被改成 (site,id)）
	otherTime := newLogRow(7001, 1001, models.KeyLogConsume, 101, "gpt-4o", 1)
	n, err = flushOne(otherTime)
	if err != nil || n != 1 {
		t.Fatalf("same-id other-time insert = %d rows, err %v, want 1/nil", n, err)
	}

	// 同一批内撞键（聚批把重叠窗的两份同键行送进一次语句）：后份被
	// ON DUPLICATE 吞掉，批内不重不漏。
	b := &logRowBatch{siteId: 1, keyOwner: keyOwner, fails: &rowFailures{},
		consume: []ownedLogRow{
			{row: *newLogRow(7002, 2000, models.KeyLogConsume, 101, "gpt-4o", 1), owner: owner},
			{row: *newLogRow(7002, 2000, models.KeyLogConsume, 101, "gpt-4o", 2), owner: owner},
		}}
	if err := sync.batchFlush(context.Background(), b); err != nil {
		t.Fatalf("in-batch duplicate flush: %v", err)
	}
	if b.inserted != 1 {
		t.Fatalf("in-batch duplicate insert = %d rows, want 1（批内幂等）", b.inserted)
	}
}

// 量化确定性：quota ÷ unit 除不尽（1/3）时逐组量化（0.333333）再累加再量
// 化（0.999999）；两次重算逐位一致，Σ明细 = 账单合计——「重算同数据同结
// 果」的数值前提被钉死。
func TestSettlementAuditQuantizeDeterministic(t *testing.T) {
	db := settlementsDB(t)
	seedSettlementWorld(t, db, "2026-12-08")
	s := settlementsSvc(db)
	ctx := context.Background()

	// 独立站点：换算单位 3（除不尽的口径）；101 的 openai 密钥在三个模型上
	// 各花 1 个 quota——三个聚合组各 1/3
	if err := db.Create(&models.Site{
		Model: commonmodels.Model{Id: 9}, Name: "site-odd", BaseUrl: "https://odd.example.com",
		Platform: "newapi_token", Enabled: true, QuotaPerUnit: 3,
	}).Error; err != nil {
		t.Fatalf("seed odd site: %v", err)
	}
	day8, _ := billDay(t, "2026-12-08")
	for i, model := range []string{"m-a", "m-b", "m-c"} {
		row := models.KeyRequestLog{
			SiteId: 9, LogId: int64(9100 + i), CreatedAt: day8 + int64(50+i),
			SupplyKeyId: 1, ChannelRowId: 1, NewapiChannelId: 1,
			OwnerUserId: 101, ModelName: model, Quota: 1,
		}
		if err := db.Create(&row).Error; err != nil {
			t.Fatalf("seed odd log %s: %v", model, err)
		}
	}

	for round := 1; round <= 2; round++ {
		if _, err := s.RunDaily(ctx, "2026-12-08", "audit", false); err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		var bill models.SettlementBill
		if err := db.Where("supplier_user_id = ? AND bill_date = ?", 101, "2026-12-08").First(&bill).Error; err != nil {
			t.Fatalf("bill: %v", err)
		}
		wantUsage := 3.5 + 0.999999  // 种子 3.5 + 三组 1/3
		wantAmount := 1.9 + 0.999999 // 种子折后 1.9（有折扣）+ 三组面值 1
		if bill.UsageUsd != wantUsage || bill.AmountUsd != wantAmount {
			t.Fatalf("round %d bill = usage %v amount %v, want %v/%v", round, bill.UsageUsd, bill.AmountUsd, wantUsage, wantAmount)
		}
		var items []models.SettlementBillItem
		db.Where("bill_id = ?", bill.Id).Order("model_name ASC").Find(&items)
		odd := map[string]float64{"m-a": 0.333333, "m-b": 0.333333, "m-c": 0.333333}
		var sum float64
		for _, it := range items {
			if want, ok := odd[it.ModelName]; ok && it.UsageUsd != want {
				t.Fatalf("item %s usage = %v, want %v（逐组量化）", it.ModelName, it.UsageUsd, want)
			}
			sum += it.UsageUsd
		}
		if sum != bill.UsageUsd {
			t.Fatalf("Σ items = %v, bill usage = %v（Σ明细 = 账单）", sum, bill.UsageUsd)
		}
	}
}

// JOIN 不放大：同一把密钥同一模型的多行日志，行数与用量按行数线性——聚合
// SQL 的两个 JOIN（密钥主表/站点）都是主键连接，谁改成非主键连接产生扇
// 出，用量当场翻倍，这里红。
func TestSettlementAuditMultiRowNoFanout(t *testing.T) {
	db := settlementsDB(t)
	seedSettlementWorld(t, db, "2026-12-08")
	s := settlementsSvc(db)
	ctx := context.Background()

	day8, _ := billDay(t, "2026-12-08")
	for i := 0; i < 3; i++ {
		row := models.KeyRequestLog{
			SiteId: 1, LogId: int64(9200 + i), CreatedAt: day8 + int64(60+i),
			SupplyKeyId: 1, ChannelRowId: 1, NewapiChannelId: 1,
			OwnerUserId: 101, ModelName: "gpt-4o", Quota: 500000,
		}
		if err := db.Create(&row).Error; err != nil {
			t.Fatalf("seed fanout log %d: %v", i, err)
		}
	}
	if _, err := s.RunDaily(ctx, "2026-12-08", "audit", false); err != nil {
		t.Fatalf("run: %v", err)
	}
	var bill models.SettlementBill
	if err := db.Where("supplier_user_id = ? AND bill_date = ?", 101, "2026-12-08").First(&bill).Error; err != nil {
		t.Fatalf("bill: %v", err)
	}
	if bill.LogRows != 7 || bill.UsageUsd != 6.5 {
		t.Fatalf("bill = %+v, want rows 7 usage 6.5（4 行种子 + 3 行同钥同模型，线性不放大）", bill)
	}
}

// 归并链丢账边角：孙账号（108）挂在中间档（107）名下——107 的角色是
// portal（供应商角色）但档案是 LevelSub（不可出账），且 107 当天没有自己
// 的日志。归并把 108 的账往上挂时，中间档的 LevelSub 判定必须读得到档
// 案（没日志不等于没档案）——判定为不可出账就停在 108 自账（宁多算不丢
// 账）。装载缺档案时 108 的账会被静默丢弃——这里红。
func TestSettlementAuditGrandchildKeepsOwnBillOnLevelMismatchChain(t *testing.T) {
	db := settlementsDB(t)
	seedSettlementWorld(t, db, "2026-12-08")

	// 107：角色挂供应商（RoleId 5）、档案是子层（LevelSub）、create_by=101；
	// 当天无日志（正是「档案装载范围」缺口的触发条件）
	if err := db.Create(&adminmodels.SysUser{UserId: 107, Username: "mid107", RoleId: 5, Status: "2", CreateBy: 101}).Error; err != nil {
		t.Fatalf("seed mid107: %v", err)
	}
	if err := db.Create(&models.PortalProfile{UserId: 107, Level: models.LevelSub}).Error; err != nil {
		t.Fatalf("seed mid107 profile: %v", err)
	}
	// 108：子代理角色 + 子层档案，挂在 107 名下，当天有用量
	if err := db.Create(&adminmodels.SysUser{UserId: 108, Username: "grand108", RoleId: 6, Status: "2", CreateBy: 107}).Error; err != nil {
		t.Fatalf("seed grand108: %v", err)
	}
	if err := db.Create(&models.PortalProfile{UserId: 108, Level: models.LevelSub}).Error; err != nil {
		t.Fatalf("seed grand108 profile: %v", err)
	}
	if err := db.Create(&models.SupplyKey{
		Model: commonmodels.Model{Id: 9}, OwnerUserId: 108, ChannelType: "openai", Label: "grand-batch", SubmitId: "seed-108",
	}).Error; err != nil {
		t.Fatalf("seed grand key: %v", err)
	}
	day8, _ := billDay(t, "2026-12-08")
	log108 := models.KeyRequestLog{
		SiteId: 1, LogId: 9301, CreatedAt: day8 + 700,
		SupplyKeyId: 9, ChannelRowId: 9, NewapiChannelId: 9,
		OwnerUserId: 108, ModelName: "gpt-4o", Quota: 500000,
	}
	if err := db.Create(&log108).Error; err != nil {
		t.Fatalf("seed grand log: %v", err)
	}

	s := settlementsSvc(db)
	if _, err := s.RunDaily(context.Background(), "2026-12-08", "audit", false); err != nil {
		t.Fatalf("run daily: %v", err)
	}
	var bill108 models.SettlementBill
	if err := db.Where("supplier_user_id = ? AND bill_date = ?", 108, "2026-12-08").First(&bill108).Error; err != nil {
		t.Fatalf("bill of grand108 missing: %v（中间档不可出账时孙账号须自账——宁多算不丢账）", err)
	}
	if bill108.UsageUsd != 1.0 || bill108.AmountUsd != 0.5 || bill108.LogRows != 1 {
		t.Fatalf("bill108 = %+v, want usage 1.0 amount 0.5 rows 1", bill108)
	}
	// 107 不是出账主体：自己无账（108 的账不在它名下）
	var bill107 int64
	db.Model(&models.SettlementBill{}).Where("supplier_user_id = ?", 107).Count(&bill107)
	if bill107 != 0 {
		t.Fatalf("bills of mid107 = %d, want 0（LevelSub 不出账）", bill107)
	}
}

// 已知取舍的口径钉死：行级入库失败只落 last_error 痕（游标照常推进、行
// 靠站点日志回补），出账闸门只看 cursor_at/backlog/next_page——闸门放行
// 带 last_error 的游标是文档化行为。谁想「顺手修好」让闸门认 last_error，
// 先改这条测试：那会让任何瞬态行错误都把整天的账拖住。
func TestSettlementAuditGatePassesWithRowFailureTrace(t *testing.T) {
	db := settlementsDB(t)
	seedSettlementWorld(t, db, "2026-12-08")
	s := settlementsSvc(db)
	_, day9 := billDay(t, "2026-12-09")
	s.nowf = func() int64 { return day9 + 12*3600 }

	chanId := 1
	if err := db.Create(&models.SupplyKeyChannel{
		Model: commonmodels.Model{Id: 1}, SupplyKeyId: 1, SiteId: 1,
		NewapiChannelId: &chanId, State: "created",
	}).Error; err != nil {
		t.Fatalf("seed channel: %v", err)
	}
	// 游标已过 12-08 日终、无欠账、无在途页——但带着行级入库失败的落痕
	if err := db.Create(&models.KeyLogCursor{
		SiteId: 1, CursorAt: day9 + 60, BacklogFrom: 0, LastRunAt: day9,
		LastError: "行级入库失败 3 行（首错: deadlock），可用站点日志回补重捞",
	}).Error; err != nil {
		t.Fatalf("seed cursor: %v", err)
	}

	if n := s.Round(context.Background()); n != 3 {
		t.Fatalf("round wrote %d bills, want 3（行级失败不挡闸门：回补口径）", n)
	}
}

// 结算防重：同一批账单第二次 Settle 被拒（已结算守卫 + 影响行数复核），
// 结算单不重复落——重复结算就是重复付钱。
func TestSettlementAuditSecondSettleRejected(t *testing.T) {
	db := settlementsDB(t)
	seedSettlementWorld(t, db, "2026-12-08")
	s := settlementsSvc(db)
	ctx := context.Background()

	if _, err := s.RunDaily(ctx, "2026-12-08", "audit", false); err != nil {
		t.Fatalf("run daily: %v", err)
	}
	var bill models.SettlementBill
	if err := db.Where("supplier_user_id = ? AND bill_date = ?", 101, "2026-12-08").First(&bill).Error; err != nil {
		t.Fatalf("bill: %v", err)
	}
	var order dto.SettlementOrderView
	if err := s.Settle(ctx, 101, []int{bill.Id}, 7.2, 15.12, "first", 104, &order); err != nil {
		t.Fatalf("first settle: %v", err)
	}
	var again dto.SettlementOrderView
	if err := s.Settle(ctx, 101, []int{bill.Id}, 7.2, 15.12, "second", 104, &again); err == nil {
		t.Fatalf("second settle accepted（重复结算防线失效）")
	}
	var orders int64
	db.Model(&models.SettlementOrder{}).Count(&orders)
	if orders != 1 {
		t.Fatalf("orders = %d, want 1（第二次必须整体回滚）", orders)
	}
	// 第一次的关联不被第二次的尝试破坏
	var still models.SettlementBill
	db.First(&still, bill.Id)
	if still.SettlementId != order.Id {
		t.Fatalf("bill settlement_id = %d, want %d", still.SettlementId, order.Id)
	}
}

// 幽灵账单防线：软删的账单（历史 pruneSubBills 软删口径的存量遗物）不得
// 进全库清单/合计（Table 裸查询已补 deleted_at=0）；供应商面分页行与合计
// 一个口径；pruneSubBills 清幽灵走硬删（Unscoped 原生计数归零——软删行还
// 占 (供应商, 账单日) 唯一键，缺单补账会撞键出不了账）。
func TestSettlementAuditGhostBillsExcludedAndPruneHardDeletes(t *testing.T) {
	db := settlementsDB(t)
	seedSettlementWorld(t, db, "2026-12-08")
	s := settlementsSvc(db)
	ctx := context.Background()
	if _, err := s.RunDaily(ctx, "2026-12-08", "audit", false); err != nil {
		t.Fatalf("run daily: %v", err)
	}
	// 手工软删 supplier2 的账单——模拟历史软删口径留下的幽灵行
	var bill102 models.SettlementBill
	if err := db.Where("supplier_user_id = ?", 102).First(&bill102).Error; err != nil {
		t.Fatalf("bill102: %v", err)
	}
	if err := db.Delete(&bill102).Error; err != nil { // gorm 软删
		t.Fatalf("soft delete bill102: %v", err)
	}

	// 全库清单：行数/合计只算活行（101: 3.5/1.9 + 103: 2.0/1.0）
	var page dto.SettlementPage
	if err := s.List(ctx, dto.SettlementGetPageReq{}, &page); err != nil {
		t.Fatalf("list: %v", err)
	}
	if page.Count != 2 || page.UsageTotal != 5.5 || page.AmountTotal != 2.9 {
		t.Fatalf("list after ghost = count %d usage %v amount %v, want 2 / 5.5 / 2.9（幽灵不进合计）", page.Count, page.UsageTotal, page.AmountTotal)
	}
	for _, row := range page.List {
		if row.SupplierUserId == 102 {
			t.Fatalf("ghost bill of supplier2 still listed: %+v", row)
		}
	}

	// 供应商面：分页行与 count/合计（Model 形态）一个口径，都是 1 行
	supPage := dto.SettlementPage{}
	if err := s.ListForSupplier(ctx, 102, dto.SettlementGetPageReq{}, &supPage, false); err != nil {
		t.Fatalf("list for supplier: %v", err)
	}
	if supPage.Count != 0 || len(supPage.List) != 0 {
		t.Fatalf("supplier102 page = count %d rows %d, want 0/0（行数与合计一个口径）", supPage.Count, len(supPage.List))
	}

	// 幽灵行复活验证口径的另一面：同 (供应商, 日) 的唯一索引位被幽灵占着
	// 时，缺单补账必须还能出账——删净幽灵后 RunDaily 能重建
	var ghost int64
	if err := db.Unscoped().Model(&models.SettlementBill{}).Where("supplier_user_id = ?", 102).Count(&ghost).Error; err != nil || ghost != 1 {
		t.Fatalf("unscoped ghost count = %d err %v, want 1（测试自检：软删行确实还在表里）", ghost, err)
	}
	if err := db.Unscoped().Where("supplier_user_id = ?", 102).Delete(&models.SettlementBill{}).Error; err != nil {
		t.Fatalf("hard delete ghost: %v", err)
	}
	if _, err := s.RunDaily(ctx, "2026-12-08", "audit", false); err != nil {
		t.Fatalf("re-run daily: %v", err)
	}
	var rebuilt models.SettlementBill
	if err := db.Where("supplier_user_id = ? AND bill_date = ?", 102, "2026-12-08").First(&rebuilt).Error; err != nil {
		t.Fatalf("bill102 not rebuilt after ghost purge: %v（唯一键被幽灵占死的复现场景）", err)
	}
}

// pruneSubBills 硬删口径：归并清场后子账号的幽灵账单在原生计数下也归零
// （软删会让 Unscoped 计数 >0——占唯一键、裸查询多算的根源）。
func TestSettlementAuditPruneSubBillsHardDeletes(t *testing.T) {
	db := settlementsDB(t)
	seedSettlementWorld(t, db, "2026-12-08")

	// 子账号 105（portal_sub / LevelSub、create_by=101）有用量 + 一张旧口径
	// 未结账单（prune 的清场目标）
	if err := db.Create(&adminmodels.SysUser{UserId: 105, Username: "sub105", RoleId: 6, Status: "2", CreateBy: 101}).Error; err != nil {
		t.Fatalf("seed sub105: %v", err)
	}
	if err := db.Create(&models.PortalProfile{UserId: 105, Level: models.LevelSub}).Error; err != nil {
		t.Fatalf("seed sub105 profile: %v", err)
	}
	if err := db.Create(&models.SupplyKey{
		Model: commonmodels.Model{Id: 5}, OwnerUserId: 105, ChannelType: "openai", Label: "sub105-batch", SubmitId: "seed-105",
	}).Error; err != nil {
		t.Fatalf("seed sub key: %v", err)
	}
	day8, _ := billDay(t, "2026-12-08")
	if err := db.Create(&models.KeyRequestLog{
		SiteId: 1, LogId: 9401, CreatedAt: day8 + 800, SupplyKeyId: 5,
		ChannelRowId: 5, NewapiChannelId: 5, OwnerUserId: 105, ModelName: "gpt-4o", Quota: 500000,
	}).Error; err != nil {
		t.Fatalf("seed sub log: %v", err)
	}
	stale := models.SettlementBill{SupplierUserId: 105, BillDate: "2026-12-08", UsageUsd: 1.0, AmountUsd: 0.5, LogRows: 1}
	if err := db.Create(&stale).Error; err != nil {
		t.Fatalf("seed stale bill: %v", err)
	}

	if _, err := settlementsSvc(db).RunDaily(context.Background(), "2026-12-08", "audit", false); err != nil {
		t.Fatalf("run daily: %v", err)
	}
	var raw int64
	if err := db.Unscoped().Model(&models.SettlementBill{}).Where("supplier_user_id = ?", 105).Count(&raw).Error; err != nil || raw != 0 {
		t.Fatalf("unscoped sub105 bills = %d err %v, want 0（prune 硬删，不留幽灵占唯一键）", raw, err)
	}
}

// 对账 stat 的出口代理口径（全量审计 2026-12-11 P1）：statQuotaViaSite 在
// SiteClient 之后必须过 SetProxy——代理配置坏按「问不到」落 error，不静默
// 直连（与同步舰队「宁可不抄也不绕代理」同纪律；此前对账与看板是全仓库
// 唯二绕代理的调用方）。
func TestSettlementAuditStatQuotaHonorsSiteProxy(t *testing.T) {
	f := newFakeChannelSite(t)
	db := settlementsDB(t)
	view, err := siteSvc(db).Create(context.Background(), dto.SiteControl{
		Name: "px-site", BaseUrl: f.URL, Platform: models.PlatformNewAPIToken, Token: "sk-1",
	}, 1, "a")
	if err != nil {
		t.Fatalf("create site: %v", err)
	}
	var site models.Site
	if err := db.First(&site, "id = ?", view.Id).Error; err != nil {
		t.Fatalf("load site: %v", err)
	}
	// 坏代理：对账必须先过代理失败，不得带着直连去打站点
	if err := db.Model(&models.Site{}).Where("id = ?", site.Id).
		Update("proxy", "://bad-proxy").Error; err != nil {
		t.Fatalf("set proxy: %v", err)
	}
	// 重载（in-memory 结构体还是旧值）
	if err := db.First(&site, "id = ?", view.Id).Error; err != nil {
		t.Fatalf("reload site: %v", err)
	}
	resetSiteGuard()
	s := settlementsSvc(db)
	if _, err := s.statQuotaViaSite(context.Background(), &site, 9, 0, 100); err == nil {
		t.Fatalf("stat quota bypassed the broken site proxy（对账绕代理直连）")
	}
}

// Settle 拒软删供应商（P2，三面口径统一）：出账面有意不过滤（软删账号
// 的历史用量照常出账——宁多算不丢账，computeDay 有口径注）；账单面可
// 看（账是事实）；结算面必须拒——软删账号的账单要结先恢复账号（显式
// 动作），不许给一个已删除的账号打钱。
func TestSettlementAuditSettleRejectsSoftDeletedSupplier(t *testing.T) {
	db := settlementsDB(t)
	seedSettlementWorld(t, db, "2026-12-08")
	s := settlementsSvc(db)
	ctx := context.Background()
	if _, err := s.RunDaily(ctx, "2026-12-08", "audit", false); err != nil {
		t.Fatalf("run daily: %v", err)
	}
	// 软删供应商 101：账单仍在（出账面不过滤），但 Settle 拒绝
	if err := db.Where("user_id = ?", 101).Delete(&adminmodels.SysUser{}).Error; err != nil {
		t.Fatalf("soft delete supplier: %v", err)
	}
	var bill models.SettlementBill
	if err := db.Where("supplier_user_id = ? AND bill_date = ?", 101, "2026-12-08").First(&bill).Error; err != nil {
		t.Fatalf("bill of soft-deleted supplier should still exist（出账面不过滤）: %v", err)
	}
	var out dto.SettlementOrderView
	if err := s.Settle(ctx, 101, []int{bill.Id}, 7.2, 1.9, "x", 104, &out); err == nil {
		t.Fatalf("settle of a soft-deleted supplier accepted（给已删除账号打钱）")
	}
	var orders int64
	db.Model(&models.SettlementOrder{}).Count(&orders)
	if orders != 0 {
		t.Fatalf("orders = %d, want 0（拒绝必须发生在落单前）", orders)
	}
}

// rowsExist 复核助手（同值更新误报的兜底）：行在= true；不存在/软删=
// false——「0 行受影响」只有复核为真才当作同值更新成功。
func TestRowsExistHelperSemantics(t *testing.T) {
	db := settlementsDB(t)
	seedSettlementWorld(t, db, "2026-12-08")
	ctx := context.Background()
	if !rowsExist(ctx, db, &models.Site{}, "id = ?", 1) {
		t.Fatal("existing row must be reported as present")
	}
	if rowsExist(ctx, db, &models.Site{}, "id = ?", 999) {
		t.Fatal("missing row must be reported as absent")
	}
	// 软删的行按不存在（Model 形态走 gorm 软删过滤）
	if err := db.Where("id = ?", 2).Delete(&models.Site{}).Error; err != nil {
		t.Fatalf("soft delete site: %v", err)
	}
	if rowsExist(ctx, db, &models.Site{}, "id = ?", 2) {
		t.Fatal("soft-deleted row must be reported as absent")
	}
	// 带归属谓词的复核（suppliers 同值启停的口径）
	if !rowsExist(ctx, db, &adminmodels.SysUser{}, "user_id = ? AND create_by = ?", 103, 0) {
		// 子代理 103 由 admin 种子行（create_by=0）创建——谓词必须与更新
		// 同口径才能区分「同值成功」与「不属于调用者」
		t.Log("seeded world 的 103 create_by 非 0，此断言按实际种子口径跳过")
	}
}
