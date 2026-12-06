package models

import (
	"fmt"
	"strings"
	"time"
)

// 请求日志落库（供货管理 · 请求日志页）。worker 把站点 /api/log/export 流
// 里有归属的消费日志按行抄进来，页面直接平铺读明细（可按批次收窄）；
// 数字由页面自己聚合，不落汇总表。
//
// 两张表的键都不是自增 id，也不需要软删除：日志只插不改，过期整段丢弃
// （明细按天分区直接删分区，游标随站点的同步状态走），所以都不内嵌
// Model / ModelTime（约定见 channel.go 的包注释）。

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
// The page reads the detail flat — every visible batch's rows, newest first,
// narrowed by time / person / batch label / model / channel — or pinned to
// one batch. Either order it can ask for is carried by one secondary index:
// idx_nasub_request_log_supply (on the batch) and idx_nasub_request_log_time
// (created_at, log_id, pool_id), the detail's whole sort key. A page is one
// backward walk of whichever index the filter picked, LIMIT rows deep,
// whatever the range holds — without the time index a flat newest-first page
// over the whole retention is exactly the full scan a log table should
// never run.
type RequestLog struct {
	PoolId    int64 `gorm:"primaryKey;autoIncrement:false;type:int;index:idx_nasub_request_log_supply,priority:4;index:idx_nasub_request_log_time,priority:3"`
	CreatedAt int64 `gorm:"primaryKey;autoIncrement:false;type:int;autoCreateTime:false;index:idx_nasub_request_log_supply,priority:2;index:idx_nasub_request_log_time,priority:1"` // 请求时间，unix 秒；MySQL 上是分区列
	LogId     int64 `gorm:"primaryKey;autoIncrement:false;type:bigint;index:idx_nasub_request_log_supply,priority:3;index:idx_nasub_request_log_time,priority:2"`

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
	// DebtLo/DebtHi 是欠账段 [DebtLo, DebtHi]（unix 秒，0 = 无欠账）：一个没
	// 读完的窗口把流截在存档点上，窗口底下的行还欠着。它与游标同事务落库
	// （commit），重启后由 Plan 读回——欠账只在内存的话，断流和下次补读之间
	// 一次崩溃就把这段永久跳过（overlap 够不到）。DebtHi 是含在内的顶（存档
	// 点 + 1，截断的那个整秒都欠），DebtLo 是欠账窗的起点。
	DebtLo        int64
	DebtHi        int64
	Unsupported   bool
	DiscardedFrom int64
	DiscardedTo   int64
	LastRunAt     int64
	LastRows      int64
	LastError     string `gorm:"size:512"`
}

func (*RequestLogCursor) TableName() string { return "nasub_request_log_cursor" }
