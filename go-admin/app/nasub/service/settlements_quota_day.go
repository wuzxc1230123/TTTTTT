package service

// settlements_quota_day.go —— 方式2结算（settle_mode = quota_daily）的
// 「每日额度差值」路径（2026-12-12）。与方式1（按同步日志明细逐模型聚合）
// 并行的第二条出账路径：
//
//	结算消耗 = 今天收盘 − 昨天收盘（渠道累计用量 used_quota 的日终差值）
//	折扣     = 站点规则模型并集按同一折扣链（分组 > 规则 > 面值）解析后的
//	           最大值；账单明细一行 = 最大折扣的那个模型
//
// 数据链：每个结算轮对方式2站点翻一次渠道清单（ChannelPage），把「已越
// 过日界且尚无收盘行」的每个 (渠道, 日) 幂等落一行收盘读数（首次读数
// wins，断档恢复时同一读数补齐错过的每个日界——差值 0，停走可见）；出账
// 时逐渠道求差、按渠道成员密钥行数比例拆给提交者、走与方式1完全相同的
// 出账主体归并链与折扣链（loadSettleContext 一份装载两路径共用）。明细不
// 分模型是口径本身（站点只报渠道维度的累计值），以「最大折扣」作保守上限
// ——用户口径：上传了折扣 1/2/3 的模型，视为按 3 结算。
//
// NASUB 建成的渠道从 0 起量：渠道首行建成晚于某日日界时该日按 0 开盘
// （delta = 收盘 − 0），基线天然落在渠道诞生时刻；站点行上不设额外基线。
import (
	"context"
	"fmt"
	"sort"
	"time"

	"gorm.io/gorm/clause"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/secret"
)

const (
	// quotaSnapshotPageSize / quotaSnapshotPagesMax 收盘快照的清单翻页预算：
	// 单站单轮一次清单通读（100/页，20 页 = 2000 渠道封顶，与状态回读同量
	// 级再放宽一倍）。
	quotaSnapshotPageSize  = 100
	quotaSnapshotPagesMax  = 20
	quotaSnapshotBatchSize = 500
)

// settleItemAgg 是明细按模型的累计单元（两条计算路径共用）。
type settleItemAgg struct {
	usage  float64
	amount float64
}

// finalizeSettleBill 把「供应商 → 模型 → 累计」收口成账单数据：明细按模
// 型名排序、逐项量化（Σ量化明细 = 账单合计，重算同数据同结果）。
func finalizeSettleBill(billOf map[int]map[string]*settleItemAgg, rowsOf map[int]int64, ratesOf map[int]map[string]float64) map[int]*settleBillData {
	out := make(map[int]*settleBillData, len(billOf))
	for supplier, modelsOf := range billOf {
		names := make([]string, 0, len(modelsOf))
		for name := range modelsOf {
			names = append(names, name)
		}
		sort.Strings(names)
		data := &settleBillData{rows: rowsOf[supplier], rates: ratesOf[supplier]}
		for _, name := range names {
			agg := modelsOf[name]
			usage := quantize6(agg.usage)
			amount := quantize6(agg.amount)
			data.items = append(data.items, models.SettlementBillItem{
				ModelName: name, UsageUsd: usage, AmountUsd: amount,
				Rate: quantize6(rateOfBill(amount, usage)),
			})
			data.usage += usage
			data.amount += amount
		}
		data.usage = quantize6(data.usage)
		data.amount = quantize6(data.amount)
		out[supplier] = data
	}
	return out
}

// mergeSettleData 合并两条计算路径的账单数据（同主体同日：明细按模型名合
// 并累加，Rate 为合并后的展示加权折扣；合计按合并后明细重算，保持 Σ量化
// 明细 = 账单合计的不变式）。
func mergeSettleData(base, extra map[int]*settleBillData) map[int]*settleBillData {
	for supplier, src := range extra {
		dst := base[supplier]
		if dst == nil {
			base[supplier] = src // src 是本轮新建的聚合结果，直接收编
			continue
		}
		byModel := make(map[string]*models.SettlementBillItem, len(dst.items))
		for i := range dst.items {
			byModel[dst.items[i].ModelName] = &dst.items[i]
		}
		for i := range src.items {
			if existing, ok := byModel[src.items[i].ModelName]; ok {
				existing.UsageUsd = quantize6(existing.UsageUsd + src.items[i].UsageUsd)
				existing.AmountUsd = quantize6(existing.AmountUsd + src.items[i].AmountUsd)
				existing.Rate = quantize6(rateOfBill(existing.AmountUsd, existing.UsageUsd))
			} else {
				dst.items = append(dst.items, src.items[i])
			}
		}
		sort.Slice(dst.items, func(i, j int) bool { return dst.items[i].ModelName < dst.items[j].ModelName })
		dst.rows += src.rows
		if dst.rates == nil {
			dst.rates = src.rates
		} else {
			for k, v := range src.rates {
				dst.rates[k] = v
			}
		}
		dst.usage, dst.amount = 0, 0
		for i := range dst.items {
			dst.usage += dst.items[i].UsageUsd
			dst.amount += dst.items[i].AmountUsd
		}
		dst.usage = quantize6(dst.usage)
		dst.amount = quantize6(dst.amount)
	}
	return base
}

// ---- 收盘快照（每结算轮先于出账闸门跑）----

// snapshotQuotaSites 给全部方式2站点做一轮收盘快照：有登记渠道的站点都算
// （停用站点的渠道仍在跑、消耗照常入账——与日志同步对停用站点的口径一
// 致）。共享结算租约，逐站点续租。
func (e *Settlements) snapshotQuotaSites(ctx context.Context, now int64) {
	box, err := requireMasterBox()
	if err != nil {
		return // 全局配置问题：每轮同样的日志不值得逐站点刷屏
	}
	var sites []models.Site
	if err := e.Orm.WithContext(ctx).
		Where("settle_mode = ?", models.SettleModeQuotaDaily).
		Where("id IN (SELECT DISTINCT site_id FROM nasub_supply_key_channel WHERE newapi_channel_id IS NOT NULL)").
		Order("id ASC").Find(&sites).Error; err != nil {
		e.errorf("nasub settlement quota snapshot sites: %s", err)
		return
	}
	for i := range sites {
		if e.lease != nil && !e.lease.Renew(e.now()) {
			return // 租约易主即止：余下站点归新持有者的下一轮
		}
		if err := e.snapshotQuotaSite(ctx, box, &sites[i], now); err != nil {
			e.errorf("nasub settlement quota snapshot site=%d: %s", sites[i].Id, MaskClientErr(err))
		}
	}
}

// snapshotQuotaSite 快照一个方式2站点：清单通读拿渠道累计用量，给窗口内
// 「已越过日界且尚无收盘行」的每个 (渠道, 日) 落收盘（首次读数 wins）。
// 渠道首行建成晚于某日日界的，该日不落收盘——出账端按 0 开盘，基线落在
// 渠道诞生时刻；渠道不在清单里的（被站点侧删除）本轮回跳过，出账端按停
// 走处理（差值 0）。
func (e *Settlements) snapshotQuotaSite(ctx context.Context, box *secret.Key, site *models.Site, now int64) error {
	client, err := SiteClient(e.Orm, box, *site)
	if err != nil {
		return err
	}
	if err := client.SetProxy(site.Proxy); err != nil {
		return err
	}
	remote := make(map[int]int64, 64)
	for page := 1; page <= quotaSnapshotPagesMax; page++ {
		rows, total, err := client.ChannelPage(ctx, page, quotaSnapshotPageSize)
		if err != nil {
			return err
		}
		for i := range rows {
			remote[rows[i].ID] = rows[i].UsedQuota
		}
		if total >= 0 && int64(page*quotaSnapshotPageSize) >= total {
			break
		}
		if len(rows) == 0 {
			break
		}
	}
	// 本站登记的渠道与各自的首行建成时间（凡拿到过站点渠道 id 的行都在
	// 内——与日志归属同口径；裸查询不走软删过滤，同结算聚合口径）。直扫
	// 列 + Go 侧取 MIN（聚合表达式扫描带驱动类型噪声）。
	var members []struct {
		NewapiChannelId int
		CreatedAt       time.Time
	}
	if err := e.Orm.WithContext(ctx).
		Table((&models.SupplyKeyChannel{}).TableName()).
		Select("newapi_channel_id, created_at").
		Where("site_id = ? AND newapi_channel_id IS NOT NULL", site.Id).
		Scan(&members).Error; err != nil {
		return err
	}
	bornAt := make(map[int]int64, len(members))
	for i := range members {
		born := members[i].CreatedAt.Unix()
		if prev, ok := bornAt[members[i].NewapiChannelId]; !ok || born < prev {
			bornAt[members[i].NewapiChannelId] = born
		}
	}
	// 收盘窗口：近 BackfillDays 天里已结束的日子（今天未结束，读数还不
	// 是收盘）；已有收盘行的日跳过——首次读数 wins，不覆盖。
	nowT := time.Unix(now, 0).UTC()
	todayStart := time.Date(nowT.Year(), nowT.Month(), nowT.Day(), 0, 0, 0, 0, time.UTC)
	window := make([]string, 0, models.SettlementBackfillDays)
	windowEnd := make(map[string]int64, models.SettlementBackfillDays)
	for i := 0; i < models.SettlementBackfillDays; i++ {
		dayStart := todayStart.AddDate(0, 0, -i)
		dayEnd := dayStart.AddDate(0, 0, 1).Unix()
		if now < dayEnd {
			continue // 该日尚未结束
		}
		day := dayStart.Format("2006-01-02")
		window = append(window, day)
		windowEnd[day] = dayEnd
	}
	var have []string
	if len(window) == 0 {
		return nil
	}
	if err := e.Orm.WithContext(ctx).Model(&models.SiteQuotaDay{}).
		Where("site_id = ? AND day IN ?", site.Id, window).
		Distinct().Pluck("day", &have).Error; err != nil {
		return err
	}
	haveSet := make(map[string]bool, len(have))
	for _, d := range have {
		haveSet[d] = true
	}
	pending := make([]string, 0, len(window))
	for _, d := range window {
		if !haveSet[d] {
			pending = append(pending, d)
		}
	}
	if len(pending) == 0 {
		return nil
	}
	rows := make([]models.SiteQuotaDay, 0, len(bornAt)*len(pending))
	for ch, born := range bornAt {
		v, ok := remote[ch]
		if !ok {
			continue // 渠道不在站点清单：出账端按停走（差值 0）
		}
		for _, day := range pending {
			if born >= windowEnd[day] {
				continue // 渠道该日尚未诞生：不落收盘，出账端按 0 开盘
			}
			rows = append(rows, models.SiteQuotaDay{
				SiteId: int64(site.Id), NewapiChannelId: ch, Day: day,
				CloseQuota: v, ReadAt: now,
			})
		}
	}
	if len(rows) == 0 {
		return nil
	}
	if err := e.Orm.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).
		CreateInBatches(&rows, quotaSnapshotBatchSize).Error; err != nil {
		return err
	}
	e.infof("nasub settlement quota snapshot site=%d: %d closes (channels %d, days %v)",
		site.Id, len(rows), len(remote), pending)
	return nil
}

// ---- 方式2出账聚合 ----

// computeQuotaDeltaDay 聚合方式2站点的一天：逐渠道收盘差值（今天收盘 −
// 昨天收盘；昨日收盘缺席时按渠道首行建成时间判 0 开盘或停走）→ 按成员
// 密钥行数比例拆给提交者 → 走与方式1相同的出账主体归并链，折扣取站点规
// 则模型并集按链解析后的最大值，明细一行 = 最大折扣的模型（无规则明细按
// 面值 1、模型名 "*"）。返回：出账主体 → 聚合数据；被归并子账号。
func (e *Settlements) computeQuotaDeltaDay(ctx context.Context, billDate string, start int64, overrides map[int]map[string]float64) (map[int]*settleBillData, []int, error) {
	var sites []models.Site
	if err := e.Orm.WithContext(ctx).
		Where("settle_mode = ?", models.SettleModeQuotaDaily).
		Where("id IN (SELECT DISTINCT site_id FROM nasub_supply_key_channel WHERE newapi_channel_id IS NOT NULL)").
		Find(&sites).Error; err != nil {
		e.errorf("nasub settlement quota sites: %s", err)
		return nil, nil, err
	}
	if len(sites) == 0 {
		return map[int]*settleBillData{}, nil, nil
	}
	siteIds := make([]int, 0, len(sites))
	for i := range sites {
		siteIds = append(siteIds, sites[i].Id)
	}
	prevDate, err := prevDayOf(billDate)
	if err != nil {
		return nil, nil, err
	}

	// 两日收盘读数：站点 → 渠道 → 收盘值。
	var closes []models.SiteQuotaDay
	if err := e.Orm.WithContext(ctx).
		Where("site_id IN ? AND day IN ?", siteIds, []string{billDate, prevDate}).
		Find(&closes).Error; err != nil {
		e.errorf("nasub settlement quota closes: %s", err)
		return nil, nil, err
	}
	type dayClose map[int]int64
	todayClose, prevClose := make(map[int]dayClose), make(map[int]dayClose)
	for i := range closes {
		c := &closes[i]
		target := todayClose
		if c.Day != billDate {
			target = prevClose
		}
		byCh := target[int(c.SiteId)]
		if byCh == nil {
			byCh = dayClose{}
			target[int(c.SiteId)] = byCh
		}
		byCh[c.NewapiChannelId] = c.CloseQuota
	}

	// 渠道成员：提交者行数（拆分比例）与渠道分类。裸 JOIN 不过滤软删——
	// 账是事实，与方式1的聚合查询同口径。
	var members []struct {
		SiteId          int
		NewapiChannelId int
		OwnerUserId     int
		ChannelType     *string
	}
	if err := e.Orm.WithContext(ctx).
		Table("nasub_supply_key_channel AS c").
		Joins("LEFT JOIN nasub_supply_key AS k ON k.id = c.supply_key_id").
		Select("c.site_id, c.newapi_channel_id, k.owner_user_id, k.channel_type").
		Where("c.site_id IN ? AND c.newapi_channel_id IS NOT NULL", siteIds).
		Scan(&members).Error; err != nil {
		e.errorf("nasub settlement quota members: %s", err)
		return nil, nil, err
	}
	// 渠道 → (提交者 → 行数)；渠道分类取成员行首个非空值（同块行共享规则，
	// 分类一致）。
	ownerRows := make(map[int]map[int]map[int]int) // site → channel → owner → rows
	chanType := make(map[int]map[int]string)       // site → channel → 分类
	ownerSeen := make(map[int]bool)
	for i := range members {
		m := &members[i]
		byOwner := ownerRows[m.SiteId]
		if byOwner == nil {
			byOwner = make(map[int]map[int]int)
			ownerRows[m.SiteId] = byOwner
		}
		rowsOf := byOwner[m.NewapiChannelId]
		if rowsOf == nil {
			rowsOf = make(map[int]int)
			byOwner[m.NewapiChannelId] = rowsOf
		}
		if m.OwnerUserId > 0 {
			rowsOf[m.OwnerUserId]++
			if !ownerSeen[m.OwnerUserId] {
				ownerSeen[m.OwnerUserId] = true
			}
		}
		types := chanType[m.SiteId]
		if types == nil {
			types = make(map[int]string)
			chanType[m.SiteId] = types
		}
		if _, ok := types[m.NewapiChannelId]; !ok && m.ChannelType != nil && *m.ChannelType != "" {
			types[m.NewapiChannelId] = *m.ChannelType
		}
	}

	pc, err := e.loadSettleContext(ctx, sortedKeysInt(ownerSeen))
	if err != nil {
		return nil, nil, err
	}

	billOf := make(map[int]map[string]*settleItemAgg)
	ratesOf := make(map[int]map[string]float64)
	channelsOf := make(map[int]int64)
	for si := range sites {
		site := &sites[si]
		today := todayClose[site.Id]
		if len(today) == 0 {
			continue // 闸门挡住的站点不会到这里；防御式跳过
		}
		prev := prevClose[site.Id]
		unit := site.QuotaPerUnit
		if unit <= 0 {
			unit = 500000
		}
		chs := make([]int, 0, len(today))
		for ch := range today {
			chs = append(chs, ch)
		}
		sort.Ints(chs)
		for _, ch := range chs {
			closeToday := today[ch]
			open := int64(0)
			closePrev, havePrev := prev[ch]
			if havePrev {
				open = closePrev
			} else if born, ok := e.quotaChannelBornAt(ctx, site.Id, ch); ok && born < start {
				// 渠道在某日收盘缺席但诞生早于该日日终：昨日读数缺失（站点
				// 失联/清单抖动），保守按停走（差值 0）——宁少算不虚账，缺
				// 口由对账读数与日志可见。
				e.infof("nasub settlement quota delta site=%d channel=%d %s: no prev close, hold at %d",
					site.Id, ch, billDate, closeToday)
				open = closeToday
			} // 其余（含查不到成员行的渠道）按 0 开盘：渠道诞生晚于昨日日界
			delta := closeToday - open
			if delta < 0 {
				// 计数器被站点侧改小/重置：负差值不倒扣，clamp 0 落痕。
				e.infof("nasub settlement quota delta site=%d channel=%d %s: negative delta %d clamped",
					site.Id, ch, billDate, delta)
				delta = 0
			}
			if delta == 0 {
				continue
			}
			byOwner := ownerRows[site.Id][ch]
			total := 0
			for _, cnt := range byOwner {
				total += cnt
			}
			if total == 0 {
				continue // 成员行全无提交者（密钥已删）：归属不明，不出账
			}
			owners := make([]int, 0, len(byOwner))
			for o := range byOwner {
				owners = append(owners, o)
			}
			sort.Ints(owners)
			for _, o := range owners {
				billOwner := pc.billOwnerOf[o]
				if !pc.supplierSet[billOwner] {
					continue // 平台号/不可出账主体：与方式1同口径丢弃
				}
				usage := quantize6(float64(delta) / unit * float64(byOwner[o]) / float64(total))
				if usage == 0 {
					continue
				}
				chanTypeOf := chanType[site.Id][ch]
				model, rate, key := pc.argmaxQuotaRate(overrides, billOwner, o, int64(site.Id), chanTypeOf)
				if ratesOf[billOwner] == nil {
					ratesOf[billOwner] = make(map[string]float64)
				}
				ratesOf[billOwner][rateSnapshotVersionKey] = 2
				ratesOf[billOwner][key] = rate
				modelsOf := billOf[billOwner]
				if modelsOf == nil {
					modelsOf = make(map[string]*settleItemAgg)
					billOf[billOwner] = modelsOf
				}
				agg := modelsOf[model]
				if agg == nil {
					agg = &settleItemAgg{}
					modelsOf[model] = agg
				}
				agg.usage += usage
				agg.amount += quantize6(usage * rate)
				channelsOf[billOwner]++
			}
		}
	}
	return finalizeSettleBill(billOf, channelsOf, ratesOf), pc.mergedSubs, nil
}

// quotaChannelBornAt 渠道首行的建成时间（0 开盘判定用）：查不到成员行视为
// 未知（ok=false → 按新渠道 0 开盘）。普通列扫描 + Go 侧取 MIN——聚合表达
// 式的扫描结果带驱动类型噪声（sqlite 的 MIN 返回 text），直扫列最稳。
func (e *Settlements) quotaChannelBornAt(ctx context.Context, siteId int, channelId int) (int64, bool) {
	var rows []struct {
		CreatedAt time.Time
	}
	if err := e.Orm.WithContext(ctx).
		Table((&models.SupplyKeyChannel{}).TableName()).
		Select("created_at").
		Where("site_id = ? AND newapi_channel_id = ?", siteId, channelId).
		Scan(&rows).Error; err != nil || len(rows) == 0 {
		return 0, false
	}
	born := rows[0].CreatedAt.Unix()
	for i := 1; i < len(rows); i++ {
		if v := rows[i].CreatedAt.Unix(); v < born {
			born = v
		}
	}
	return born, true
}

// argmaxQuotaRate 按折扣链解析候选模型并取最大折扣（方式2口径）：候选 =
// 站点在该渠道分类上的推送规则明细模型并集；逐模型走 override → 分组 →
// 规则 → 面值，取折扣最大者（同折扣取模型名字典序第一——候选已排序，
// 严格大于才替换，重算同数据同结果）。无候选模型（规则未配明细）按面值
// 1、模型名 "*"。返回 (模型, 折扣, 用到的查表键——冻进快照用)。
func (pc *settleContext) argmaxQuotaRate(overrides map[int]map[string]float64, billOwner, rawOwner int, siteId int64, channelType string) (string, float64, string) {
	candidates := make([]string, 0, 8)
	if lines := pc.rateOf[ruleRateKey{site: siteId, channelType: channelType}]; lines != nil {
		for m := range lines {
			candidates = append(candidates, m)
		}
	}
	sort.Strings(candidates)
	bestModel, bestRate, bestKey := "*", 1.0, rateKeyOf(siteId, channelType, "*")
	if rawOwner != billOwner {
		bestKey = fmt.Sprintf("u%d:%s", rawOwner, bestKey)
	}
	for _, m := range candidates {
		rate := pc.resolveRateOf(overrides, billOwner, rawOwner, siteId, channelType, m)
		if bestModel == "*" || rate > bestRate {
			bestModel, bestRate = m, rate
			bestKey = rateKeyOf(siteId, channelType, m)
			if rawOwner != billOwner {
				bestKey = fmt.Sprintf("u%d:%s", rawOwner, bestKey)
			}
		}
	}
	return bestModel, bestRate, bestKey
}

// prevDayOf 账单日的前一日（2006-01-02，UTC）。
func prevDayOf(billDate string) (string, error) {
	day, err := time.ParseInLocation("2006-01-02", billDate, time.UTC)
	if err != nil {
		return "", verrf("账单日期不合法（应为 2006-01-02）")
	}
	return day.AddDate(0, 0, -1).Format("2006-01-02"), nil
}

// sortedKeysInt int 集合的升序清单（装载入参顺序确定化）。
func sortedKeysInt(set map[int]bool) []int {
	out := make([]int, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	sort.Ints(out)
	return out
}
