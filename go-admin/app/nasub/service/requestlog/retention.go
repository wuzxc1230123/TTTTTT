package requestlog

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
)

const (
	// partitionAhead is how many days of day partitions exist beyond today,
	// so the rows of the coming days always have a partition to land in even
	// if the writer skips a few rounds of maintenance.
	partitionAhead = 3
	// deleteBatch / deleteRounds bound one round of the fallback deletion:
	// what is left waits for the next round rather than holding the database.
	deleteBatch  = 2000
	deleteRounds = 100
)

// MaintainReport says what Maintain did.
type MaintainReport struct {
	PartitionsAdded   int
	PartitionsDropped int
	// RowsDeleted counts the fallback's deletions (a table that is not
	// partitioned); a partition drop leaves nothing to count.
	RowsDeleted     int64
	HourRowsDeleted int64
}

// partition is one day partition of the detail table on MySQL. bound is the
// partition's RANGE upper end, exclusive: the start of the day after the one
// it holds.
type partition struct {
	name  string
	bound int64 // -1 = MAXVALUE
}

// Maintain keeps the tables inside the retention. On MySQL the detail table's
// day partitions reach partitionAhead days past today and stop at the
// retention's first day: an expired day goes by dropping its partition, which
// is instant and leaves nothing to purge afterwards. Where the table is not
// partitioned — another database, or a table the migration left whole — the
// expired rows are deleted in batches instead. The rollup rows go at the same
// boundary, so the main table never sums a day whose detail is gone.
func Maintain(ctx context.Context, orm *gorm.DB, keep time.Duration, now int64) (MaintainReport, error) {
	rep := MaintainReport{}
	firstDay := models.RequestLogDayStart(now - int64(keep.Seconds()))
	lastDay := models.RequestLogDayStart(now) + int64(partitionAhead)*models.RequestLogDay
	parts, err := partitions(ctx, orm)
	if err != nil {
		return rep, err
	}
	if len(parts) == 0 {
		n, err := deleteExpired(ctx, orm, firstDay)
		rep.RowsDeleted = n
		if err != nil {
			return rep, err
		}
	} else {
		have := map[string]bool{}
		for _, p := range parts {
			have[p.name] = true
		}
		// New days are added at the end only (MySQL adds a partition past
		// the last one); the names come from the day, so a day never repeats.
		if last := parts[len(parts)-1]; last.bound > 0 {
			for d := last.bound; d <= lastDay; d += models.RequestLogDay {
				name := models.RequestLogPartitionName(d)
				if have[name] {
					continue
				}
				stmt := fmt.Sprintf("ALTER TABLE `%s` ADD PARTITION (PARTITION `%s` VALUES LESS THAN (%d))",
					detailTable, name, d+models.RequestLogDay)
				if err := orm.WithContext(ctx).Exec(stmt).Error; err != nil {
					return rep, fmt.Errorf("add the request log partition %s: %w", name, err)
				}
				have[name] = true
				rep.PartitionsAdded++
			}
		}
		var drop []string
		for _, p := range parts {
			if p.bound > 0 && p.bound <= firstDay {
				drop = append(drop, "`"+p.name+"`")
			}
		}
		if len(drop) > 0 {
			stmt := fmt.Sprintf("ALTER TABLE `%s` DROP PARTITION %s", detailTable, strings.Join(drop, ", "))
			if err := orm.WithContext(ctx).Exec(stmt).Error; err != nil {
				return rep, fmt.Errorf("drop the request log partitions %s: %w", strings.Join(drop, ","), err)
			}
			rep.PartitionsDropped = len(drop)
		}
	}
	h := orm.WithContext(ctx).Where("hour < ?", firstDay).Delete(&models.RequestLogHour{})
	rep.HourRowsDeleted = h.RowsAffected
	return rep, h.Error
}

// partitions lists the detail table's day partitions, none when the database
// is not MySQL or the table is not partitioned.
func partitions(ctx context.Context, orm *gorm.DB) ([]partition, error) {
	if orm.Dialector.Name() != "mysql" {
		return nil, nil
	}
	var rows []struct {
		Name  string
		Descr string
	}
	err := orm.WithContext(ctx).Raw(`SELECT PARTITION_NAME AS name, PARTITION_DESCRIPTION AS descr
		FROM information_schema.PARTITIONS
		WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND PARTITION_NAME IS NOT NULL
		ORDER BY PARTITION_ORDINAL_POSITION`, detailTable).Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("list the request log partitions: %w", err)
	}
	out := make([]partition, 0, len(rows))
	for _, r := range rows {
		p := partition{name: r.Name, bound: -1}
		if v, perr := strconv.ParseInt(r.Descr, 10, 64); perr == nil {
			p.bound = v
		}
		out = append(out, p)
	}
	return out, nil
}

// deleteExpired deletes the detail rows before firstDay in bounded batches,
// each by its key: the fallback for a table without partitions.
func deleteExpired(ctx context.Context, orm *gorm.DB, firstDay int64) (int64, error) {
	var total int64
	for range deleteRounds {
		var keys []models.RequestLog
		err := orm.WithContext(ctx).Model(&models.RequestLog{}).
			Select("pool_id, created_at, log_id").
			Where("created_at < ?", firstDay).Limit(deleteBatch).Scan(&keys).Error
		if err != nil {
			return total, fmt.Errorf("list the expired request logs: %w", err)
		}
		if len(keys) == 0 {
			break
		}
		var sb strings.Builder
		args := make([]any, 0, 3*len(keys))
		sb.WriteString("DELETE FROM " + detailTable + " WHERE (pool_id, created_at, log_id) IN (")
		for i, k := range keys {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString("(?,?,?)")
			args = append(args, k.PoolId, k.CreatedAt, k.LogId)
		}
		sb.WriteByte(')')
		q := orm.WithContext(ctx).Exec(sb.String(), args...)
		if q.Error != nil {
			return total, fmt.Errorf("delete the expired request logs: %w", q.Error)
		}
		total += q.RowsAffected
		if q.RowsAffected == 0 {
			break
		}
	}
	return total, nil
}
