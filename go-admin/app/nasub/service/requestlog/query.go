package requestlog

import (
	"context"
	"strings"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/connection"
)

// The read side: the detail — a flat page of consume rows across the
// caller's visible batches, narrowed by filters rather than by batch
// (SupplyID narrows it to one batch for the old drill-in). A time range is
// mandatory — on MySQL it is what prunes the detail table to a few day
// partitions. The numbers a page sums itself; no rollup is kept.

const (
	// inChunk is how many ids one IN list carries.
	inChunk = 500
	// pageSizeMax is the most detail rows one page answers; pageSizeDefault
	// is what a page without a limit gets.
	pageSizeMax     = 200
	pageSizeDefault = 20
)

func (s Scope) restricted() bool {
	return len(s.UserIDs) > 0 || s.UserID > 0 || s.AdminID > 0
}

// Cursor is where the next detail page starts: the last row of the page
// before it. The three keys are the detail page's order; the site is part of
// it because every site counts its log ids from 1.
type Cursor struct {
	CreatedAt int64 `json:"created_at"`
	LogID     int64 `json:"log_id"`
	PoolID    int64 `json:"pool_id"`
}

// LogsQuery is one detail page. SupplyID narrows it to one batch; zero (the
// page's flat read) answers every visible batch's rows. Every row is a
// consume log — the only type the sync keeps — so there is no type filter.
type LogsQuery struct {
	SupplyID     int64 // 0 = 可见集内的全部批次
	Start, End   int64
	Scope        Scope
	Label        string // 批次标识模糊匹配；标识在批次表上，明细行只带 supply_id
	Model        string // 精确；空 = 不限
	ChannelID    int64  // 0 = 不限
	Cursor       Cursor // 零值 = 第一页
	Limit        int
	QuotaPerUnit float64
}

// LogRow is one request on the detail table: what a consume log says, with
// the references the page shows filled in — the channel's pushed name, the
// batch's label and channel group, the owner's display name.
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
	// 行所属批次（标识 + 渠道分组）与请求发生时的归属人——都是行上只有 id
	// 的引用，读侧补名，读不到就留空，不拖垮明细。
	SupplyID    int64  `json:"supply_id"`
	SupplyLabel string `json:"supply_label"`
	GroupName   string `json:"group_name"`
	OwnerUserID int64  `json:"owner_user_id"`
	OwnerName   string `json:"owner_name"`
}

// LogsPage is one page of detail rows, newest first, with the cursor of the
// next page (nil: this was the last one). There is no total: counting a
// month of a busy batch is exactly the query a log table should never run.
type LogsPage struct {
	List []LogRow `json:"list"`
	Next *Cursor  `json:"next"`
}

// Logs answers one detail page: every visible batch's rows in the range,
// newest first, narrowed by the query's filters. SupplyID pins it to one
// batch (the drill-in) — the batch is then checked against the scope before
// a row is read, because an id alone must not be a way around 人.
func Logs(ctx context.Context, orm *gorm.DB, q LogsQuery) (LogsPage, error) {
	out := LogsPage{List: []LogRow{}}
	if err := checkRange(q.Start, q.End, maxRange); err != nil {
		return out, err
	}
	owners, none, err := q.Scope.allowed(ctx, orm)
	if err != nil {
		return out, err
	}
	if q.SupplyID > 0 {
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
	} else if none {
		// 平铺读没有批次可指名：可见集为空就是一页空行，与主表同一说法。
		return out, nil
	}

	// The scope is on the rows too, not only on the batch: the rows carry
	// the owner they had when the request happened.
	d := orm.WithContext(ctx).Model(&models.RequestLog{}).
		Where("created_at >= ? AND created_at < ?", q.Start, q.End)
	if q.SupplyID > 0 {
		d = d.Where("supply_id = ?", q.SupplyID)
	}
	if len(owners) > 0 {
		d = d.Where("owner_user_id IN ?", owners)
	}
	if label := strings.TrimSpace(q.Label); label != "" {
		// 标识在批次表上：子查询圈出匹配的批次（批次表小，主表同款筛选）。
		d = d.Where("supply_id IN (?)", orm.WithContext(ctx).Model(&models.Supply{}).
			Select("id").Where("label LIKE ?", "%"+label+"%"))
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

	// 行上只有 id 的引用，各查各的小表补名：渠道推送名（软删的也带）、批次
	// 标识与分组、归属人显示名——读不到就留空，不拖垮明细。
	channelIDs := make([]int64, 0, len(rows))
	supplyIDs := make([]int64, 0, len(rows))
	ownerIDs := make([]int64, 0, len(rows))
	for _, r := range rows {
		channelIDs = append(channelIDs, r.ChannelId)
		supplyIDs = append(supplyIDs, r.SupplyId)
		ownerIDs = append(ownerIDs, r.OwnerUserId)
	}
	names := channelNames(ctx, orm, channelIDs)
	batches := supplyBatches(ctx, orm, supplyIDs)
	groupIDs := make([]int64, 0, len(batches))
	for _, b := range batches {
		if b.GroupID > 0 {
			groupIDs = append(groupIDs, b.GroupID)
		}
	}
	groups := groupNames(ctx, orm, groupIDs)
	users := userNames(ctx, orm, ownerIDs)
	out.List = make([]LogRow, 0, len(rows))
	for _, r := range rows {
		b := batches[r.SupplyId]
		out.List = append(out.List, LogRow{
			PoolID: r.PoolId, LogID: r.LogId, CreatedAt: r.CreatedAt, Type: r.Type,
			ModelName: r.ModelName, PromptTokens: r.PromptTokens, CompletionTokens: r.CompletionTokens,
			Quota: r.Quota, Used: usd(r.Quota, q.QuotaPerUnit), UseTime: r.UseTime,
			ChannelID: r.ChannelId, ChannelName: names[r.ChannelId],
			SupplyID: r.SupplyId, SupplyLabel: b.Label,
			GroupName:   groups[b.GroupID],
			OwnerUserID: r.OwnerUserId, OwnerName: users[r.OwnerUserId],
		})
	}
	return out, nil
}

// supplyBatch is the part of a batch a log row shows: its label and the
// channel group it was matched under.
type supplyBatch struct {
	Label   string
	GroupID int64
}

// supplyBatches answers the batches behind log rows by id, label and group.
// A batch hard-deleted since (its channels go first, but a stray row can
// outlive it) shows empty — the same best effort as the other names.
func supplyBatches(ctx context.Context, orm *gorm.DB, ids []int64) map[int64]supplyBatch {
	out := map[int64]supplyBatch{}
	for _, chunk := range chunks64(ids, inChunk) {
		var rows []struct {
			ID      int64
			Label   string
			GroupID int
		}
		if err := orm.WithContext(ctx).Table("nasub_supply").
			Select("id, label, group_id").Where("id IN ?", chunk).Scan(&rows).Error; err != nil {
			continue // 标识读不到就留空，不拖垮明细
		}
		for _, r := range rows {
			out[r.ID] = supplyBatch{Label: r.Label, GroupID: int64(r.GroupID)}
		}
	}
	return out
}

// groupNames answers the channel groups' names by id, best effort: a group
// deleted since shows empty, as the other names do.
func groupNames(ctx context.Context, orm *gorm.DB, ids []int64) map[int64]string {
	out := map[int64]string{}
	for _, chunk := range chunks64(ids, inChunk) {
		var rows []struct {
			ID   int64
			Name string
		}
		if err := orm.WithContext(ctx).Table("nasub_channel_group").
			Select("id, name").Where("id IN ?", chunk).Scan(&rows).Error; err != nil {
			continue
		}
		for _, r := range rows {
			out[r.ID] = r.Name
		}
	}
	return out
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
