package models

import (
	"fmt"
	"strings"
	"time"
)

// 请求日志落库（供货管理 · 请求日志页）。worker 把站点 /api/log/export 流
// 里有归属的消费日志按行抄进来，页面按「人 → 主表（上传批次）→ 明细」查询。
//
// 三张表的键都不是自增 id，也不需要软删除：日志只插不改，过期整段丢弃
// （明细按天分区直接删分区，汇总按小时删行），所以都不内嵌 Model /
// ModelTime（约定见 channel.go 的包注释）。

// RequestLogConsume 是 new-api 的「消费」日志类型（一次成功的请求），也是同步
// 唯一落库的类型：只保存有归属的消费日志。错误日志不是一次请求的用量，
// 退款是记账不是请求，充值 / 管理 / 系统 / 登录更不是；站点上不属于本系统
// 渠道的日志没有归属人——全部在入库前丢弃。表里每一行的 Type 都是它。
const RequestLogConsume = 2

// RequestLogDay is the length of one detail-table partition: a UTC day, in
// unix seconds. A day boundary in any zone would prune as well; UTC is what
// the rest of the worker's day logic already uses.
const RequestLogDay = 24 * 3600

// RequestLogDayStart answers the UTC day start at or before t (unix seconds).
func RequestLogDayStart(t int64) int64 { return t - t%RequestLogDay }

// RequestLogPartitionName is the day partition holding t: "p" plus the day's
// YYYYMMDD. The migration that partitions the table and the worker that
// maintains it both name partitions here, so the two cannot drift apart.
func RequestLogPartitionName(t int64) string {
	return fmt.Sprintf("p%s", time.Unix(RequestLogDayStart(t), 0).UTC().Format("20060102"))
}

// RequestLogPartitionDDL is the statement that turns the (still empty) detail
// table into day partitions: one a day, from the day holding from through the
// day holding to, each holding up to the start of the day after it. The
// migration that partitions the table and the test that proves the statement
// against a real MySQL both call it, so they cannot run two different DDL.
func RequestLogPartitionDDL(from, to int64) string {
	var parts strings.Builder
	for d := RequestLogDayStart(from); d <= RequestLogDayStart(to); d += RequestLogDay {
		if parts.Len() > 0 {
			parts.WriteString(", ")
		}
		fmt.Fprintf(&parts, "PARTITION `%s` VALUES LESS THAN (%d)", RequestLogPartitionName(d), d+RequestLogDay)
	}
	return fmt.Sprintf("ALTER TABLE `%s` PARTITION BY RANGE COLUMNS (created_at) (%s)",
		(&RequestLog{}).TableName(), parts.String())
}

// RequestLog is one request log of a pool's new-api, as the export stream
// carried it. The copy is for querying, not for settlement — the money figures
// stay on the channel snapshot and the bills.
//
// The primary key is the idempotency key: the sync re-reads an overlap of
// every window, and the second copy of a log is dropped by the key alone. It
// is ordered by time (pool, created_at, log_id) because that is the order the
// hour rollup and the retention read in — one range of the clustered index,
// never a scan of the pool.
//
// LogId is the site's own log id, which is why pool_id is part of the key:
// every site counts from 1. A site that keeps its logs in ClickHouse has no
// log ids; the sync writes a negative content hash there instead.
//
// OwnerUserId and SupplyId are copied from the channel at ingest time, not
// joined at read time: ownership never transfers and a channel stays with its
// batch, so the copy is stable. They are what they were when the request
// happened: a channel deleted later keeps its history under the batch it
// belonged to.
//
// The page reaches a row one way only — 人 → 主表 (the hour rollup, which is
// where the owner is settled) → 明细 by batch — so the detail carries a single
// secondary index, on the batch, holding the page's whole sort key
// (created_at, log_id, pool_id): a detail page is one backward walk of it,
// LIMIT rows deep, whatever the range holds.
type RequestLog struct {
	PoolId    int64 `gorm:"primaryKey;autoIncrement:false;type:int;index:idx_nasub_request_log_supply,priority:4"`
	CreatedAt int64 `gorm:"primaryKey;autoIncrement:false;type:int;autoCreateTime:false;index:idx_nasub_request_log_supply,priority:2"` // 请求时间，unix 秒；MySQL 上是分区列
	LogId     int64 `gorm:"primaryKey;autoIncrement:false;type:bigint;index:idx_nasub_request_log_supply,priority:3"`

	OwnerUserId int64  `gorm:"type:int"`
	SupplyId    int64  `gorm:"index:idx_nasub_request_log_supply,priority:1;type:int"`
	ChannelId   int64  `gorm:"type:int"`
	Type        int    `gorm:"type:tinyint"`
	ModelName   string `gorm:"size:64"`

	PromptTokens     int64 `gorm:"type:int"`
	CompletionTokens int64 `gorm:"type:int"`
	Quota            int64 `gorm:"type:bigint"` // 站点原始整数配额；美元在读侧按站点单位换算
	UseTime          int64 `gorm:"type:int"`    // 秒
}

func (*RequestLog) TableName() string { return "nasub_request_log" }

// RequestLogHour is the hour rollup the main table reads: one row per
// (batch, hour, channel). The page lists batches with their numbers for a
// time range; over a month of detail that is millions of rows per batch, and
// here it is at most 24 × channels.
//
// The rollup is derived, and always rewritten whole from the detail rows of
// its hour — never incremented: the sync re-reads overlaps, and a counter fed
// from the stream would count those twice. The primary key starts with the
// batch so a batch's hours are one range.
type RequestLogHour struct {
	SupplyId  int64 `gorm:"primaryKey;autoIncrement:false;type:int"`
	Hour      int64 `gorm:"primaryKey;autoIncrement:false;type:int"` // 整点，unix 秒
	ChannelId int64 `gorm:"primaryKey;autoIncrement:false;type:int"`

	OwnerUserId      int64 `gorm:"index;type:int"`
	Requests         int64
	Quota            int64
	PromptTokens     int64
	CompletionTokens int64
	UseTimeSum       int64
	UseTimeMax       int64
	FirstAt          int64
	LastAt           int64
}

func (*RequestLogHour) TableName() string { return "nasub_request_log_hour" }

// RequestLogCursor is the sync state of one pool. CursorAt is the moment up
// to which the pool's logs are stored: the next window starts CursorAt minus
// the overlap, and the second copy of a row is dropped by the detail key. It
// lives in the same database as the rows and moves in the same transaction as
// the batch that earned it, so a crash re-reads a little and never skips.
//
// DiscardedFrom/To is the gap the sync gave up because the pool fell more
// than the retention behind (a long outage). It is kept so the gap is a fact
// in the table rather than a silent hole.
type RequestLogCursor struct {
	PoolId   int64 `gorm:"primaryKey;autoIncrement:false"`
	CursorAt int64 // unix 秒
	// RolledUntil 是尚未固化进汇总表的第一个整点。
	RolledUntil int64
	// Unsupported：站点没有 /api/log/export，无从同步。
	Unsupported   bool
	DiscardedFrom int64
	DiscardedTo   int64
	LastRunAt     int64
	LastRows      int64
	LastError     string `gorm:"size:512"`
}

func (*RequestLogCursor) TableName() string { return "nasub_request_log_cursor" }
