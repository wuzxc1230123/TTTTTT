package models

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// The partition arithmetic the migration and the worker share: UTC day starts,
// day names, and the DDL that lays the first day partitions down.

func TestRequestLogDayArithmetic(t *testing.T) {
	// 1_800_000_045 is 2027-01-15 08:00:45 UTC: hour-aligned, not day-aligned,
	// so the day start is 08:00 earlier than the instant.
	const at = 1_800_000_045
	want := time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC).Unix()
	if got := RequestLogDayStart(at); got != want || at-want != 8*3600+45 {
		t.Fatalf("day start = %d, want %d", got, want)
	}
	if got, want := RequestLogPartitionName(at), "p20270115"; got != want {
		t.Fatalf("partition name = %s, want %s", got, want)
	}
}

func TestRequestLogPartitionDDL(t *testing.T) {
	const day = RequestLogDay
	// What the migration asks for: 15 days back through 3 days ahead of today.
	today := time.Date(2027, 1, 15, 3, 0, 0, 0, time.UTC).Unix()
	if got := RequestLogDayStart(today); got != today-3*3600 {
		t.Fatalf("%d is not a day start: %d", today, got)
	}
	ddl := RequestLogPartitionDDL(today-15*day, today+3*day)

	const head = "ALTER TABLE `nasub_request_log` PARTITION BY RANGE COLUMNS (created_at) ("
	if !strings.HasPrefix(ddl, head) || !strings.HasSuffix(ddl, ")") {
		t.Fatalf("ddl = %s", ddl)
	}
	// A partition a day: 15 back + today + 3 ahead = 19.
	parts := strings.Split(strings.TrimSuffix(strings.TrimPrefix(ddl, head), ")"), ", ")
	if len(parts) != 19 {
		t.Fatalf("%d partitions in the ddl, want 19:\n%s", len(parts), ddl)
	}
	var prev int64
	for i, p := range parts {
		var name string
		var bound int64
		// The backquotes come off first: %s would otherwise read past them.
		if _, err := fmt.Sscanf(strings.ReplaceAll(p, "`", ""), "PARTITION p%s VALUES LESS THAN (%d)", &name, &bound); err != nil {
			t.Fatalf("partition %q: %v", p, err)
		}
		// Each partition ends where the day after it starts, and the next one
		// begins exactly there: no day is left without a partition.
		if i > 0 && bound-prev != day {
			t.Fatalf("partition %d (%s) breaks the day stride: bound %d after %d", i, name, bound, prev)
		}
		prev = bound
	}
	if first, want := parts[0], "PARTITION `p20261231` VALUES LESS THAN (1798761600)"; first != want {
		t.Fatalf("first = %s, want %s", first, want)
	}
	if last, want := parts[18], "PARTITION `p20270118` VALUES LESS THAN (1800316800)"; last != want {
		t.Fatalf("last = %s, want %s", last, want)
	}
}
