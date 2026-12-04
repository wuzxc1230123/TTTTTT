package requestlog

import (
	"context"
	"sort"
	"strings"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/connection"
)

// The read side. Two queries, in the order the page asks them: the main
// table (a page of batches with their numbers for a time range) and the
// detail (one batch's rows). A time range is mandatory on both — on MySQL it
// is what prunes the detail table to a few day partitions.

const (
	// maxSupplies bounds how many batches one main-table query resolves. The
	// filters run on the batch table first and the rollup second, both small,
	// which only holds while the batch list stays a list.
	maxSupplies = 5000
	// inChunk is how many ids one IN list carries.
	inChunk = 500
	// pageSizeMax is the most detail rows one page answers; pageSizeDefault
	// is what a page without a limit gets.
	pageSizeMax     = 200
	pageSizeDefault = 20
)

// SuppliesQuery narrows the main table: which batches, how, and for whom.
type SuppliesQuery struct {
	Start, End int64 // 时间范围（unix 秒），左闭右开
	Scope      Scope
	// OwnerIDs is the person filter, already resolved by the caller (a master
	// agent's id is its family). It is intersected with Scope, never a way
	// around it.
	OwnerIDs []int64
	Label    string // 批次标识模糊匹配
	Type     int    // 渠道分类；0 = 不限
	Status   int    // 批次状态：1 启用 / 2 停用；0 = 不限
	// Model sums one model only. The rollup has no model grain, so this reads
	// the detail rows — slower than the rollup, within the same range cap.
	Model               string
	PageIndex, PageSize int
	// QuotaPerUnit is the site's quota-per-dollar the Used figures divide by;
	// 0 = unknown, and Used answers 0.
	QuotaPerUnit float64
}

// SupplyLogRow is one batch on the main table: what the batch is, and what
// its channels did in the time range.
type SupplyLogRow struct {
	SupplyID    int      `json:"supply_id"`
	Label       string   `json:"label"`
	Names       []string `json:"names"`
	Type        int      `json:"type"`
	Status      int      `json:"status"`
	OwnerUserID int64    `json:"owner_user_id"`
	OwnerName   string   `json:"owner_name"`
	// Channels is how many of the batch's channels had a request in range.
	Channels         int64   `json:"channels"`
	Requests         int64   `json:"requests"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	Quota            int64   `json:"quota"` // 站点原始配额
	Used             float64 `json:"used"`  // 美元
	AvgUseTime       float64 `json:"avg_use_time"`
	FirstAt          int64   `json:"first_at"`
	LastAt           int64   `json:"last_at"`
}

// SupplyTotals are the numbers of a set of batches added up.
type SupplyTotals struct {
	Supplies         int64   `json:"supplies"`
	Channels         int64   `json:"channels"`
	Requests         int64   `json:"requests"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	Quota            int64   `json:"quota"`
	Used             float64 `json:"used"`
}

// SuppliesPage is one page of the main table: only batches with a request in
// range are listed, the most consumed first.
type SuppliesPage struct {
	List    []SupplyLogRow `json:"list"`
	Count   int            `json:"count"` // 有请求的批次数（筛选后的全部，不是本页）
	Total   SupplyTotals   `json:"total"` // 这些批次的合计
	Start   int64          `json:"start"`
	End     int64          `json:"end"`
	ByModel bool           `json:"by_model"` // true = 数字按模型收窄（改读明细）
}

func (s Scope) restricted() bool {
	return len(s.UserIDs) > 0 || s.UserID > 0 || s.AdminID > 0
}

// Supplies answers one page of the main table.
func Supplies(ctx context.Context, orm *gorm.DB, q SuppliesQuery) (SuppliesPage, error) {
	model := strings.TrimSpace(q.Model)
	if err := checkRange(q.Start, q.End, maxRange); err != nil {
		return SuppliesPage{}, err
	}
	out := SuppliesPage{List: []SupplyLogRow{}, Start: q.Start, End: q.End, ByModel: model != ""}
	owners, none, err := q.Scope.allowed(ctx, orm)
	if err != nil {
		return out, err
	}
	if none {
		return out, nil // 可见集里没有任何人
	}

	// Step 1: the batches. The batch table carries the owner and every
	// main-table filter, so the scope is settled before the numbers are read.
	db := orm.WithContext(ctx).Model(&models.Supply{})
	if len(owners) > 0 {
		db = db.Where("owner_user_id IN ?", owners)
	}
	if len(q.OwnerIDs) > 0 {
		db = db.Where("owner_user_id IN ?", q.OwnerIDs)
	}
	if label := strings.TrimSpace(q.Label); label != "" {
		db = db.Where("label LIKE ?", "%"+label+"%")
	}
	if q.Type > 0 {
		db = db.Where("type = ?", q.Type)
	}
	if q.Status > 0 {
		db = db.Where("status = ?", q.Status)
	}
	var sups []models.Supply
	if err := db.Order("id DESC").Limit(maxSupplies + 1).Find(&sups).Error; err != nil {
		return out, err
	}
	if len(sups) > maxSupplies {
		return out, badRequest("符合条件的批次超过 %d 个，请缩小时间范围或加筛选条件", maxSupplies)
	}
	if model != "" {
		kept := sups[:0]
		for _, sp := range sups {
			if hasModel(sp.Models, model) {
				kept = append(kept, sp)
			}
		}
		sups = kept
	}
	if len(sups) == 0 {
		return out, nil
	}

	// Step 2: the numbers, per batch. Without a model they come off the hour
	// rollup; an hour row is a whole hour, so the range is widened by one hour
	// at its start to include the hour the range starts in (the detail is exact).
	type agg struct {
		SupplyID         int
		Channels         int64
		Requests         int64
		Quota            int64
		PromptTokens     int64
		CompletionTokens int64
		UseTimeSum       int64
		FirstAt          int64
		LastAt           int64
	}
	by := map[int]agg{}
	for _, chunk := range chunks(len(sups), inChunk) {
		ids := make([]int, 0, chunk[1]-chunk[0])
		for _, sp := range sups[chunk[0]:chunk[1]] {
			ids = append(ids, sp.Id)
		}
		var rows []agg
		var err error
		if model == "" {
			err = orm.WithContext(ctx).Model(&models.RequestLogHour{}).
				Select(`supply_id, COUNT(DISTINCT channel_id) AS channels, SUM(requests) AS requests,
					SUM(quota) AS quota, SUM(prompt_tokens) AS prompt_tokens,
					SUM(completion_tokens) AS completion_tokens, SUM(use_time_sum) AS use_time_sum,
					MIN(first_at) AS first_at, MAX(last_at) AS last_at`).
				Where("supply_id IN ? AND hour >= ? AND hour < ?", ids, q.Start-hourSec+1, q.End).
				Group("supply_id").Scan(&rows).Error
		} else {
			err = orm.WithContext(ctx).Model(&models.RequestLog{}).
				Select(`supply_id, COUNT(DISTINCT channel_id) AS channels, COUNT(*) AS requests,
					SUM(quota) AS quota, SUM(prompt_tokens) AS prompt_tokens,
					SUM(completion_tokens) AS completion_tokens,
					SUM(use_time) AS use_time_sum, MIN(created_at) AS first_at, MAX(created_at) AS last_at`).
				Where("supply_id IN ? AND created_at >= ? AND created_at < ? AND model_name = ?",
					ids, q.Start, q.End, model).
				Group("supply_id").Scan(&rows).Error
		}
		if err != nil {
			return out, err
		}
		for _, r := range rows {
			by[r.SupplyID] = r
		}
	}

	// Step 3: the rows — a batch with no numbers in range is not listed —
	// most consumed first, then one page of them.
	rows := make([]SupplyLogRow, 0, len(by))
	for _, sp := range sups {
		a, ok := by[sp.Id]
		if !ok {
			continue
		}
		r := SupplyLogRow{SupplyID: sp.Id, Label: sp.Label, Names: []string{}, Type: sp.Type,
			Status: sp.Status, OwnerUserID: int64(sp.OwnerUserId),
			Channels: a.Channels, Requests: a.Requests,
			PromptTokens: a.PromptTokens, CompletionTokens: a.CompletionTokens, Quota: a.Quota,
			Used: usd(a.Quota, q.QuotaPerUnit), FirstAt: a.FirstAt, LastAt: a.LastAt}
		if a.Requests > 0 {
			r.AvgUseTime = float64(a.UseTimeSum) / float64(a.Requests)
		}
		out.Total.Supplies++
		out.Total.Channels += a.Channels
		out.Total.Requests += a.Requests
		out.Total.PromptTokens += a.PromptTokens
		out.Total.CompletionTokens += a.CompletionTokens
		out.Total.Quota += a.Quota
		rows = append(rows, r)
	}
	out.Total.Used = usd(out.Total.Quota, q.QuotaPerUnit)
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Quota != rows[j].Quota {
			return rows[i].Quota > rows[j].Quota
		}
		return rows[i].SupplyID > rows[j].SupplyID
	})
	out.Count = len(rows)
	page := rows
	if q.PageSize > 0 {
		from := (max(q.PageIndex, 1) - 1) * q.PageSize
		if from >= len(rows) {
			page = []SupplyLogRow{}
		} else {
			to := min(from+q.PageSize, len(rows))
			page = rows[from:to]
		}
	}
	out.List = page

	// Step 4: what the rows only name — the channels' pushed names and the
	// owners' display names.
	ids := make([]int, 0, len(page))
	ownerIDs := make([]int64, 0, len(page))
	for _, r := range page {
		ids = append(ids, r.SupplyID)
		ownerIDs = append(ownerIDs, r.OwnerUserID)
	}
	var nameRows []struct {
		SupplyID int
		Name     string
	}
	if err := orm.WithContext(ctx).Model(&models.Channel{}).
		Select("supply_id, name").Where("supply_id IN ? AND deleted_at = 0", ids).
		Order("supply_id, id").Scan(&nameRows).Error; err != nil {
		return out, err
	}
	names := map[int][]string{}
	for _, n := range nameRows {
		names[n.SupplyID] = append(names[n.SupplyID], n.Name)
	}
	users := userNames(ctx, orm, ownerIDs)
	for i := range out.List {
		out.List[i].Names = append(out.List[i].Names, names[out.List[i].SupplyID]...)
		out.List[i].OwnerName = users[out.List[i].OwnerUserID]
	}
	return out, nil
}

// hasModel says whether a batch's comma-separated model list names model.
func hasModel(list, model string) bool {
	for _, m := range strings.Split(list, ",") {
		if strings.TrimSpace(m) == model {
			return true
		}
	}
	return false
}

// Cursor is where the next detail page starts: the last row of the page
// before it. The three keys are the detail page's order; the site is part of
// it because every site counts its log ids from 1.
type Cursor struct {
	CreatedAt int64 `json:"created_at"`
	LogID     int64 `json:"log_id"`
	PoolID    int64 `json:"pool_id"`
}

// LogsQuery is one detail page. Every row is a consume log — the only type
// the sync keeps — so there is no type filter.
type LogsQuery struct {
	SupplyID     int64
	Start, End   int64
	Scope        Scope
	Model        string // 精确；空 = 不限
	ChannelID    int64  // 0 = 不限
	Cursor       Cursor // 零值 = 第一页
	Limit        int
	QuotaPerUnit float64
}

// LogRow is one request on the detail table: what a consume log says, with
// the channel's pushed name.
type LogRow struct {
	PoolID           int64   `json:"pool_id"`
	LogID            int64   `json:"log_id"`
	CreatedAt        int64   `json:"created_at"`
	Type             int     `json:"type"`
	ModelName        string  `json:"model_name"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	Quota            int64   `json:"quota"`
	Used             float64 `json:"used"`
	UseTime          int64   `json:"use_time"`
	ChannelID        int64   `json:"channel_id"`
	ChannelName      string  `json:"channel_name"`
}

// LogsPage is one page of detail rows, newest first, with the cursor of the
// next page (nil: this was the last one). There is no total: counting a
// month of a busy batch is exactly the query a log table should never run.
type LogsPage struct {
	List []LogRow `json:"list"`
	Next *Cursor  `json:"next"`
}

// Logs answers one detail page of a batch. The batch is checked against the
// scope before a row is read — the page reaches the detail by batch id, and
// an id alone must not be a way around 人.
func Logs(ctx context.Context, orm *gorm.DB, q LogsQuery) (LogsPage, error) {
	out := LogsPage{List: []LogRow{}}
	if q.SupplyID <= 0 {
		return out, badRequest("缺少批次")
	}
	if err := checkRange(q.Start, q.End, maxRange); err != nil {
		return out, err
	}
	owners, none, err := q.Scope.allowed(ctx, orm)
	if err != nil {
		return out, err
	}
	if none {
		// 链上没有任何人：什么批次都看不到，说法与「越界」相同。
		return out, &connection.Error{Status: 404, Msg: "批次不存在"}
	}
	batch := orm.WithContext(ctx).Model(&models.Supply{}).Where("id = ?", q.SupplyID)
	if len(owners) > 0 {
		batch = batch.Where("owner_user_id IN ?", owners)
	}
	var seen int64
	if err := batch.Count(&seen).Error; err != nil {
		return out, err
	}
	if seen == 0 {
		// 越界与不存在同一句话：不确认存在性（与批次启停同尺）。
		return out, &connection.Error{Status: 404, Msg: "批次不存在"}
	}

	// The scope is on the rows too, not only on the batch: the rows carry
	// the owner they had when the request happened.
	d := orm.WithContext(ctx).Model(&models.RequestLog{}).
		Where("supply_id = ? AND created_at >= ? AND created_at < ?", q.SupplyID, q.Start, q.End)
	if len(owners) > 0 {
		d = d.Where("owner_user_id IN ?", owners)
	}
	if model := strings.TrimSpace(q.Model); model != "" {
		d = d.Where("model_name = ?", model)
	}
	if q.ChannelID > 0 {
		d = d.Where("channel_id = ?", q.ChannelID)
	}
	if c := q.Cursor; c.CreatedAt > 0 {
		// 续页：排序键 (created_at, log_id, pool_id) 严格小于上一页最后一行。
		d = d.Where(`(created_at < ? OR (created_at = ? AND log_id < ?)
			OR (created_at = ? AND log_id = ? AND pool_id < ?))`,
			c.CreatedAt, c.CreatedAt, c.LogID, c.CreatedAt, c.LogID, c.PoolID)
	}
	limit := q.Limit
	if limit <= 0 {
		limit = pageSizeDefault
	}
	limit = min(limit, pageSizeMax)
	var rows []models.RequestLog
	if err := d.Order("created_at DESC, log_id DESC, pool_id DESC").Limit(limit + 1).
		Find(&rows).Error; err != nil {
		return out, err
	}
	if len(rows) > limit {
		rows = rows[:limit]
		last := rows[len(rows)-1]
		out.Next = &Cursor{CreatedAt: last.CreatedAt, LogID: last.LogId, PoolID: last.PoolId}
	}
	channelIDs := make([]int64, 0, len(rows))
	for _, r := range rows {
		channelIDs = append(channelIDs, r.ChannelId)
	}
	names := channelNames(ctx, orm, channelIDs)
	out.List = make([]LogRow, 0, len(rows))
	for _, r := range rows {
		out.List = append(out.List, LogRow{
			PoolID: r.PoolId, LogID: r.LogId, CreatedAt: r.CreatedAt, Type: r.Type,
			ModelName: r.ModelName, PromptTokens: r.PromptTokens, CompletionTokens: r.CompletionTokens,
			Quota: r.Quota, Used: usd(r.Quota, q.QuotaPerUnit), UseTime: r.UseTime,
			ChannelID: r.ChannelId, ChannelName: names[r.ChannelId],
		})
	}
	return out, nil
}

// channelNames answers the pushed names of channels by id, soft-deleted
// ones included: a channel removed since still names its rows.
func channelNames(ctx context.Context, orm *gorm.DB, ids []int64) map[int64]string {
	out := map[int64]string{}
	for _, chunk := range chunks64(ids, inChunk) {
		var rows []struct {
			ID   int64
			Name string
		}
		if err := orm.WithContext(ctx).Table("nasub_channel").
			Select("id, name").Where("id IN ?", chunk).Scan(&rows).Error; err != nil {
			continue // 名字读不到就留空，不拖垮明细
		}
		for _, r := range rows {
			out[r.ID] = r.Name
		}
	}
	return out
}

// userNames answers display names by user id, best effort (a deleted user
// shows an empty name, as the other pages do).
func userNames(ctx context.Context, orm *gorm.DB, ids []int64) map[int64]string {
	out := map[int64]string{}
	for _, chunk := range chunks64(ids, inChunk) {
		var rows []struct {
			UserID   int64
			Username string
		}
		if err := orm.WithContext(ctx).Table("sys_user").
			Select("user_id, username").Where("user_id IN ?", chunk).Scan(&rows).Error; err != nil {
			continue
		}
		for _, r := range rows {
			out[r.UserID] = r.Username
		}
	}
	return out
}

// usd converts a quota sum with the site's quota-per-dollar.
func usd(quota int64, unit float64) float64 {
	if unit <= 0 {
		return 0
	}
	return float64(quota) / unit
}

// chunks answers the [from, to) index ranges of n items, inChunk at a time.
func chunks(n, size int) [][2]int {
	var out [][2]int
	for i := 0; i < n; i += size {
		out = append(out, [2]int{i, min(i+size, n)})
	}
	return out
}

// chunks64 splits ids into lists of at most size, skipping an empty input.
func chunks64(ids []int64, size int) [][]int64 {
	if len(ids) == 0 {
		return nil
	}
	var out [][]int64
	for i := 0; i < len(ids); i += size {
		out = append(out, ids[i:min(i+size, len(ids))])
	}
	return out
}
