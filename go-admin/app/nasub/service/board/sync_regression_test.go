package board

import (
	"context"
	"fmt"
	"go-admin/app/nasub/service/newapi"
	"testing"
	"time"
)

type syncRegressionDataClient struct {
	countingClient
	fail bool
}

func (f *syncRegressionDataClient) QuotaData(ctx context.Context, start, end int64) ([]newapi.QuotaDataRow, error) {
	f.dataCalls++
	if f.fail {
		return nil, fmt.Errorf("audit transient aggregate failure")
	}
	return f.rows, nil
}

func TestSyncRegressionBoardRecoversAfterOneDataReadFailure(t *testing.T) {
	api := &syncRegressionDataClient{countingClient: countingClient{
		stat: newapi.LogStat{Quota: 500000, Rpm: 4, Tpm: 900},
		rows: []newapi.QuotaDataRow{{CreatedAt: time.Now().Add(-2 * time.Hour).Truncate(time.Hour).Unix(), ModelName: "gpt-5", Count: 30, Quota: 500000, TokenUsed: 40000}},
	}}
	tgt := target(2, "audit", api)
	fs := &FetchState{}
	good := RoundWith(context.Background(), []Target{tgt}, nil, fs)
	api.stat.Quota = 1000000
	api.fail = true
	failed := RoundWith(context.Background(), []Target{tgt}, good, fs)
	api.fail = false
	recovered := RoundWith(context.Background(), []Target{tgt}, failed, fs)
	if api.dataCalls != 3 || recovered.Sites[0].Requests != 30 {
		t.Fatalf("dataCalls=%d (want 3), recovered requests=%d (want 30), series=%d, stale=%v", api.dataCalls, recovered.Sites[0].Requests, len(recovered.Sites[0].Series), recovered.Sites[0].Stale)
	}
}
