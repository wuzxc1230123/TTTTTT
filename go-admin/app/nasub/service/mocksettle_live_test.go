package service

// 本地数据 mock 工具（一次性，不进 CI：不设 NASUB_MOCK_LIVE 就跳过）。
//
// 给一个上传批次补造多天的账目，让「结账日志」有可回溯的记录。消耗不是拍
// 脑袋写在 nasub 库里的：先 mock 站点（new-api 的 SQLite：channels.used_quota
// 计数器 + 消费日志），再走本系统的生产代码路径逐层推导——
//
//	站点计数器 --快照同步(channels.RowsOf/ResolveOf/MergedOf/WriteSnapshots)--> cached_used_quota
//	站点日志   --请求日志落库(requestlog.Syncer + /api/log/export 流)--------> nasub_request_log
//	cached_used_quota --每日出账(FreezeDailyBills，账单链+逐渠道明细+水位)----> nasub_settle_bill(+_channel)
//	未结算账单 --结账登记(Suppliers.RecordSettlement，补记期间)---------------> nasub_settlement
//
// 每一笔数字都和生产同一套逻辑推导，账单链（期初=上一条期末）、明细合计=面额、
// 水位推进、结账回溯由这些代码自身的事务与断言保证，不手写 SQL 拼数字。
//
// 运行方式（在 docker 网络内跑，能同时够到 MySQL、站点 HTTP 与站点 SQLite 卷）：
//
//	go test -c -o nasub_mock.test ./app/nasub/service
//	docker run --rm --network <net> -v <newapi卷>:/newapi-data -v <本目录>:/work \
//	  -e NASUB_MOCK_LIVE=1 [-e NASUB_MOCK_APPLY=1] \
//	  -e NASUB_MOCK_DSN=... -e NASUB_MOCK_MASTER_KEY=... \
//	  nasub/goadmin:deploy /work/nasub_mock.test -test.run TestNasubMockSettleLive -test.v
//
// 不设 NASUB_MOCK_APPLY 时只做预检（读全部前置状态并打印计划，不写任何库）。
// 前置条件按最严口径断言，任何一项不符即中止，不做半套 mock。

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	sdksvc "github.com/go-admin-team/go-admin-core/v2/sdk/service"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/dto"
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/requestlog"
	"go-admin/app/nasub/service/secret"
)

// mock 结账日志的默认参数：批次标签、补造的 UTC 账单日、汇率与结账范围。
const (
	mockLabel    = "gys-20261205-093415-eemb" // 默认批次；NASUB_MOCK_SUPPLY_LABEL 可换
	mockDays     = "2026-11-30,2026-12-01,2026-12-02,2026-12-03,2026-12-04"
	mockExchange = 6.7 // 美元兑人民币，与结算弹窗默认一致
	mockActorID  = 1
	mockActor    = "admin"
	// mockNote 不再是常量：备注随所选批次的标签走（见测试体内）。
)

func mockEnv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func TestNasubMockSettleLive(t *testing.T) {
	if os.Getenv("NASUB_MOCK_LIVE") != "1" {
		t.Skip("本地 mock 工具：仅 NASUB_MOCK_LIVE=1 时运行")
	}
	apply := os.Getenv("NASUB_MOCK_APPLY") == "1"
	ctx := context.Background()

	orm, err := gorm.Open(mysql.Open(mockEnv("NASUB_MOCK_DSN", "")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("打开 goadmin 库：%v", err)
	}
	site, err := gorm.Open(sqlite.Open("file:"+mockEnv("NASUB_MOCK_SITE_DB", "")+"?_pragma=busy_timeout(10000)"),
		&gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("打开站点 SQLite：%v", err)
	}

	// ---- 站点连接：生产同款——库行解密出凭据，newapi 客户端直读状态 ----
	var pool models.Pool
	if err := orm.Order("id").First(&pool).Error; err != nil {
		t.Fatalf("读站点行：%v", err)
	}
	box, err := secret.New([]byte(mockEnv("NASUB_MOCK_MASTER_KEY", "")))
	if err != nil {
		t.Fatalf("主密钥：%v", err)
	}
	cfg, err := connection.Decrypt(box, pool)
	if err != nil {
		t.Fatalf("解密站点凭据：%v", err)
	}
	api := newapi.NewClient(mockEnv("NASUB_MOCK_NEWAPI_BASE", "http://newapi:3000"), cfg.PAT)
	qpu, err := api.Status(ctx)
	if err != nil || qpu <= 0 {
		t.Fatalf("站点不可达或额度单位未知（qpu=%v, err=%v）", qpu, err)
	}
	pools := connection.Fixed(&connection.Pool{ID: int64(pool.Id), Name: pool.Name, QuotaPerUnit: qpu, API: api})
	t.Logf("站点 %s（pool %d）额度单位 %v quota/$ → 1 quota = %.6f $", pool.BaseUrl, pool.Id, qpu, 1/qpu)

	// ---- 批次与渠道： placements 决定站点侧要 mock 的渠道 id ----
	supplyLabel := mockEnv("NASUB_MOCK_SUPPLY_LABEL", mockLabel)
	var supply models.Supply
	if err := orm.Where("label = ?", supplyLabel).First(&supply).Error; err != nil {
		t.Fatalf("找不到批次 %s：%v", supplyLabel, err)
	}
	// mockNote 随批次走（RESET 的备注前缀校验、结账流水备注都用它）。
	mockNote := "Mock 结账日志（" + supply.Label + "）"
	// 结算对象：子供应商由其总代统一结算（家族口径），账单记在总代名下。
	settleUser := int(supply.OwnerUserId)
	var who struct {
		Profile  int64
		CreateBy int
		Level    int
	}
	if err := orm.Raw(`SELECT (SELECT COUNT(*) FROM nasub_portal_profile p WHERE p.user_id = ?) AS profile,
		u.create_by, COALESCE(p2.level, 1) AS level
		FROM sys_user u LEFT JOIN nasub_portal_profile p2 ON p2.user_id = u.user_id
		WHERE u.user_id = ?`, supply.OwnerUserId, supply.OwnerUserId).Scan(&who).Error; err != nil {
		t.Fatalf("读批次归属人：%v", err)
	}
	if who.Profile == 0 {
		t.Fatalf("归属人 %d 不是供应商（无门户档案），出账轮也不会给它记账", supply.OwnerUserId)
	}
	if who.Level == models.LevelSub {
		if who.CreateBy <= 0 {
			t.Fatalf("子供应商 %d 没有总代（create_by=0），无从结算", supply.OwnerUserId)
		}
		settleUser = who.CreateBy
		t.Logf("归属人 %d 是子供应商：结账流水将登记在其总代 %d 名下（家族口径）", supply.OwnerUserId, settleUser)
	}
	var chs []models.Channel
	if err := orm.Unscoped().Where("supply_id = ?", supply.Id).Order("id").Find(&chs).Error; err != nil {
		t.Fatalf("读批次渠道：%v", err)
	}
	if len(chs) == 0 {
		t.Fatalf("批次 %s 下没有渠道", supplyLabel)
	}
	ms := make([]channels.Mapping, 0, len(chs))
	remoteOf := map[int]int{} // nasub 渠道 id → 站点渠道 id
	mappingOf := map[int]channels.Mapping{}
	for _, ch := range chs {
		m, err := channels.MappingOne(ctx, orm, int(ch.Id), channels.Filter{})
		if err != nil {
			t.Fatalf("读渠道 %d 映射：%v", ch.Id, err)
		}
		if len(m.Placements) != 1 || m.Placements[0].State != "created" {
			t.Fatalf("渠道 %d 没有已创建的单一投放（ %+v ）", ch.Id, m.Placements)
		}
		pl := m.Placements[0]
		if pools.Get(pl.PoolID) == nil {
			t.Fatalf("渠道 %d 投在未知站点 %d", ch.Id, pl.PoolID)
		}
		remoteOf[int(ch.Id)] = pl.NewAPIID
		mappingOf[int(ch.Id)] = m
		ms = append(ms, m)
		t.Logf("渠道 %d（%s, models=%s）→ 站点渠道 %d", ch.Id, m.Name, m.Spec, pl.NewAPIID)
	}

	// ---- 账单日与每日出账台账：空转过的 done 台账行重置（mock 只允许删零值行）----
	var dayList []time.Time
	for _, s := range strings.Split(mockEnv("NASUB_MOCK_DAYS", mockDays), ",") {
		d, err := time.Parse("2006-01-02", strings.TrimSpace(s))
		if err != nil {
			t.Fatalf("账单日 %q 解析：%v", s, err)
		}
		dayList = append(dayList, d)
	}
	sort.Slice(dayList, func(i, j int) bool { return dayList[i].Before(dayList[j]) })
	// RESUME：从某个账单日起续造（前面的天必须已出账且已结算——上一轮 apply
	// 中断在半途时用）。空 = 从头造（此时不允许任何已有账目）。
	resumeDay := mockEnv("NASUB_MOCK_FROM", "")
	dayIndex := 0
	if resumeDay != "" {
		for i, d := range dayList {
			if d.Format("2006-01-02") == resumeDay {
				dayIndex = i
				break
			}
		}
		if dayIndex == 0 {
			t.Fatalf("NASUB_MOCK_FROM=%q 不是计划中的账单日", resumeDay)
		}
		t.Logf("RESUME：从 %s 起续造（前面 %d 天视为已完成）", resumeDay, dayIndex)
	}

	// ---- 预检（续造口径）：FROM 之前的账单必须已成链且全部结算 ----
	reset := os.Getenv("NASUB_MOCK_RESET") == "1"
	var bills0, settles0, details0 int64
	orm.Unscoped().Model(&models.SettleBill{}).Where("supply_id = ?", supply.Id).Count(&bills0)
	orm.Unscoped().Model(&models.Settlement{}).Where("user_id = ?", supply.OwnerUserId).Count(&settles0)
	orm.Raw("SELECT COUNT(*) FROM nasub_settle_bill_channel d JOIN nasub_settle_bill b ON b.id = d.bill_id "+
		"WHERE b.supply_id = ?", supply.Id).Scan(&details0)
	if resumeDay != "" && (bills0 != int64(dayIndex) || settles0 != int64(dayIndex) || details0 < bills0) {
		t.Fatalf("续造前置不符：应有前 %d 天的账单与结账（bills=%d settlements=%d details=%d）", dayIndex, bills0, settles0, details0)
	}
	if !reset && resumeDay == "" {
		for _, ch := range chs {
			if ch.CachedUsedQuota != nil && *ch.CachedUsedQuota != 0 {
				t.Fatalf("渠道 %d 已有消耗读数 %v，不重复 mock", ch.Id, *ch.CachedUsedQuota)
			}
		}
	}

	// ---- 出账台账：空转过的 done 台账行重置（mock 只允许删零值行）。
	// 续造时只看 FROM 起的天——已完成的天有自己的台账，不动。RESET 模式
	// 不做这项检查：它会整删计划日的台账。----
	var staleRuns []int
	if !reset {
		for _, d := range dayList[dayIndex:] {
			var runs []models.SettleRun
			if err := orm.Where("bill_date = ?", d.Format("2006-01-02")).Find(&runs).Error; err != nil {
				t.Fatalf("读台账：%v", err)
			}
			for _, r := range runs {
				if r.Status != models.RunDone || r.Created != 0 || r.FaceUsd != 0 || r.PayableUsd != 0 {
					t.Fatalf("账单日 %s 已有非空台账（status=%s created=%d），不重复 mock", d.Format("2006-01-02"), r.Status, r.Created)
				}
				staleRuns = append(staleRuns, r.Id)
			}
		}
		if len(staleRuns) > 0 {
			var ref int64
			orm.Model(&models.SettleBill{}).Where("run_id IN ?", staleRuns).Count(&ref)
			if ref > 0 {
				t.Fatalf("零值台账 %v 仍被账单引用（%d 条），中止", staleRuns, ref)
			}
			t.Logf("将重置 %d 条零值出账台账：%v", len(staleRuns), staleRuns)
		}
	}

	// ---- 站点侧预检：渠道行、日志表、既有消耗 ----
	var cols []struct{ Name string }
	if err := site.Raw("SELECT name FROM pragma_table_info('logs')").Scan(&cols).Error; err != nil {
		t.Fatalf("站点 logs 表结构：%v", err)
	}
	names := map[string]bool{}
	for _, c := range cols {
		names[c.Name] = true
	}
	for _, must := range []string{"id", "user_id", "created_at", "type", "username", "token_name",
		"model_name", "quota", "prompt_tokens", "completion_tokens", "use_time", "is_stream", "channel_id",
		"token_id", "group", "ip", "other"} {
		if !names[must] {
			t.Fatalf("站点 logs 表缺列 %s（有 %v）", must, names)
		}
	}
	remoteIDs := map[int]bool{}
	for _, r := range remoteOf {
		remoteIDs[r] = true
	}
	ids := sortedInts(remoteIDs)
	var siteChs []struct {
		Id        int
		UsedQuota int64
		Status    int
	}
	if err := site.Table("channels").Select("id, used_quota, status").Where("id IN ?", ids).Scan(&siteChs).Error; err != nil || len(siteChs) != len(ids) {
		t.Fatalf("站点渠道 %v 读不到（err=%v, got=%+v）", ids, err, siteChs)
	}
	if !reset && resumeDay == "" {
		for _, c := range siteChs {
			if c.UsedQuota != 0 {
				t.Fatalf("站点渠道 %d 已有 used_quota=%d，不重复 mock", c.Id, c.UsedQuota)
			}
		}
		var siteLogs int64
		site.Table("logs").Where("channel_id IN ?", ids).Count(&siteLogs)
		if siteLogs > 0 {
			t.Fatalf("站点渠道 %v 已有 %d 条日志，不重复 mock", ids, siteLogs)
		}
	}
	// 归属样例：沿用站点上已有消费日志的用户/令牌字段（user_id/token_name 仅供
	// 展示，落库归属由本系统的渠道映射决定）。
	var sample struct {
		UserID              int
		Username, TokenName string
		TokenID             int
	}
	site.Table("logs").Where("type = ?", newapi.LogTypeConsume).
		Select("user_id, username, token_name, token_id").Order("id DESC").Limit(1).Scan(&sample)
	if sample.Username == "" {
		sample.UserID, sample.Username, sample.TokenID = 1, "root", 0
	}
	t.Logf("站点日志归属样例：user=%d(%s) token=%d(%s)", sample.UserID, sample.Username, sample.TokenID, sample.TokenName)

	var cursor models.RequestLogCursor
	if err := orm.First(&cursor, "pool_id = ?", pool.Id).Error; err != nil {
		t.Fatalf("读请求日志游标（pool %d）：%v", pool.Id, err)
	}
	if cursor.Unsupported {
		t.Fatalf("站点被标记为不支持日志导出，无法落请求日志")
	}
	t.Logf("当前请求日志游标：%d（将回拨到 mock 窗口起点）", cursor.CursorAt)

	// ---- RESET 模式：撤掉此前（中断的）apply 落下的全部 mock 账目——账单、
	// 结账流水、出账台账、批次水位、快照列与站点侧 mock 日志/计数器。只允许
	// 撤本工具自己的数据：每条结账流水的备注都必须是本工具的 Mock 备注。----
	if reset {
		var stts []models.Settlement
		orm.Unscoped().Where("user_id = ?", supply.OwnerUserId).Find(&stts)
		for _, s := range stts {
			if !strings.HasPrefix(s.Note, mockNote) {
				t.Fatalf("RESET 拒绝：结账 %d 的备注不是本工具的 Mock 备注（%q），请人工处理", s.Id, s.Note)
			}
		}
		var myBills []models.SettleBill
		orm.Unscoped().Where("supply_id = ?", supply.Id).Find(&myBills)
		known := map[int]bool{}
		for _, s := range stts {
			known[int(s.Id)] = true
		}
		for _, b := range myBills {
			if b.Status != models.BillUnsettled && !known[b.SettlementId] {
				t.Fatalf("RESET 拒绝：账单 %s 指向未知结账 %d，请人工处理", b.BillDate, b.SettlementId)
			}
		}
		if err := orm.Transaction(func(tx *gorm.DB) error {
			if len(myBills) > 0 {
				if err := tx.Exec("DELETE d FROM nasub_settle_bill_channel d JOIN nasub_settle_bill b ON b.id = d.bill_id WHERE b.supply_id = ?", supply.Id).Error; err != nil {
					return err
				}
				// Unscoped：SettleBill/Settlement 都带软删列，而 (批次, 账单日)
				// 的唯一索引不会随软删让位——必须物理删除，否则下一轮 insert
				// 撞索引，出账分块整块回滚。
				if err := tx.Unscoped().Where("supply_id = ?", supply.Id).Delete(&models.SettleBill{}).Error; err != nil {
					return err
				}
			}
			if len(stts) > 0 {
				if err := tx.Unscoped().Where("user_id = ?", supply.OwnerUserId).Delete(&models.Settlement{}).Error; err != nil {
					return err
				}
			}
			if err := tx.Unscoped().Where("bill_date IN ?", dayStrings(dayList)).Delete(&models.SettleRun{}).Error; err != nil {
				return err
			}
			if err := tx.Exec("UPDATE nasub_supply SET billed_quota = 0, billed_at = 0 WHERE id = ?", supply.Id).Error; err != nil {
				return err
			}
			if err := tx.Exec("DELETE FROM nasub_request_log WHERE supply_id = ?", supply.Id).Error; err != nil {
				return err
			}
			return tx.Exec("UPDATE nasub_channel SET cached_used_quota = 0 WHERE supply_id = ?", supply.Id).Error
		}); err != nil {
			t.Fatalf("RESET 清账目：%v", err)
		}
		if err := site.Transaction(func(tx *gorm.DB) error {
			if err := tx.Exec("DELETE FROM logs WHERE channel_id IN ?", ids).Error; err != nil {
				return err
			}
			return tx.Exec("UPDATE channels SET used_quota = 0 WHERE id IN ?", ids).Error
		}); err != nil {
			t.Fatalf("RESET 清站点侧：%v", err)
		}
		if err := site.Exec("PRAGMA wal_checkpoint(TRUNCATE)").Error; err != nil {
			t.Fatalf("RESET 站点 WAL checkpoint：%v", err)
		}
		t.Logf("── RESET 完成：本批次的 %d 账单 / %d 结账 / 台账 / 水位 / 快照列 / 站点侧 mock 日志与计数器已全部撤除 ──",
			len(myBills), len(stts))
		return
	}

	// ---- 干净白纸检查（非 RESET 才走到这里）----
	if resumeDay == "" && (bills0 > 0 || settles0 > 0 || details0 > 0) {
		t.Fatalf("批次 %s 已有账目（bills=%d settlements=%d details=%d），不重复 mock；要接着造设 NASUB_MOCK_FROM，要重来先跑 NASUB_MOCK_RESET=1", supplyLabel, bills0, settles0, details0)
	}

	if !apply {
		t.Log("── 预检通过（未写任何数据）。设 NASUB_MOCK_APPLY=1 执行 mock ──")
		return
	}

	// ================= 以下开始写库 =================

	// 重置空转台账，让补造的每日出账轮可以领到自己的台账行。Unscoped：
	// SettleRun 内嵌软删列，普通 Delete 只会标记删除。
	if err := orm.Unscoped().Where("id IN ?", staleRuns).Delete(&models.SettleRun{}).Error; err != nil {
		t.Fatalf("重置零值台账：%v", err)
	}

	// 消耗计划：确定性伪随机，站点侧一次请求一行日志（token 额度按 token 数的
	// 固定倍率折算，和站点的计费形状一致），渠道计数器逐日累加。
	rng := rand.New(rand.NewSource(20261205))
	plan := map[string][]mockReq{}                  // 账单日 → 当天的请求（UTC 日内）
	cumulative := map[int]int64{}                   // nasub 渠道 id → 截至当日的累计消耗（站点口径）
	cumByDay := make([]map[int]int64, len(dayList)) // 每个账单日收尾时的累计（续造的接缝）
	for i, d := range dayList {
		day := d.Format("2006-01-02")
		base := time.Date(d.Year(), d.Month(), d.Day(), 6, 0, 0, 0, time.UTC).Unix()
		for _, ch := range chs {
			remoteID := remoteOf[int(ch.Id)]
			n := 18 + rng.Intn(26)
			for k := 0; k < n; k++ {
				at := base + rng.Int63n(int64(17*3600+1800))
				pt := int64(800 + rng.Intn(5200))
				ct := int64(100 + rng.Intn(1900))
				plan[day] = append(plan[day], mockReq{
					chID: int64(ch.Id), remoteID: int64(remoteID), at: at,
					pt: pt, ct: ct, quota: pt*3 + ct*12, // token × 固定倍率（quota 单位）
					useTime: 1 + rng.Int63n(19), model: modelOf(mappingOf[int(ch.Id)], int(ch.Id)), stream: rng.Intn(2) == 0,
				})
			}
		}
		sortReq(plan[day])
		for _, r := range plan[day] {
			cumulative[int(r.chID)] += r.quota
		}
		cumByDay[i] = make(map[int]int64, len(cumulative))
		for k, v := range cumulative {
			cumByDay[i][k] = v
		}
	}

	// 续造接缝：站点的计数器与日志必须正好停在上一个账单日收尾——计数器拨回
	// 该值，FROM 起点之后的半截 mock 日志清掉（都出自本工具，恒可重放）。
	if resumeDay != "" {
		before := cumByDay[dayIndex-1]
		var sumBefore int64
		for _, v := range before {
			sumBefore += v
		}
		var billed models.SettleBill
		if err := orm.Where("supply_id = ?", supply.Id).Order("bill_date DESC").First(&billed).Error; err != nil {
			t.Fatalf("读最后一条已有账单：%v", err)
		}
		if math.Abs(billed.QuotaEnd-float64(sumBefore)) > 1e-6 {
			t.Fatalf("续造接缝不齐：最后账单期末 %g ≠ 计划截至 %s 的累计 %d", billed.QuotaEnd, dayList[dayIndex-1].Format("2006-01-02"), sumBefore)
		}
		fromStart := time.Date(dayList[dayIndex].Year(), dayList[dayIndex].Month(), dayList[dayIndex].Day(), 0, 0, 0, 0, time.UTC).Unix()
		if err := site.Transaction(func(tx *gorm.DB) error {
			if err := tx.Exec("DELETE FROM logs WHERE channel_id IN ? AND created_at >= ?", ids, fromStart).Error; err != nil {
				return err
			}
			for _, ch := range chs {
				if err := tx.Exec("UPDATE channels SET used_quota = ? WHERE id = ?",
					before[int(ch.Id)], remoteOf[int(ch.Id)]).Error; err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			t.Fatalf("续造接缝整备：%v", err)
		}
		t.Logf("接缝整备完成：站点计数器拨回截至 %s 的累计（合计 %d），FROM 起的半截日志已清",
			dayList[dayIndex-1].Format("2006-01-02"), sumBefore)
	}

	// 每日一轮回放真实节奏：站点计数器+日志 → 快照同步 → 00:05 出账 → 结账。
	unit := 1 / qpu
	logID := int64(0)
	site.Table("logs").Select("COALESCE(MAX(id),0)").Scan(&logID)
	var lastDay = dayList[len(dayList)-1].Format("2006-01-02")
	var bills []models.SettleBill
	if resumeDay != "" {
		orm.Where("supply_id = ?", supply.Id).Order("bill_date").Find(&bills)
	}
	for i, d := range dayList {
		if i < dayIndex {
			continue // 已完成的天
		}
		day := d.Format("2006-01-02")
		reqs := plan[day]

		// (a) 站点侧：落当天消费日志，并把渠道计数器推到累计值（一次事务）。
		err := site.Transaction(func(tx *gorm.DB) error {
			for _, r := range reqs {
				logID++
				if err := tx.Exec(`INSERT INTO logs (id, user_id, created_at, type, content, username, token_name,
					model_name, quota, prompt_tokens, completion_tokens, use_time, is_stream, channel_id, token_id, "group", ip, other)
					VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
					logID, sample.UserID, r.at, newapi.LogTypeConsume, consumeContent(r.model, r.pt, r.ct),
					sample.Username, sample.TokenName, r.model, r.quota, r.pt, r.ct, r.useTime, boolToInt(r.stream),
					r.remoteID, sample.TokenID, "", "", "{}").Error; err != nil {
					return err
				}
			}
			for _, ch := range chs {
				if err := tx.Exec("UPDATE channels SET used_quota = ? WHERE id = ?",
					cumByDay[i][int(ch.Id)], remoteOf[int(ch.Id)]).Error; err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("站点侧 mock %s：%v", day, err)
		}
		// 提交即落盘（TRUNCATE 掉 WAL），并用一条全新连接读回——杜绝任何
		// 「事务提交了但页面还在 WAL 里被后续写覆盖」一类的玄学。
		if err := site.Exec("PRAGMA wal_checkpoint(TRUNCATE)").Error; err != nil {
			t.Fatalf("站点 WAL checkpoint %s：%v", day, err)
		}
		fresh, err := gorm.Open(sqlite.Open("file:"+mockEnv("NASUB_MOCK_SITE_DB", "")+"?mode=ro"),
			&gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
		if err != nil {
			t.Fatalf("重开站点库 %s：%v", day, err)
		}
		for _, ch := range chs {
			var got int64
			fresh.Table("channels").Select("used_quota").Where("id = ?", remoteOf[int(ch.Id)]).Scan(&got)
			if want := cumByDay[i][int(ch.Id)]; got != want {
				t.Fatalf("站点计数器落盘校验失败 %s 渠道 %d：库里 %d ≠ 计划 %d", day, remoteOf[int(ch.Id)], got, want)
			}
		}

		// (b) 快照同步：与 pusher 的一趟刷新同构——live 读（readStates 的
		// api.Channel）→ CacheStates（投放 state_json）→ 按本趟新载的映射
		// RowsOf + fresh 覆盖 → Resolve → Merged → WriteSnapshots。映射必须
		// 每趟重载：Mapping 里的 Placements 是入趟时的投放缓存，RowsOf 读的
		// 就是它——拿趟前载的旧映射会同步出旧读数。
		live := map[channels.PoolChannel]newapi.Channel{}
		dayMs := make([]channels.Mapping, 0, len(ms))
		for _, ch := range chs {
			m, err := channels.MappingOne(ctx, orm, int(ch.Id), channels.Filter{})
			if err != nil {
				t.Fatalf("重载渠道 %d 映射 %s：%v", ch.Id, day, err)
			}
			dayMs = append(dayMs, m)
			for _, pl := range m.Placements {
				if pl.State != "created" {
					continue
				}
				c, err := api.Channel(ctx, pl.NewAPIID)
				if err != nil {
					t.Fatalf("读站点渠道 %d：%v", pl.NewAPIID, err)
				}
				if c.UsedQuota != cumByDay[i][remoteKey(remoteOf, pl.NewAPIID)] {
					t.Fatalf("站点 API 读数滞后 %s 渠道 %d：API=%d ≠ 库=%d", day, pl.NewAPIID,
						c.UsedQuota, cumByDay[i][remoteKey(remoteOf, pl.NewAPIID)])
				}
				if _, err := channels.CacheStates(ctx, orm, pl.PoolID, map[int]*newapi.Channel{pl.NewAPIID: &c}); err != nil {
					t.Fatalf("缓存站点渠道 %d 状态：%v", pl.NewAPIID, err)
				}
				live[channels.PoolChannel{PoolID: pl.PoolID, NewAPIID: pl.NewAPIID}] = c
			}
		}
		found, down := channels.RowsOf(dayMs, pools)
		for pc, c := range live { // fresh 覆盖——pusher.snapshots 的同一行
			found[pc] = c
		}
		batch := make([]channels.SnapshotRow, 0, len(dayMs))
		for _, m := range dayMs {
			tg := channels.ResolveOf(m, found, down, pools)
			c, _ := channels.MergedOf(pools, tg)
			batch = append(batch, channels.SnapshotRow{ChannelID: m.ChannelID,
				Snapshot: channels.Snapshot{Status: c.Status, UsedQuota: c.UsedQuota}})
		}
		if err := channels.WriteSnapshots(ctx, orm, batch); err != nil {
			t.Fatalf("快照同步 %s：%v", day, err)
		}
		// 快照列必须与计划一致（合并口径=本池即主池，因子恒 1）。
		for _, ch := range chs {
			var got float64
			orm.Unscoped().Model(&models.Channel{}).Where("id = ?", ch.Id).
				Select("COALESCE(cached_used_quota,0)").Scan(&got)
			if want := float64(cumByDay[i][int(ch.Id)]); math.Abs(got-want) > 1e-6 {
				t.Fatalf("快照同步 %s 渠道 %d：列里 %g ≠ 计划 %d", day, ch.Id, got, int64(want))
			}
		}

		// (c) 每日出账：真实 FreezeDailyBills，时钟拨到次日 UTC 00:05；
		// 额度单位取站点的 QuotaPerUnit（生产由 runtime.Pools 提供）。
		freezeAt := time.Date(d.Year(), d.Month(), d.Day(), 0, 5, 0, 0, time.UTC).AddDate(0, 0, 1)
		savedNow, savedUnit := dailyNow, homeUnitOverride
		dailyNow = func() time.Time { return freezeAt }
		homeUnitOverride = unit
		n, err := FreezeDailyBills(ctx, orm)
		dailyNow, homeUnitOverride = savedNow, savedUnit
		if err != nil {
			t.Fatalf("每日出账 %s：%v", day, err)
		}
		if n != 1 {
			t.Fatalf("账单日 %s 应恰好出 1 条批次账单，实际 %d 条", day, n)
		}
		var bill models.SettleBill
		if err := orm.Where("supply_id = ? AND bill_date = ?", supply.Id, day).First(&bill).Error; err != nil {
			t.Fatalf("读回账单 %s：%v", day, err)
		}
		bills = append(bills, bill)
		t.Logf("账单日 %s：读数 %g → %g，面额 $%.6f × 折扣 %g = 应付 $%.6f（%d 渠道）",
			day, bill.QuotaStart, bill.QuotaEnd, bill.FaceUsd, bill.Rate, bill.PayableUsd, bill.ChannelCount)

		// (d) 结账登记（除最后一天）：真实 RecordSettlement，补记期间口径，
		// 支付金额 = 应付 ÷ 汇率（两位小数，与结算弹窗的自动金额一致）。
		if day == lastDay {
			t.Logf("账单日 %s 的账单留给「结算」弹窗实测（未结）", day)
			continue
		}
		amount := math.Round(bill.PayableUsd/mockExchange*100) / 100
		paidAt := freezeAt.Add(12 * time.Hour) // 出账次日的日间（本地下午）
		req := dto.SettlementReq{Id: settleUser, AmountUsd: amount,
			ExchangeRate: mockExchange, Note: mockNote + " " + day, PaidAt: paidAt.Unix(),
			BillIds: []int{bill.Id}}
		sup := Suppliers{Service: sdksvc.Service{Orm: orm}}
		if err := sup.RecordSettlement(ctx, channels.Caller{UserID: mockActorID, Username: mockActor, AllData: true},
			req, mockActorID, mockActor); err != nil {
			t.Fatalf("登记结账 %s：%v", day, err)
		}
	}

	// (e) 请求日志落库：回拨游标到 mock 窗口起点，用生产 Syncer + 站点导出流
	// 追平——既有批次的日志按明细键去重，只会补进这个批次的行。
	windowStart := dayList[0].Unix()
	if err := orm.Model(&models.RequestLogCursor{}).Where("pool_id = ?", pool.Id).
		Update("cursor_at", windowStart).Error; err != nil {
		t.Fatalf("回拨请求日志游标：%v", err)
	}
	syncer := &requestlog.Syncer{DB: orm}
	now := time.Now().Unix()
	storedTotal := int64(0)
	for i := 0; i < 500; i++ { // 窗口上限即护栏：6 天 ≈ 150 个小时窗
		plan2, err := syncer.Plan(ctx, int64(pool.Id), now)
		if err != nil {
			t.Fatalf("请求日志窗口计划：%v", err)
		}
		if plan2.Hi <= plan2.Lo {
			break
		}
		stat, err := api.StreamLogs(ctx, plan2.Lo, plan2.Hi, func(r newapi.LogRow) error {
			return syncer.Take(ctx, int64(pool.Id), r)
		})
		if errors.Is(err, newapi.ErrExportUnsupported) {
			t.Fatalf("站点不支持 /api/log/export")
		}
		stored, cerr := syncer.Commit(ctx, int64(pool.Id), plan2, stat.Served, err == nil && stat.Complete(),
			err != nil && !errors.Is(err, requestlog.ErrWindowFull))
		if cerr != nil {
			t.Fatalf("请求日志窗口提交：%v", cerr)
		}
		storedTotal += stored
		if err != nil && !errors.Is(err, requestlog.ErrWindowFull) {
			syncer.Fail(ctx, int64(pool.Id), err)
			t.Fatalf("请求日志导出失败：%v", err)
		}
		if !errors.Is(err, requestlog.ErrWindowFull) && !plan2.CatchUp {
			break
		}
	}
	t.Logf("请求日志落库：新存 %d 行（含既有批次的去重重读）", storedTotal)

	// ================= 一致性校验 =================
	verifyMock(t, orm, site, supply.Id, settleUser, remoteOf, dayList, unit)

	t.Log("── mock 完成。docker start nasub-goadmin 恢复后台任务 ──")
}

// modelOf takes the mapping's local spec models (运营者刚写入的权威意图).
func modelOf(m channels.Mapping, chID int) string {
	sp := channels.ParseSpec(m.Spec)
	if sp.Models != "" {
		if i := strings.Index(sp.Models, ","); i > 0 {
			return sp.Models[:i]
		}
		return sp.Models
	}
	return fmt.Sprintf("model-%d", chID)
}

// consumeContent mimics the site's own consume-log text (只做展示，不入账).
func consumeContent(model string, pt, ct int64) string {
	return fmt.Sprintf("模型倍率 1.00，分组倍率 1.00，%.2f + %.2f（提示 %d + 补全 %d）",
		float64(pt)/1e6*1, float64(ct)/1e6*2, pt, ct)
}

// mockReq is one mocked site-side request: one consume log at the site and one
// quota increment of its channel counter.
type mockReq struct {
	chID, remoteID, at, pt, ct, quota, useTime int64
	model                                      string
	stream                                     bool
}

func sortReq(rs []mockReq) {
	sort.Slice(rs, func(i, j int) bool { return rs[i].at < rs[j].at })
}

func sortedInts(m map[int]bool) []int {
	out := make([]int, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Ints(out)
	return out
}

func dayStrings(days []time.Time) []string {
	out := make([]string, 0, len(days))
	for _, d := range days {
		out = append(out, d.Format("2006-01-02"))
	}
	return out
}

func boolToInt(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// remoteKey 反查站点渠道 id 对应的本系统渠道 id（用于读数校验）。
func remoteKey(remoteOf map[int]int, remoteID int) int {
	for chID, r := range remoteOf {
		if r == remoteID {
			return chID
		}
	}
	return 0
}

// verifyMock 逐条断言账目恒等式，并打印给人工复核的账目表。
func verifyMock(t *testing.T, orm, site *gorm.DB, supplyID, settleUser int, remoteOf map[int]int, days []time.Time, unit float64) {
	var bills []models.SettleBill
	if err := orm.Where("supply_id = ?", supplyID).Order("bill_date").Find(&bills).Error; err != nil || len(bills) != len(days) {
		t.Fatalf("账单数不符：got %d want %d（err=%v）", len(bills), len(days), err)
	}
	prevEnd := 0.0
	for _, b := range bills {
		if math.Abs(b.QuotaStart-prevEnd) > 1e-9 {
			t.Fatalf("账单 %s 期初 %g ≠ 上一条期末 %g", b.BillDate, b.QuotaStart, prevEnd)
		}
		if b.QuotaEnd <= b.QuotaStart {
			t.Fatalf("账单 %s 读数不增（%g → %g）", b.BillDate, b.QuotaStart, b.QuotaEnd)
		}
		if math.Abs(b.PayableUsd-b.FaceUsd*b.Rate) > 1e-9 {
			t.Fatalf("账单 %s 应付 ≠ 面额×折扣", b.BillDate)
		}
		prevEnd = b.QuotaEnd
		// 明细：每渠道一条链，合计面额 = 账单面额，合计读数增量 = 账单增量。
		var ds []models.SettleBillChannel
		if err := orm.Where("bill_id = ?", b.Id).Order("id").Find(&ds).Error; err != nil {
			t.Fatalf("读明细 %s：%v", b.BillDate, err)
		}
		face, delta := 0.0, 0.0
		for _, d := range ds {
			if d.QuotaEnd <= d.QuotaStart {
				t.Fatalf("账单 %s 明细渠道 %d 读数不增", b.BillDate, d.ChannelId)
			}
			face += d.FaceUsd
			delta += d.QuotaEnd - d.QuotaStart
		}
		if len(ds) > 0 && math.Abs(face-b.FaceUsd) > 1e-6 {
			t.Fatalf("账单 %s 明细面额合计 %.6f ≠ 面额 %.6f", b.BillDate, face, b.FaceUsd)
		}
		if len(ds) > 0 && math.Abs(delta-(b.QuotaEnd-b.QuotaStart)) > 1e-6 {
			t.Fatalf("账单 %s 明细读数增量 %.6f ≠ 账单增量 %.6f", b.BillDate, delta, b.QuotaEnd-b.QuotaStart)
		}
		t.Logf("账单 %s：%d 渠道明细，面额合计 $%.6f ✓", b.BillDate, len(ds), face)
	}
	// 水位：主表已出账读数 = 最后一条账单的期末 = 渠道读数合计。
	var wm float64
	orm.Model(&models.Supply{}).Where("id = ?", supplyID).Select("billed_quota").Scan(&wm)
	if math.Abs(wm-prevEnd) > 1e-9 {
		t.Fatalf("批次水位 %g ≠ 最后账单期末 %g", wm, prevEnd)
	}
	var chSum float64
	orm.Model(&models.Channel{}).Unscoped().Where("supply_id = ?", supplyID).
		Select("COALESCE(SUM(cached_used_quota),0)").Scan(&chSum)
	if math.Abs(chSum-wm) > 1e-6 {
		t.Fatalf("渠道读数合计 %g ≠ 批次水位 %g", chSum, wm)
	}
	// 请求日志：这个批次的日志 quota 合计 = 站点日志 quota 合计 = 批次总增量
	// （渠道从 0 起步，整条消耗都应被日志背书）。
	remoteIDs := make([]int, 0, len(remoteOf))
	for _, r := range remoteOf {
		remoteIDs = append(remoteIDs, r)
	}
	var siteQuota int64
	if err := site.Table("logs").Where("channel_id IN ? AND type = ?", remoteIDs, newapi.LogTypeConsume).
		Select("COALESCE(SUM(quota),0)").Scan(&siteQuota).Error; err != nil {
		t.Fatalf("站点日志合计：%v", err)
	}
	ids := make([]int64, 0, len(remoteOf))
	for chID := range remoteOf {
		ids = append(ids, int64(chID))
	}
	var logQuota int64
	if err := orm.Table("nasub_request_log").Where("supply_id = ?", supplyID).
		Select("COALESCE(SUM(quota),0)").Scan(&logQuota).Error; err != nil {
		t.Fatalf("落库日志合计：%v", err)
	}
	var logRows int64
	orm.Table("nasub_request_log").Where("supply_id = ?", supplyID).Count(&logRows)
	if logQuota != siteQuota || int64(math.Round(chSum)) != siteQuota {
		t.Fatalf("金额恒等式不成立：落库日志 quota=%d，站点日志 quota=%d，批次消耗读数=%.0f", logQuota, siteQuota, chSum)
	}
	t.Logf("金额恒等式 ✓：落库日志 %d 行 quota=%d = 站点日志 quota=%d = 批次消耗 %g quota（=$%.6f）",
		logRows, logQuota, siteQuota, chSum, chSum*unit)

	// 结账日志：这个批次除最后一天外的账单都应已结算并指向结账流水，数字对
	// 得上。结账记在其结算对象名下（子供应商的账单记在总代名下），且结账↔账
	// 单按 settlement_id 对位——不依赖录入顺序，也不看结算对象名下的其他流水。
	var stts []models.Settlement
	if err := orm.Where("user_id = ?", settleUser).Order("id").Find(&stts).Error; err != nil {
		t.Fatalf("读结账流水：%v", err)
	}
	sttByID := make(map[int]models.Settlement, len(stts))
	for _, s := range stts {
		sttByID[int(s.Id)] = s
	}
	bySettlement := map[int][]models.SettleBill{}
	for _, b := range bills {
		if b.Status != models.BillSettled {
			continue
		}
		if b.SettlementId <= 0 || b.SettledAt == nil {
			t.Fatalf("账单 %s 已结却没指向结账流水（settlement=%d）", b.BillDate, b.SettlementId)
		}
		bySettlement[b.SettlementId] = append(bySettlement[b.SettlementId], b)
	}
	if len(bySettlement) != len(bills)-1 {
		t.Fatalf("已结账单应落在 %d 笔结账里，实际 %d 笔", len(bills)-1, len(bySettlement))
	}
	var unsettled int64
	orm.Model(&models.SettleBill{}).Where("supply_id = ? AND status = ?", supplyID, models.BillUnsettled).Count(&unsettled)
	if unsettled != 1 {
		t.Fatalf("应留 1 条未结算账单，实际 %d", unsettled)
	}
	var sumUsed, sumSettle, sumAmount float64
	for sid, mine := range bySettlement {
		s, ok := sttByID[sid]
		if !ok {
			t.Fatalf("账单指向的结账 %d 不存在（不在这个结算对象名下）", sid)
		}
		face, payable := 0.0, 0.0
		for _, b := range mine {
			face += b.FaceUsd
			payable += b.PayableUsd
		}
		if math.Abs(s.UsedUsd-face) > 1e-9 || math.Abs(s.SettleUsd-payable) > 1e-9 {
			t.Fatalf("结账 %d 的消耗/面额与账单冻结值不符", s.Id)
		}
		if math.Abs(s.AmountUsd-math.Round(s.SettleUsd/mockExchange*100)/100) > 0.011 {
			t.Fatalf("结账 %d 支付金额 %.2f ≠ 面额÷汇率", s.Id, s.AmountUsd)
		}
		if s.PaidAt == nil || s.ReversesId != 0 {
			t.Fatalf("结账 %d 期间/冲销字段异常", s.Id)
		}
		sumUsed += s.UsedUsd
		sumSettle += s.SettleUsd
		sumAmount += s.AmountUsd
		t.Logf("结账 #%d（%s 账单）：消耗 $%.6f，面额 $%.6f，汇率 %g，支付 $%.2f，期间 %s",
			s.Id, mine[0].BillDate, s.UsedUsd, s.SettleUsd, s.ExchangeRate, s.AmountUsd, s.PaidAt.Format("2006-01-02 15:04"))
	}
	last := bills[len(bills)-1]
	if last.Status != models.BillUnsettled {
		t.Fatalf("最后一条账单应保持未结算")
	}
	t.Logf("结账日志合计（%d 笔）：消耗 $%.6f，面额 $%.6f，支付 $%.2f；另有 %s 账单 $%.6f 待结",
		len(bySettlement), sumUsed, sumSettle, sumAmount, last.BillDate, last.PayableUsd)
	// 台账：每个 mock 日一条 done。
	var runs int64
	orm.Model(&models.SettleRun{}).Where("bill_date IN ? AND status = ?", dayStrings(days), models.RunDone).Count(&runs)
	if runs != int64(len(days)) {
		t.Fatalf("出账台账 %d 条 ≠ %d 天", runs, len(days))
	}
}
