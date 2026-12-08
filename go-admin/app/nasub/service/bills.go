package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/channels"
)

// 每日出账：worker 每天 UTC 00:05 调一次 FreezeDailyBills（worker/daily.go 只
// 管节奏）。粒度是上传批次（渠道主表 nasub_supply）：批次的增量 = 其全部渠道
// （含软删）cached_used_quota 合计 − 主行的出账水位（BilledQuota），有增量才
// 落一条未结算账单（nasub_settle_bill，批次 × 账单日），折扣按记账时点的生效
// 价冻结（channels.RateIndex：通过的分组折扣申请 > 分组折扣 > 1）。账单落库与
// 水位推进在同一事务——主表即水位，账单链（每条期初 = 上一条期末）由此保证。
// 读数回落（站点重置）不记账，涨回水位以上才再计费；错过的日子不按日插值，
// 一条账单覆盖实际跨度。
//
// 与推送同步同一套并发口径：单写者锁下只有一个副本出账；一轮的台账
// （nasub_settle_run）按账单日唯一，分块提交、游标续跑。每块内「先查重 → 批量
// 插入（行数须等于条数）→ 按旧水位推进（行数须等于条数）」，任一步不符整块
// 回滚，下一轮从游标重来——同一天不会给一个批次出两次账。

// dailyNow is the clock the freeze reads (UTC); the test seam lets a test
// walk the calendar forward without sleeping.
var dailyNow = func() time.Time { return time.Now().UTC() }

// billChunk is how many batches one step of a round reads at most: one
// aggregated read over the channel table's supply index, at most one
// transaction. Batches without channels are never read at all.
const billChunk = 500

// errBillConflict says a chunk's inserts or watermark advances did not land
// whole; the chunk rolled back and the round is retried from its cursor.
var errBillConflict = errors.New("出账分块与已有数据冲突，整块回滚")

// FreezeDailyBills runs the billing round of UTC yesterday and returns how
// many bills it froze. Idempotent per batch per day: a finished ledger row
// of that day answers zero at once, a dead writer's row resumes from its
// cursor, and a failed one retries from it — nothing already committed is
// redone (the (batch, day) unique index and the watermark compare-and-set
// are the backstops). Ledger rows of OTHER days left running or failed by a
// crashed writer are swept up first (resumeStaleRuns): the daily round only
// ever claims yesterday, so nobody else would come for them. Only the
// supplier-owned batches are billed: an owner without a portal profile never
// reaches a settlement.
func FreezeDailyBills(ctx context.Context, orm *gorm.DB) (int, error) {
	unit := homeUnitUsd()
	if unit <= 0 {
		return 0, errors.New("主站点额度单位未知（站点池未就绪），本日不记账")
	}
	now := dailyNow()
	day := now.AddDate(0, 0, -1).Format("2006-01-02")
	resumed, err := resumeStaleRuns(ctx, orm, day, now, unit)
	if err != nil {
		return 0, fmt.Errorf("resume stale runs: %w", err)
	}
	run, err := claimRun(ctx, orm, day, now)
	if err != nil || run == nil {
		return resumed, err
	}
	created, err := freezeRound(ctx, orm, run, unit, day, now)
	if cerr := closeRun(ctx, orm, run, err); cerr != nil && err == nil {
		return resumed + created, cerr
	}
	return resumed + created, err
}

// closeRun writes a round's outcome on its ledger row — done, or failed with
// the error's text — and answers the closing's own error, for the caller to
// put after the round's. The closing does not follow a cancelled context: the
// ledger must show the outcome at once, not wait until the row is taken for
// a dead writer's.
func closeRun(ctx context.Context, orm *gorm.DB, run *models.SettleRun, err error) error {
	fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	state, msg := models.RunDone, ""
	if err != nil {
		state, msg = models.RunFailed, runError(err)
	}
	return orm.WithContext(fctx).Model(&models.SettleRun{}).Where("id = ?", run.Id).
		Updates(map[string]any{"status": state, "error": msg, "finished_at": dailyNow().Unix()}).Error
}

// runError keeps a failure text inside the ledger's column.
func runError(err error) string {
	msg := err.Error()
	if len(msg) > 500 {
		msg = msg[:500]
	}
	return msg
}

// claimRun answers the ledger row the caller now owns, nil when the day's
// round is already done. The writer lease is the only liveness proof there
// is — a new writer only holds it after the previous one's TTL ran out —
// so a running row always belongs to a dead writer and is taken over at
// once; a failed row is a retry. Both resume from the cursor they stopped
// at, and nothing already committed is redone (the (batch, day) unique
// index and the watermark compare-and-set are the backstops).
func claimRun(ctx context.Context, orm *gorm.DB, day string, now time.Time) (*models.SettleRun, error) {
	var run models.SettleRun
	err := orm.WithContext(ctx).Where("bill_date = ?", day).Order("id DESC").First(&run).Error
	switch {
	case err == nil:
		if run.Status == models.RunDone {
			return nil, nil
		}
	case errors.Is(err, gorm.ErrRecordNotFound):
		run = models.SettleRun{BillDate: day, Status: models.RunRunning, Attempts: 1,
			StartedAt: now.Unix(), HeartbeatAt: now.Unix()}
		if cerr := orm.WithContext(ctx).Create(&run).Error; cerr != nil {
			// 输了账单日的唯一竞争：另一端持有这一轮，不报错也不重复出账。
			var other models.SettleRun
			if orm.WithContext(ctx).Where("bill_date = ?", day).Order("id DESC").First(&other).Error == nil {
				return nil, nil
			}
			return nil, cerr
		}
		return &run, nil
	default:
		return nil, err
	}
	run.Attempts++
	run.Status = models.RunRunning
	run.Error = ""
	run.HeartbeatAt = now.Unix()
	if uerr := orm.WithContext(ctx).Model(&models.SettleRun{}).
		Where("id = ? AND status <> ?", run.Id, models.RunDone).
		Updates(map[string]any{"status": models.RunRunning, "attempts": run.Attempts, "error": "",
			"heartbeat_at": run.HeartbeatAt}).Error; uerr != nil {
		return nil, uerr
	}
	return &run, nil
}

// resumeRunCap 是一轮清收最多接管的残行数：台账按账单日一行，残行只在
// 写者崩溃后出现，3 远超实际存量——封顶只是防御性的，一轮的时长因此有界。
const resumeRunCap = 3

// resumeStaleRuns 清收别的账单日留下的残行：主轮只认领当天的账单日
// （claimRun 按 day 查），别的账单日的 running/failed 残行再没有哪轮来
// 认领——不在这里收，它就永远停在原状态，那天的账单被拖进下一轮的跨度里
// （钱不丢，但台账失真、出账延迟）。running 行必是死写者的（租约是唯一的
// 活性证明），failed 行是没人回头的重试：一并立即接手。抢占只认行原有的
// 状态（另一清收者先动手就退出），再从它的游标复用主轮的分块跑到完，收尾
// done/failed 与主轮同一套。已提交的分块靠查重、(batch, day) 唯一索引与
// 水位 CAS 幂等——清收与失败重试走的是同一条路。best-effort：清收失败即
// 整轮失败（worker 的 dailyRetry 重试自然接手），通常它一行都找不到。
func resumeStaleRuns(ctx context.Context, orm *gorm.DB, day string, now time.Time, unit float64) (int, error) {
	var runs []models.SettleRun
	if err := orm.WithContext(ctx).
		Where("bill_date <> ? AND status IN ?", day, []string{models.RunRunning, models.RunFailed}).
		Order("bill_date").Limit(resumeRunCap).Find(&runs).Error; err != nil {
		return 0, err
	}
	resumed := 0
	for i := range runs {
		stale := &runs[i]
		// 抢占只认行原有的状态：已被别的清收者翻成 running 的行就退出。
		q := orm.WithContext(ctx).Model(&models.SettleRun{}).
			Where("id = ? AND status = ?", stale.Id, stale.Status).
			Updates(map[string]any{"status": models.RunRunning, "attempts": stale.Attempts + 1,
				"error": "", "heartbeat_at": now.Unix()})
		if q.Error != nil {
			return resumed, q.Error
		}
		if q.RowsAffected == 0 {
			continue // 输给了复活的原写者或并发的清收者
		}
		stale.Attempts++
		created, err := freezeRound(ctx, orm, stale, unit, stale.BillDate, now)
		cerr := closeRun(ctx, orm, stale, err)
		resumed += created
		if err != nil {
			return resumed, err
		}
		if cerr != nil {
			return resumed, cerr
		}
	}
	return resumed, nil
}

// freezeRound walks the batches in id order from the ledger's cursor, one
// chunk at a time: the chunk's merged usage, the bills it owes, the commit,
// then the ledger (cursor and counters — also the heartbeat). A step that
// fails returns what was committed so far; the cursor says where to resume.
func freezeRound(ctx context.Context, orm *gorm.DB, run *models.SettleRun, unit float64, day string, now time.Time) (int, error) {
	idx, err := channels.LoadRateIndex(ctx, orm)
	if err != nil {
		return run.Created, err
	}
	var ownerIDs []int
	if err := orm.WithContext(ctx).Raw("SELECT user_id FROM nasub_portal_profile").Scan(&ownerIDs).Error; err != nil {
		return run.Created, err
	}
	supplier := make(map[int]bool, len(ownerIDs))
	for _, id := range ownerIDs {
		supplier[id] = true
	}
	created, face, payable := run.Created, run.FaceUsd, run.PayableUsd
	cursor := run.CursorId
	for ctx.Err() == nil {
		var agg []supplyUsage
		if err := orm.WithContext(ctx).Raw(`SELECT supply_id, COALESCE(SUM(cached_used_quota), 0) AS used, COUNT(*) AS n
			FROM nasub_channel WHERE supply_id > ? GROUP BY supply_id ORDER BY supply_id LIMIT ?`,
			cursor, billChunk).Scan(&agg).Error; err != nil {
			return created, err
		}
		if len(agg) == 0 {
			return created, nil
		}
		cursor = agg[len(agg)-1].SupplyId
		rows, details, below, err := chunkBills(ctx, orm, agg, supplier, idx, unit, day, now, run.Id)
		if err != nil {
			return created, err
		}
		run.Scanned += len(agg)
		run.BelowNode += below
		if len(rows) > 0 {
			n, f, p, err := commitBills(ctx, orm, rows, details, now.Unix())
			if err != nil {
				return created, err
			}
			created, face, payable = created+n, face+f, payable+p
		}
		if err := orm.WithContext(ctx).Model(&models.SettleRun{}).Where("id = ?", run.Id).
			Updates(map[string]any{"cursor_id": cursor, "scanned": run.Scanned, "created": created,
				"below_node": run.BelowNode, "face_usd": face, "payable_usd": payable,
				"heartbeat_at": dailyNow().Unix()}).Error; err != nil {
			return created, err
		}
	}
	return created, ctx.Err()
}

// supplyUsage is one batch's merged counter as a round's chunk reads it: the
// sum over the batch's channels (soft-deleted included) and their number.
type supplyUsage struct {
	SupplyId int
	Used     float64
	N        int64
}

// supplyWatermark is a batch read with its billing watermark as the exact
// DECIMAL text the column holds (BilledQuotaStr) — float64 loses the last
// digit at high significant digits, and the watermark compare-and-set
// (advanceWatermarks) wants a string equal to the column digit for digit.
type supplyWatermark struct {
	models.Supply
	BilledQuotaStr string `gorm:"column:billed_quota_str"`
}

// chunkBills answers the bills one chunk of batches owes right now: a batch
// of a supplier whose merged counter stands above its watermark, priced at
// its effective rate. below counts the batches whose counter fell under
// their watermark (a site reset) — they owe nothing until they climb back.
// Alongside each bill it freezes the per-channel breakdown (settle_bill_
// channel): every channel's reading and the delta since its previous
// recorded end, priced so the rows of one bill sum to its face.
func chunkBills(ctx context.Context, orm *gorm.DB, agg []supplyUsage, supplier map[int]bool, idx *channels.RateIndex,
	unit float64, day string, now time.Time, runID int,
) (rows []models.SettleBill, details map[int][]models.SettleBillChannel, below int, err error) {
	ids := make([]int, len(agg))
	for i, a := range agg {
		ids[i] = a.SupplyId
	}
	var supplies []supplyWatermark
	// 软删的批次照常出账：消耗事实不随删除消失（与渠道同一口径）。水位以
	// CAST(... AS CHAR) 原样带出——float64 读取在高位有效数字下丢末位，水位
	// CAS（advanceWatermarks）要的是与列逐位相等的字符串。
	if err = orm.WithContext(ctx).Unscoped().
		Select("*, CAST(billed_quota AS CHAR) AS billed_quota_str").
		Where("id IN ?", ids).Order("id").Find(&supplies).Error; err != nil {
		return nil, nil, 0, err
	}
	byID := make(map[int]supplyWatermark, len(supplies))
	for _, s := range supplies {
		byID[s.Id] = s
	}
	for _, a := range agg {
		s, ok := byID[a.SupplyId]
		if !ok {
			continue // 渠道挂着不存在的批次：迁移会清理，这里无从出账
		}
		if !supplier[s.OwnerUserId] {
			continue // 管理员自上号的批次没有结算对象，不记账
		}
		if a.Used <= s.BilledQuota {
			if a.Used < s.BilledQuota {
				below++
			}
			continue
		}
		rate, group := idx.Of(s.OwnerUserId, s.AdminId, s.GroupID)
		// 期末与金额先量化再落账：Go 值 = 存储值，明细行的合计（见
		// billChannelDetails 的末行吸收）才能与这里的面额逐位相等。
		quotaEnd := quantize6(a.Used)
		face := quantize6((quotaEnd - s.BilledQuota) * unit)
		rows = append(rows, models.SettleBill{
			OwnerUserId: s.OwnerUserId, SupplyId: s.Id, BillDate: day,
			SupplyLabel: s.Label, Type: s.Type, GroupId: int64(s.GroupID), GroupName: group,
			ChannelCount: int(a.N),
			QuotaStart:   s.BilledQuota, QuotaEnd: quotaEnd,
			QuotaStartStr: s.BilledQuotaStr,
			WindowStart:   s.BilledAt, WindowEnd: now.Unix(),
			FaceUsd: face, Rate: rate, PayableUsd: quantize6(face * rate),
			RatePending: idx.HasPending(s.OwnerUserId, s.AdminId, s.GroupID),
			Status:      models.BillUnsettled, RunId: runID,
		})
	}
	if len(rows) == 0 {
		return rows, nil, below, nil
	}
	if details, err = billChannelDetails(ctx, orm, rows, unit); err != nil {
		return nil, nil, 0, err
	}
	return rows, details, below, nil
}

// billChannelDetails freezes each billed batch's per-channel breakdown: the
// chunk's channels (soft-deleted included — the batch totals count them) with
// their current reading, and each channel's delta since the reading its last
// recorded detail row ended at (0 before the first). Only non-zero deltas are
// recorded: a quiet channel's start stays at its last recorded end, so its
// next delta spans the accumulated window and the chain never loses ground.
// The rows' faces are scaled by one factor per batch — batch increment over
// the deltas' sum — which is exactly 1 once every delta is known (steady
// state) and keeps Σ(face) = bill face on the first bill after the upgrade,
// where the per-channel past is unknown while the batch watermark is not
// zero. BillId is attached in commitBills, after the bills land.
// channelUsage is one channel of a billed batch as the breakdown reads it:
// its identity and its current reading.
type channelUsage struct {
	SupplyId int
	Id       int
	Name     string
	Label    string
	Used     float64
}

// detailEnd is the end reading of a batch-channel's last recorded detail row
// — the next detail row's start.
type detailEnd struct {
	SupplyId  int
	ChannelId int
	QuotaEnd  float64
}

func billChannelDetails(ctx context.Context, orm *gorm.DB, rows []models.SettleBill, unit float64,
) (map[int][]models.SettleBillChannel, error) {
	ids := make([]int, len(rows))
	for i, r := range rows {
		ids[i] = r.SupplyId
	}
	var chs []channelUsage
	// 渠道按批次的合并口径含软删：消耗事实不随删除消失。
	if err := orm.WithContext(ctx).Unscoped().Model(&models.Channel{}).
		Select("supply_id, id, name, label, COALESCE(cached_used_quota, 0) AS used").
		Where("supply_id IN ?", ids).Order("id").Find(&chs).Error; err != nil {
		return nil, err
	}
	// 渠道期初 = 它最后一条已记录明细行的期末（按 supply × channel 取末条）。
	var ends []detailEnd
	if err := orm.WithContext(ctx).Raw(`SELECT b.supply_id, d.channel_id, d.quota_end
		FROM nasub_settle_bill_channel d JOIN nasub_settle_bill b ON b.id = d.bill_id
		WHERE b.supply_id IN ? ORDER BY d.id`, ids).Scan(&ends).Error; err != nil {
		return nil, err
	}
	prev := make(map[[2]int]float64, len(ends))
	for _, e := range ends { // id 序：后写覆盖 = 最新一条
		prev[[2]int{e.SupplyId, e.ChannelId}] = e.QuotaEnd
	}
	deltas := map[int]float64{} // supply → Σdelta（定标用）
	out := make(map[int][]models.SettleBillChannel, len(rows))
	for _, c := range chs {
		start := prev[[2]int{c.SupplyId, c.Id}]
		end := quantize6(c.Used)
		delta := end - start
		if delta == 0 {
			continue // 静默渠道不落行：下次账的期初仍是这个期末，跨度累计
		}
		deltas[c.SupplyId] += delta
		out[c.SupplyId] = append(out[c.SupplyId], models.SettleBillChannel{
			ChannelId: c.Id, ChannelName: c.Name, Label: c.Label,
			QuotaStart: start, QuotaEnd: end,
		})
	}
	for _, r := range rows {
		crs := out[r.SupplyId]
		if len(crs) == 0 {
			continue
		}
		// 定标：账单增量 ÷ 渠道 delta 合计（面额与读数同源，稳态恒为 1）。
		factor := 0.0
		if d := deltas[r.SupplyId]; d > 0 {
			factor = (r.QuotaEnd - r.QuotaStart) / d
		}
		// 各行面额量化后把残差并进绝对值最大的行：Σ(明细面额) = 账单面额
		// 在存储值上逐位成立（quantize6 把「各自舍入」的漂移收进网格）。
		faces := make([]float64, len(crs))
		for i := range crs {
			crs[i].FaceUsd = quantize6((crs[i].QuotaEnd - crs[i].QuotaStart) * unit * factor)
			faces[i] = crs[i].FaceUsd
		}
		absorbResidual(faces, r.FaceUsd)
		for i := range crs {
			crs[i].FaceUsd = faces[i]
		}
	}
	return out, nil
}

// commitBills lands one chunk's bills, their per-channel detail rows and the
// moved batches' watermarks in the same transaction, answering how many bills
// it froze and their face and payable sums. All or nothing: an insert that
// did not land whole (a concurrent writer won a batch's day) or a watermark
// that no longer equals the reading the bill was built from rolls the chunk
// back.
func commitBills(ctx context.Context, orm *gorm.DB, rows []models.SettleBill,
	details map[int][]models.SettleBillChannel, at int64,
) (n int, face, payable float64, err error) {
	err = orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		ids := make([]int, len(rows))
		for i, r := range rows {
			ids[i] = r.SupplyId
		}
		// 查重：这一天已经给这些批次出过账（上一轮中断前提交的分块）——水位
		// 已在那些账单的期末，跳过即可，增量留给下一张账单。
		var billed []int
		if err := tx.Model(&models.SettleBill{}).
			Where("bill_date = ? AND supply_id IN ?", rows[0].BillDate, ids).Pluck("supply_id", &billed).Error; err != nil {
			return err
		}
		seen := make(map[int]bool, len(billed))
		for _, id := range billed {
			seen[id] = true
		}
		keep := make([]models.SettleBill, 0, len(rows))
		for _, r := range rows {
			if !seen[r.SupplyId] {
				keep = append(keep, r)
			}
		}
		if len(keep) == 0 {
			return nil
		}
		q := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&keep)
		if q.Error != nil {
			return q.Error
		}
		if q.RowsAffected != int64(len(keep)) {
			return errBillConflict
		}
		// 明细行随账单同事务落库（Create 回填了 keep 的 Id）。uniq_bill_channel
		// 兜底 DoNothing：明细行每个 (账单, 渠道) 至多一条，冲突只可能来自
		// 异常重放，不推水位即可安全跳过。
		flat := make([]models.SettleBillChannel, 0, len(keep))
		for _, r := range keep {
			for _, d := range details[r.SupplyId] {
				d.BillId = r.Id
				flat = append(flat, d)
			}
		}
		if len(flat) > 0 {
			if qerr := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&flat).Error; qerr != nil {
				return qerr
			}
		}
		if err := advanceWatermarks(tx, keep, at); err != nil {
			return err
		}
		n = len(keep)
		for _, r := range keep {
			face += r.FaceUsd
			payable += r.PayableUsd
		}
		return nil
	})
	return n, face, payable, err
}

// advanceWatermarks moves each bill's batch from the reading the bill
// started at to the one it ended at, in one statement — and only where the
// stored watermark still equals that start (the compare-and-set: a
// concurrent round that already moved a batch makes the row miss, the
// affected count fall short and the chunk roll back). 等值按 DECIMAL 逐位：
// CAS 的右侧用 QuotaStartStr（冻结时 CAST(billed_quota AS CHAR) 原样带出，
// CAST(? AS DECIMAL) 与列逐位相等——float64 读取在高位有效数字下丢末位，
// 等值判断从浮点挪回十进制）；测试直填浮点时按六位小数回退。
func advanceWatermarks(tx *gorm.DB, rows []models.SettleBill, at int64) error {
	var sb strings.Builder
	args := make([]any, 0, 5*len(rows)+1)
	sb.WriteString("UPDATE nasub_supply SET billed_quota = CASE id")
	for _, r := range rows {
		sb.WriteString(" WHEN ? THEN ?")
		args = append(args, r.SupplyId, r.QuotaEnd)
	}
	sb.WriteString(" ELSE billed_quota END, billed_at = ? WHERE id IN (")
	args = append(args, at)
	for i, r := range rows {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteByte('?')
		args = append(args, r.SupplyId)
	}
	sb.WriteString(") AND billed_quota = CAST(CASE id")
	for _, r := range rows {
		sb.WriteString(" WHEN ? THEN ?")
		args = append(args, r.SupplyId, quotaStartLiteral(r))
	}
	sb.WriteString(" END AS DECIMAL(18,6))")
	q := tx.Exec(sb.String(), args...)
	if q.Error != nil {
		return q.Error
	}
	if q.RowsAffected != int64(len(rows)) {
		return fmt.Errorf("%w：水位推进 %d/%d", errBillConflict, q.RowsAffected, len(rows))
	}
	return nil
}

// quotaStartLiteral answers the CAS's right-hand operand: the exact DECIMAL
// string the freeze read the watermark as, or the float quantized to the
// column's six decimals when only the float is around (direct test use).
func quotaStartLiteral(r models.SettleBill) string {
	if r.QuotaStartStr != "" {
		return r.QuotaStartStr
	}
	return strconv.FormatFloat(r.QuotaStart, 'f', 6, 64)
}
