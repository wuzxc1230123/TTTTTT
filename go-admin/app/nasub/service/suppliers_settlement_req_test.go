package service

import (
	"strings"
	"testing"
	"time"

	"go-admin/app/nasub/service/dto"
)

// validateSettlement is every check a settlement request's own words go
// through, before a row is read. It used to be the first 25 lines of
// RecordSettlement, where nothing exercised the rejections on their own.
func TestSettlementRequestsOwnWordsAreChecked(t *testing.T) {
	now := time.Now().Unix()
	cases := map[string]struct {
		req   dto.SettlementReq
		dated bool // a period comes back with the request
	}{
		"an ordinary payment":                            {dto.SettlementReq{Id: 7, AmountUsd: 12.5}, false},
		"the rate 0 means not filled in":                 {dto.SettlementReq{AmountUsd: 12.5, ExchangeRate: 0}, false},
		"a payment dated in the past":                    {dto.SettlementReq{AmountUsd: 12.5, PaidAt: now - 86400}, true},
		"a payment dated up to a day ahead (clock skew)": {dto.SettlementReq{AmountUsd: 12.5, PaidAt: now + 3600}, true},
		"a negative amount only as a reversal":           {dto.SettlementReq{AmountUsd: -12.5, ReversesId: 3}, false},
		"a note that is only whitespace is fine":         {dto.SettlementReq{AmountUsd: 12.5, Note: strings.Repeat(" ", 300)}, false},
	}
	for name, c := range cases {
		dated, err := validateSettlement(c.req)
		if err != nil {
			t.Errorf("%s: refused: %v", name, err)
			continue
		}
		if c.dated != (dated != nil) {
			t.Errorf("%s: dated = %v, want %v", name, dated, c.dated)
		}
	}

	refused := map[string]dto.SettlementReq{
		"an amount beyond 10^12":                  {AmountUsd: 2e12},
		"an amount below -10^12":                  {AmountUsd: -2e12, ReversesId: 3},
		"a rate under 0.1":                        {AmountUsd: 1, ExchangeRate: 0.05},
		"a rate over 100":                         {AmountUsd: 1, ExchangeRate: 101},
		"a note over 200 characters":              {AmountUsd: 1, Note: strings.Repeat("备", 201)},
		"a negative amount that reverses nothing": {AmountUsd: -1},
		"a payment dated beyond a day ahead":      {AmountUsd: 1, PaidAt: now + 2*86400},
	}
	for name, req := range refused {
		dated, err := validateSettlement(req)
		if err == nil {
			t.Errorf("%s: accepted (dated %v)", name, dated)
		}
	}
}
