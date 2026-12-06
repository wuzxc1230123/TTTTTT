package worker

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/syncinfra"
)

// keysAPI 记密钥读取与开关：keys 是这个站点上渠道各把密钥的状态。
type keysAPI struct {
	*multiPageAPI
	keys    []newapi.KeyStatus
	reads   int
	toggled []string
}

func (f *keysAPI) KeyStatuses(ctx context.Context, channelID int) ([]newapi.KeyStatus, error) {
	f.reads++
	return f.keys, nil
}

func (f *keysAPI) SetKeyEnabled(ctx context.Context, channelID, index int, enabled bool) error {
	f.toggled = append(f.toggled, fmt.Sprintf("%d:%d:%v", channelID, index, enabled))
	return nil
}

// 密钥对齐的两次读（领头投放的密钥、目标投放的密钥）走读预算。此前它们
// 绕过预算直打站点：一堆积压的对齐作业一次全问出去，站点的限速与预算
// 正在攒的额度都拦不住。没有额度时作业推迟，不算失败。
func TestKeyAlignmentReadsGoThroughTheBudget(t *testing.T) {
	// 领头站点（池 1）上第 2 把密钥停用；目标站点（池 2）上还开着。
	lead := &keysAPI{multiPageAPI: &multiPageAPI{}, keys: []newapi.KeyStatus{{Status: 1}, {Status: 0}}}
	target := &keysAPI{multiPageAPI: &multiPageAPI{}, keys: []newapi.KeyStatus{{Status: 1}, {Status: 1}}}
	home := &connection.Pool{ID: 1, Name: "home", QuotaPerUnit: 500000, API: lead}
	far := &connection.Pool{ID: 2, Name: "far", QuotaPerUnit: 500000, API: target}
	j := channels.Job{ChannelID: 407, PoolID: 2, NewAPIID: 12}

	build := func(tokens int) *Pusher {
		t.Helper()
		p := &Pusher{DB: refreshDB(t),
			Pools:  func() *connection.Pools { return connection.Fixed(home, far) },
			Budget: syncinfra.NewStrictBudget(tokens, time.Hour), Egress: syncinfra.NewEgressPool(nil)}
		p.ensureMaps()
		if err := p.DB.Create(&models.Channel{Id: 407, WantStatus: 1, Name: "ch407"}).Error; err != nil {
			t.Fatalf("seed channel: %v", err)
		}
		for _, pl := range []models.ChannelPlacement{
			{ChannelId: 407, PoolId: 1, State: "created", NewapiChannelId: idPtr(11)},
			{ChannelId: 407, PoolId: 2, State: "created", NewapiChannelId: idPtr(12), KeysDirty: true},
		} {
			if err := p.DB.Create(&pl).Error; err != nil {
				t.Fatalf("seed placement: %v", err)
			}
		}
		return p
	}

	// 两枚令牌：两个站点各读一次，差异的那把密钥照常对齐。
	p := build(2)
	if err := p.alignKeys(context.Background(), far, j); err != nil {
		t.Fatalf("align keys: %v", err)
	}
	if lead.reads != 1 || target.reads != 1 {
		t.Fatalf("key reads = %d on the lead, %d on the target, want 1 and 1", lead.reads, target.reads)
	}
	if len(target.toggled) != 1 || target.toggled[0] != "12:1:false" {
		t.Fatalf("toggled %v, want the target's second key switched off", target.toggled)
	}
	// 每个站点各一份 2 枚的预算：领头站点花在读上一枚，目标站点读、写各一枚。
	ctx := context.Background()
	if left := p.Egress.TotalRemaining(ctx, p.Budget, 1) + p.Egress.TotalRemaining(ctx, p.Budget, 2); left != 1 {
		t.Fatalf("%d tokens left of 4 across the two pools, want 1 — each key read is one token of its own pool", left)
	}

	// 预算是按站点分的。目标站点这一拍的两枚都已被刷新用掉：读得了领头的
	// 密钥，目标的那次读没有额度——作业推迟，密钥不动。
	lead, target = &keysAPI{multiPageAPI: &multiPageAPI{}, keys: lead.keys}, &keysAPI{multiPageAPI: &multiPageAPI{}, keys: target.keys}
	home.API, far.API = lead, target
	p = build(2)
	for range 2 {
		if !p.Budget.Allow(ctx, 2, 0, 1) {
			t.Fatal("setup: take the target pool's tokens for this beat")
		}
	}
	err := p.alignKeys(ctx, far, j)
	if !errors.Is(err, errRate) {
		t.Fatalf("align keys without the token for the target's read: err = %v, want errRate (put off, not failed)", err)
	}
	if lead.reads != 1 || target.reads != 0 || len(target.toggled) != 0 {
		t.Fatalf("reads %d/%d, toggled %v — nothing may be asked or switched without a token", lead.reads, target.reads, target.toggled)
	}

	// 领头站点的额度也被用着：一次都不读。
	lead, target = &keysAPI{multiPageAPI: &multiPageAPI{}, keys: lead.keys}, &keysAPI{multiPageAPI: &multiPageAPI{}, keys: target.keys}
	home.API, far.API = lead, target
	p = build(2)
	for _, id := range []int64{1, 2} {
		for range 2 {
			if !p.Budget.Allow(ctx, id, 0, 1) {
				t.Fatalf("setup: take pool %d's tokens for this beat", id)
			}
		}
	}
	if err := p.alignKeys(ctx, far, j); !errors.Is(err, errRate) {
		t.Fatalf("align keys without any token: err = %v, want errRate", err)
	}
	if lead.reads != 0 || target.reads != 0 {
		t.Fatalf("reads %d/%d without a token, want none", lead.reads, target.reads)
	}
}
