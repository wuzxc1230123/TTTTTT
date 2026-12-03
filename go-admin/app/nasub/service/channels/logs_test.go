package channels

import (
	"math"
	"testing"
	"time"

	"go-admin/app/nasub/service/newapi"
)

// 窗口钳制是页面对用户的承诺（跨度与回溯 ≤7 天），错一档就是慢查询
// 或越权回溯；换算错一档就是错账。这两个纯函数各覆盖一条主路径。
func TestClampLogWindow(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	day := int64(86400)
	cases := []struct {
		name               string
		start, end         int64
		wantStart, wantEnd int64
	}{
		{"默认窗口：end=now，start=前一小时", 0, 0, now.Unix() - 3600, now.Unix()},
		{"未来 end 拉回 now", 0, now.Unix() + 999, now.Unix() - 3600, now.Unix()},
		{"跨度超 7 天钳到 7 天", now.Unix() - 30*day, now.Unix(), now.Unix() - 7*day, now.Unix()},
		{"回溯超 7 天钳到 7 天", now.Unix() - 30*day, now.Unix() - 6*day, now.Unix() - 7*day, now.Unix() - 6*day},
		{"start 晚于 end 归到 end", now.Unix() - 60, now.Unix() - 3600, now.Unix() - 3600, now.Unix() - 3600},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			start, end := clampLogWindow(tc.start, tc.end, now)
			if start != tc.wantStart || end != tc.wantEnd {
				t.Fatalf("clampLogWindow(%d,%d) = (%d,%d), want (%d,%d)",
					tc.start, tc.end, start, end, tc.wantStart, tc.wantEnd)
			}
		})
	}
}

func TestRequestLogRowConversion(t *testing.T) {
	perUnit := 500000.0 // 站点额度单位：quota/perUnit = 美元
	entry := newapi.LogEntry{
		Id: 7, CreatedAt: 1_700_000_000, Type: 2, ModelName: "gpt-x",
		Quota: 1_000_000, PromptTokens: 3, CompletionTokens: 1537,
		UseTime: 33, IsStream: true, TokenName: "site-customer-token",
		Extra: newapi.LogExtra{CacheTokens: 10.7, CacheCreationTokens: 5, FRTMs: 820.9},
	}
	row := requestLogRow(entry, perUnit, false)
	if row.Usd != 2.0 {
		t.Fatalf("usd = %v, want 2.0", row.Usd)
	}
	if want := math.Round(1537.0/33*10) / 10; row.StreamSpeed != want {
		t.Fatalf("stream speed = %v, want %v", row.StreamSpeed, want)
	}
	if row.CacheTokens != 10 || row.CacheCreationTokens != 5 || row.FRTMs != 820 {
		t.Fatalf("extra = %v/%v/%v, want 10/5/820", row.CacheTokens, row.CacheCreationTokens, row.FRTMs)
	}
	if row.TokenName != "site-customer-token" {
		t.Fatalf("admin token_name = %q, want the site's own value", row.TokenName)
	}

	// 站点单位未知：金额置 0（页面口径注明），其余字段照常
	row = requestLogRow(entry, 0, false)
	if row.Usd != 0 {
		t.Fatalf("usd with unknown unit = %v, want 0", row.Usd)
	}

	// 非流式无速度
	entry.IsStream = false
	if row = requestLogRow(entry, perUnit, false); row.StreamSpeed != 0 {
		t.Fatalf("non-stream speed = %v, want 0", row.StreamSpeed)
	}

	// frt 负数是站点「未写」的哨兵值（非流式默认 start−1s），不下发给页面
	entry.Extra.FRTMs = -1000
	if row = requestLogRow(entry, perUnit, false); row.FRTMs != 0 {
		t.Fatalf("negative frt = %v, want 0", row.FRTMs)
	}

	// 整数秒截断：0 表示不足 1 秒，原样下发（页面按「<1秒」呈现）
	entry.UseTime = 0
	if row = requestLogRow(entry, perUnit, false); row.UseTime != 0 {
		t.Fatalf("sub-second use_time = %v, want 0", row.UseTime)
	}
}

// token_name 是站点侧令牌名（站点客户的命名）：账单页门户/后台共用，
// 但站点客户标识不随行下发给供应商——供应商直接调 API 也拿不到。
func TestRequestLogRowTokenNameHiddenFromSupplier(t *testing.T) {
	entry := newapi.LogEntry{Id: 7, ModelName: "gpt-x", TokenName: "site-customer-token"}
	if row := requestLogRow(entry, 500000, true); row.TokenName != "" {
		t.Fatalf("supplier token_name = %q, want blank", row.TokenName)
	}
	if row := requestLogRow(entry, 500000, false); row.TokenName != "site-customer-token" {
		t.Fatalf("admin token_name = %q, want the site's own value", row.TokenName)
	}
}

func TestQuotaUsd(t *testing.T) {
	if got := quotaUsd(1_500_000, 500_000); got != 3 {
		t.Fatalf("quotaUsd = %v, want 3", got)
	}
	if got := quotaUsd(100, 0); got != 0 {
		t.Fatalf("quotaUsd(unit 0) = %v, want 0", got)
	}
}
