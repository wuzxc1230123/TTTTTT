package version

import (
	"encoding/json"
	"fmt"
	"log"
	"runtime"
	"strings"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 结账口径切换到渠道主表（上传批次）。
//
// 结构：nasub_supply 加出账水位（billed_quota / billed_at）；nasub_settle_bill
// 改批次口径（supply_id + 冻结标签，唯一索引 uniq_bill_date 换成
// uniq_supply_date）；新表 nasub_settle_run（每日出账的运行台账）。
//
// 数据（一次性清理，每步幂等可重跑；删了什么、结转了什么记进审计日志）：
//  1. 渠道必挂批次——无主表的存量渠道（supply_id 为空，或指向不存在的批次）
//     连同投放、账单核对行、其账单与旧冻结明细一并删除：它们在新口径下无
//     从出账，留着就是死账。站点上已推送的远端渠道不在这里删（迁移不碰
//     站点），清单写进审计日志，由运营到站点清理；
//  2. 错误账单——归属人没有供应商档案的（永远结不了）、已结算却找不到结账
//     流水的、渠道已不存在的旧冻结明细：删除。结账流水本身不动；
//  3. 其余未结算的渠道账单按批次合并成一条期初批次账单（面额与应付取冻
//     结值之和，折扣 = 应付 ÷ 面额），旧行标「已结转」；
//  4. 初始化每个批次的出账水位 = 各渠道最新账单的期末读数之和（没有账单
//     的退回旧口径的结算水位）——切换不多算、不漏算；
//  5. 批次 group_id 为空的按子渠道模板回填（折扣随批次的分组走）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1803400000000NasubSupplyBills)
}

func _1803400000000NasubSupplyBills(db *gorm.DB, version string) error {
	// 结构变更：MySQL 的 DDL 隐式提交，不进事务。
	if err := db.AutoMigrate(&models.Supply{}, &models.SettleBill{}, &models.SettleRun{}); err != nil {
		return err
	}
	// 旧唯一索引 (channel_id, bill_date) 留着会把同一天的批次账单（channel_id
	// 都是 0）挡在插入之外；AutoMigrate 只建不删，这里显式摘掉。
	if db.Migrator().HasIndex(&models.SettleBill{}, "uniq_bill_date") {
		if err := db.Migrator().DropIndex(&models.SettleBill{}, "uniq_bill_date"); err != nil {
			return err
		}
	}
	// 数据清理与结转同事务提交，连迁移完成行一起：中途失败整体回滚，重跑
	// 从头再来（每步幂等）。
	return db.Transaction(func(tx *gorm.DB) error {
		report, err := cutoverToSupplyBills(tx)
		if err != nil {
			return err
		}
		detail, _ := json.Marshal(report)
		log.Printf("nasub settle cutover (%s): %s", version, detail)
		if err := tx.Create(&models.AuditLog{ActorName: "system", Action: "settle.cutover",
			TargetType: "migration", TargetId: version, Success: true, Detail: detail}).Error; err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}

// cutoverReport is what the cutover did, kept in the audit log.
type cutoverReport struct {
	// GroupBackfilled：补上分组的批次数；Watermarks：初始化了出账水位的批次数。
	GroupBackfilled int64 `json:"group_backfilled"`
	Watermarks      int64 `json:"watermarks"`
	// 渠道已不存在的投放 / 账单核对行 / 旧冻结明细。
	OrphanPlacements int64 `json:"orphan_placements"`
	OrphanChecks     int64 `json:"orphan_bill_checks"`
	OrphanItems      int64 `json:"orphan_items"`
	// 无主表渠道：删掉的渠道数，及其带走的投放、账单核对行、账单与旧冻结明细。
	PurgedChannels int64 `json:"purged_channels"`
	PurgedChecks   int64 `json:"purged_bill_checks"`
	PurgedBills    int64 `json:"purged_channel_bills"`
	PurgedItems    int64 `json:"purged_channel_items"`
	// DeadBills：归属人不是供应商的、已结算却找不到结账流水的渠道账单。
	DeadBills int64 `json:"dead_bills"`
	// RolledBills 条未结算渠道账单并成了 OpeningBills 条期初批次账单。
	RolledBills  int64 `json:"rolled_bills"`
	OpeningBills int64 `json:"opening_bills"`
	// PurgedRemote 列出被删渠道里已推送到站点的远端渠道——迁移不碰站点，
	// 需人工清理；PurgedRemoteTotal 是总数，清单最多留 purgeRemoteListMax 条。
	PurgedRemote      []purgedRemote `json:"purged_remote,omitempty"`
	PurgedRemoteTotal int64          `json:"purged_remote_total"`
}

type purgedRemote struct {
	ChannelId int    `json:"channel_id"`
	PoolId    int64  `json:"pool_id"`
	NewApiId  int    `json:"new_api_channel_id"`
	Name      string `json:"name"`
}

const purgeRemoteListMax = 500

// cutoverChunk bounds one step's id list (the deletions' IN lists and the
// watermark CASE statements).
const cutoverChunk = 500

// legacyGrain selects the channel-grain bills written before the cutover
// (a NULL on the databases that predate the column, 0 where the Go zero was
// written). bill is how the statement names the bill table — the alias in a
// join, the table name in a DELETE — because nasub_channel carries a
// supply_id column too and a bare name is ambiguous the moment they join.
func legacyGrain(bill string) string {
	return "(" + bill + ".supply_id IS NULL OR " + bill + ".supply_id = 0)"
}

func cutoverToSupplyBills(tx *gorm.DB) (*cutoverReport, error) {
	r := &cutoverReport{}
	steps := []struct {
		name string
		run  func() error
	}{
		{"group backfill", func() error { return backfillSupplyGroups(tx, r) }},
		{"orphan rows", func() error { return purgeOrphanRows(tx, r) }},
		{"master-less channels", func() error { return purgeMasterlessChannels(tx, r) }},
		{"dead bills", func() error { return purgeDeadBills(tx, r) }},
		{"roll legacy bills", func() error { return rollLegacyBills(tx, r) }},
		{"watermarks", func() error { return initSupplyWatermarks(tx, r) }},
	}
	for _, s := range steps {
		if err := s.run(); err != nil {
			return nil, fmt.Errorf("settle cutover, %s: %w", s.name, err)
		}
	}
	return r, nil
}

// backfillSupplyGroups fills a batch's missing group from its channels'
// templates (the latest channel's — a batch's channels share one group): the
// settle rate follows the batch's group now, and a batch left at no group
// would silently read the face rate. The soft-delete columns are nullable:
// a row some import left at NULL is not deleted (NULL = 0 would drop it).
// 模板的分组绑定后来改为多选（group_ids 接管，group_id 列删除）：全新库
// 本就没有该列、无存量数据可回填——跳过（回填数记 0）。
func backfillSupplyGroups(tx *gorm.DB, r *cutoverReport) error {
	if !tx.Migrator().HasColumn("nasub_template", "group_id") {
		return nil
	}
	q := tx.Exec(`UPDATE nasub_supply SET group_id = (
			SELECT t.group_id FROM nasub_channel c
			JOIN nasub_template t ON t.id = c.template_id AND COALESCE(t.deleted_at, 0) = 0
			WHERE c.supply_id = nasub_supply.id AND COALESCE(c.deleted_at, 0) = 0
			ORDER BY c.id DESC LIMIT 1)
		WHERE (group_id IS NULL OR group_id = 0) AND COALESCE(nasub_supply.deleted_at, 0) = 0`)
	if q.Error != nil {
		return q.Error
	}
	r.GroupBackfilled = q.RowsAffected
	return nil
}

// purgeOrphanRows drops placements and bill-check rows whose channel is gone.
func purgeOrphanRows(tx *gorm.DB, r *cutoverReport) error {
	q := tx.Exec(`DELETE FROM nasub_channel_placement WHERE channel_id NOT IN (SELECT id FROM nasub_channel)`)
	if q.Error != nil {
		return q.Error
	}
	r.OrphanPlacements = q.RowsAffected
	q = tx.Exec(`DELETE FROM nasub_bill_check WHERE channel_id NOT IN (SELECT id FROM nasub_channel)`)
	if q.Error != nil {
		return q.Error
	}
	r.OrphanChecks = q.RowsAffected
	return nil
}

// purgeMasterlessChannels deletes every channel that hangs under no batch,
// with its placements, bill checks, bills and frozen settlement items. The
// remote channels it had pushed to the sites are listed for the operator: a
// migration makes no site calls.
func purgeMasterlessChannels(tx *gorm.DB, r *cutoverReport) error {
	cursor := 0
	for {
		var ids []int
		if err := tx.Raw(`SELECT id FROM nasub_channel
			WHERE id > ? AND (supply_id IS NULL OR supply_id NOT IN (SELECT id FROM nasub_supply))
			ORDER BY id LIMIT ?`, cursor, cutoverChunk).Scan(&ids).Error; err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		cursor = ids[len(ids)-1]
		var remotes []struct {
			ChannelId int
			PoolId    int64
			NewApiId  int
			Name      string
		}
		if err := tx.Raw(`SELECT p.channel_id, p.pool_id, p.newapi_channel_id AS new_api_id, c.name
			FROM nasub_channel_placement p JOIN nasub_channel c ON c.id = p.channel_id
			WHERE p.channel_id IN ? AND p.state = 'created' AND p.newapi_channel_id IS NOT NULL AND p.newapi_channel_id > 0`,
			ids).Scan(&remotes).Error; err != nil {
			return err
		}
		r.PurgedRemoteTotal += int64(len(remotes))
		for _, m := range remotes {
			if len(r.PurgedRemote) < purgeRemoteListMax {
				r.PurgedRemote = append(r.PurgedRemote, purgedRemote{ChannelId: m.ChannelId, PoolId: m.PoolId, NewApiId: m.NewApiId, Name: m.Name})
			}
		}
		// 投放先于渠道删（投放行没有级联）；每张表按 chunk 的 IN 列表硬删。
		for _, m := range []struct {
			model any
			count *int64
		}{
			{&models.ChannelPlacement{}, nil},
			{&models.BillCheck{}, &r.PurgedChecks},
			{&models.SettleBill{}, &r.PurgedBills},
			{&models.SettlementItem{}, &r.PurgedItems},
		} {
			q := tx.Unscoped().Where("channel_id IN ?", ids).Delete(m.model)
			if q.Error != nil {
				return q.Error
			}
			if m.count != nil {
				*m.count += q.RowsAffected
			}
		}
		q := tx.Unscoped().Where("id IN ?", ids).Delete(&models.Channel{})
		if q.Error != nil {
			return q.Error
		}
		r.PurgedChannels += q.RowsAffected
	}
}

// purgeDeadBills deletes the channel-grain bills that can never be settled
// or no longer say anything true: an owner without a portal profile has no
// settlement to belong to, a settled bill whose payment row is gone has no
// settlement it went through, and a bill whose channel row is gone can be
// rolled into no batch. Payments themselves are never touched.
func purgeDeadBills(tx *gorm.DB, r *cutoverReport) error {
	for _, stmt := range []struct {
		sql  string
		args []any
	}{
		{`DELETE FROM nasub_settle_bill WHERE ` + legacyGrain("nasub_settle_bill") +
			` AND owner_user_id NOT IN (SELECT user_id FROM nasub_portal_profile)`, nil},
		{`DELETE FROM nasub_settle_bill WHERE ` + legacyGrain("nasub_settle_bill") + ` AND status = ?
			AND NOT EXISTS (SELECT 1 FROM nasub_settlement s WHERE s.id = nasub_settle_bill.settlement_id)`,
			[]any{models.BillSettled}},
		{`DELETE FROM nasub_settle_bill WHERE ` + legacyGrain("nasub_settle_bill") + `
			AND NOT EXISTS (SELECT 1 FROM nasub_channel c WHERE c.id = nasub_settle_bill.channel_id)`, nil},
	} {
		q := tx.Exec(stmt.sql, stmt.args...)
		if q.Error != nil {
			return q.Error
		}
		r.DeadBills += q.RowsAffected
	}
	q := tx.Exec(`DELETE FROM nasub_settlement_item WHERE channel_id NOT IN (SELECT id FROM nasub_channel)`)
	if q.Error != nil {
		return q.Error
	}
	r.OrphanItems = q.RowsAffected
	return nil
}

// legacyLine is one channel-grain bill on its way into a batch bill.
type legacyLine struct {
	Id         int
	ChannelId  int
	SupplyId   int
	BillDate   string
	QuotaStart float64
	QuotaEnd   float64
	FaceUsd    float64
	PayableUsd float64
	WindowEnd  int64
}

// rollLegacyBills folds every batch's still-unsettled channel-grain bills
// into one opening batch bill: the frozen face and payable sums carry over
// as they are, the quota window spans the channels' first unsettled start
// to their last end, and the old rows turn「已结转」pointing at it. A rerun
// after a crash finds the opening bill already there and only finishes the
// marking.
func rollLegacyBills(tx *gorm.DB, r *cutoverReport) error {
	groups := map[int]string{}
	var gs []models.ChannelGroup
	if err := tx.Find(&gs).Error; err != nil {
		return err
	}
	for _, g := range gs {
		groups[g.Id] = g.Name
	}
	cursor := 0
	for {
		var supplyIDs []int
		if err := tx.Raw(`SELECT DISTINCT c.supply_id FROM nasub_settle_bill b
			JOIN nasub_channel c ON c.id = b.channel_id
			WHERE `+legacyGrain("b")+` AND b.status = ? AND c.supply_id > ?
			ORDER BY c.supply_id LIMIT ?`, models.BillUnsettled, cursor, cutoverChunk).Scan(&supplyIDs).Error; err != nil {
			return err
		}
		if len(supplyIDs) == 0 {
			return nil
		}
		cursor = supplyIDs[len(supplyIDs)-1]
		var supplies []models.Supply
		if err := tx.Unscoped().Where("id IN ?", supplyIDs).Find(&supplies).Error; err != nil {
			return err
		}
		byID := make(map[int]models.Supply, len(supplies))
		for _, s := range supplies {
			byID[s.Id] = s
		}
		var counts []struct {
			SupplyId int
			N        int64
		}
		if err := tx.Raw(`SELECT supply_id, COUNT(*) AS n FROM nasub_channel WHERE supply_id IN ? GROUP BY supply_id`,
			supplyIDs).Scan(&counts).Error; err != nil {
			return err
		}
		sizes := make(map[int]int, len(counts))
		for _, c := range counts {
			sizes[c.SupplyId] = int(c.N)
		}
		var lines []legacyLine
		if err := tx.Raw(`SELECT b.id, b.channel_id, c.supply_id, b.bill_date,
			b.quota_start, b.quota_end, b.face_usd, b.payable_usd, b.window_end
			FROM nasub_settle_bill b JOIN nasub_channel c ON c.id = b.channel_id
			WHERE `+legacyGrain("b")+` AND b.status = ? AND c.supply_id IN ?
			ORDER BY c.supply_id, b.channel_id, b.id`, models.BillUnsettled, supplyIDs).Scan(&lines).Error; err != nil {
			return err
		}
		for i := 0; i < len(lines); {
			j := i
			for j < len(lines) && lines[j].SupplyId == lines[i].SupplyId {
				j++
			}
			if err := rollOneSupply(tx, r, groups, byID[lines[i].SupplyId], sizes[lines[i].SupplyId], lines[i:j]); err != nil {
				return err
			}
			i = j
		}
	}
}

// rollOneSupply writes one batch's opening bill (unless an earlier attempt
// already did) and marks the lines rolled into it. lines come ordered by
// channel id then bill id: a channel's first line opens the window, its
// last closes it.
func rollOneSupply(tx *gorm.DB, r *cutoverReport, groups map[int]string, s models.Supply, size int, lines []legacyLine) error {
	if len(lines) == 0 {
		return nil
	}
	opening := models.SettleBill{OwnerUserId: s.OwnerUserId, SupplyId: s.Id, BillDate: lines[0].BillDate,
		SupplyLabel: s.Label, Type: s.Type, GroupId: int64(s.GroupID), GroupName: groups[s.GroupID],
		ChannelCount: size, Status: models.BillUnsettled}
	for i, l := range lines {
		opening.QuotaEnd += l.QuotaEnd
		opening.FaceUsd += l.FaceUsd
		opening.PayableUsd += l.PayableUsd
		if l.BillDate > opening.BillDate {
			opening.BillDate = l.BillDate
		}
		if l.WindowEnd > opening.WindowEnd {
			opening.WindowEnd = l.WindowEnd
		}
		if i == 0 || lines[i-1].ChannelId != l.ChannelId {
			opening.QuotaStart += l.QuotaStart
		}
	}
	opening.Rate = 1
	if opening.FaceUsd > 0 {
		opening.Rate = opening.PayableUsd / opening.FaceUsd
	}
	// (批次, 账单日) 唯一：上一轮中断前若已写入，这里读回它的 id，只把剩余
	// 的旧行标完——重跑不会再建一条。全部 Unscoped：旧行是 raw SQL 挑出来的
	// （deleted_at 为 NULL 的导入行也在内），带软删作用域的 UPDATE 会漏掉它们。
	var existing int64
	if err := tx.Unscoped().Model(&models.SettleBill{}).
		Where("supply_id = ? AND bill_date = ?", s.Id, opening.BillDate).Count(&existing).Error; err != nil {
		return err
	}
	if existing > 0 {
		var saved models.SettleBill
		if err := tx.Unscoped().Model(&models.SettleBill{}).
			Where("supply_id = ? AND bill_date = ?", s.Id, opening.BillDate).First(&saved).Error; err != nil {
			return err
		}
		opening.Id = saved.Id
	} else if err := tx.Create(&opening).Error; err != nil {
		return err
	} else {
		r.OpeningBills++
	}
	ids := make([]int, len(lines))
	for i, l := range lines {
		ids[i] = l.Id
	}
	u := tx.Unscoped().Model(&models.SettleBill{}).Where("id IN ? AND status = ?", ids, models.BillUnsettled).
		Updates(map[string]any{"status": models.BillRolled, "rolled_to": opening.Id})
	if u.Error != nil {
		return u.Error
	}
	r.RolledBills += u.RowsAffected
	return nil
}

// initSupplyWatermarks sets every batch's billing watermark to the sum of
// its channels' latest bill end — the reading the old per-channel chain
// stopped at — falling back, for a channel that has no bill yet, to the
// pre-bill settlement watermark. Only a batch the daily job has not moved
// yet (billed_at 0) is written, so a rerun never rewinds a live watermark.
func initSupplyWatermarks(tx *gorm.DB, r *cutoverReport) error {
	sums := map[int]float64{}
	cursor := 0
	for {
		var chs []struct {
			Id       int
			SupplyId int
		}
		if err := tx.Raw(`SELECT id, supply_id FROM nasub_channel WHERE id > ? ORDER BY id LIMIT ?`,
			cursor, 4*cutoverChunk).Scan(&chs).Error; err != nil {
			return err
		}
		if len(chs) == 0 {
			break
		}
		cursor = chs[len(chs)-1].Id
		ids := make([]int, 0, len(chs))
		for _, c := range chs {
			ids = append(ids, c.Id)
		}
		var nodes []struct {
			ChannelId int
			QuotaEnd  float64
		}
		if err := tx.Raw(`SELECT channel_id, quota_end FROM nasub_settle_bill
			WHERE channel_id IN ? ORDER BY channel_id, id`, ids).Scan(&nodes).Error; err != nil {
			return err
		}
		last := make(map[int]float64, len(nodes))
		for _, n := range nodes { // id 序：后写覆盖 = 最新一条
			last[n.ChannelId] = n.QuotaEnd
		}
		var noBill []int
		for _, c := range chs {
			if _, ok := last[c.Id]; !ok && c.SupplyId > 0 {
				noBill = append(noBill, c.Id)
			}
		}
		bases := preBillWatermarks(tx, noBill)
		for _, c := range chs {
			if c.SupplyId <= 0 {
				continue
			}
			if v, ok := last[c.Id]; ok {
				sums[c.SupplyId] += v
			} else if v, ok := bases[c.Id]; ok {
				sums[c.SupplyId] += v
			}
		}
	}
	ids := make([]int, 0, len(sums))
	for id := range sums {
		if sums[id] != 0 {
			ids = append(ids, id)
		}
	}
	for len(ids) > 0 {
		chunk := ids
		if len(chunk) > cutoverChunk {
			chunk = chunk[:cutoverChunk]
		}
		ids = ids[len(chunk):]
		var sb strings.Builder
		args := make([]any, 0, 3*len(chunk))
		sb.WriteString("UPDATE nasub_supply SET billed_quota = CASE id")
		for _, id := range chunk {
			sb.WriteString(" WHEN ? THEN ?")
			args = append(args, id, sums[id])
		}
		sb.WriteString(" ELSE billed_quota END WHERE id IN (")
		for i, id := range chunk {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteByte('?')
			args = append(args, id)
		}
		sb.WriteString(") AND billed_at = 0")
		q := tx.Exec(sb.String(), args...)
		if q.Error != nil {
			return q.Error
		}
		r.Watermarks += q.RowsAffected
	}
	return nil
}

// preBillWatermarks answers each channel's settlement cover under the
// pre-bill 口径: the counter reading frozen in the newest settlement item
// that still covers it (a settlement netted to zero by reversals no longer
// covers). Channels never settled have no entry. reverses_id / deleted_at
// are nullable and read 0 when NULL (an imported row is not a reversal).
func preBillWatermarks(tx *gorm.DB, channelIDs []int) map[int]float64 {
	out := map[int]float64{}
	if len(channelIDs) == 0 {
		return out
	}
	var rows []struct {
		ChannelId int
		UsedQuota float64
	}
	if err := tx.Raw(`SELECT i.channel_id, i.used_quota FROM nasub_settlement_item i
		JOIN nasub_settlement s ON s.id = i.settlement_id
		WHERE i.channel_id IN ? AND COALESCE(s.reverses_id, 0) = 0 AND COALESCE(s.deleted_at, 0) = 0
		  AND (COALESCE((SELECT SUM(r.amount_usd) FROM nasub_settlement r
		                WHERE r.reverses_id = s.id), 0) + s.amount_usd) > -0.000000001
		ORDER BY i.channel_id, i.window_end, i.id`, channelIDs).Scan(&rows).Error; err != nil {
		log.Printf("nasub settle cutover: pre-bill watermarks: %v", err)
		return out
	}
	for _, r := range rows { // last per channel wins: ordered by window_end, id
		out[r.ChannelId] = r.UsedQuota
	}
	return out
}
