package accountstate

import (
	"testing"
	"time"
)

// 账号状态的记忆只为一件事服务：库读不出来的时候，停用过的账号照样进不来。
// 「停用」不过期（只有读得到的检查能改它），「启用」静默一阵就作废（回到无从
// 判断），没见过的账号无从判断。
func TestLastAnswersWhatWasRemembered(t *testing.T) {
	at := time.Unix(1_800_000_000, 0)
	old := now
	now = func() time.Time { return at }
	t.Cleanup(func() { now = old })

	if _, ok := Last(1); ok {
		t.Fatal("an account never checked must read as unknown")
	}

	// 停用的记忆不随时间作废。
	Remember(1, false)
	at = at.Add(24 * time.Hour)
	if active, ok := Last(1); !ok || active {
		t.Fatalf("a disabled account after a day: active=%v ok=%v, want remembered disabled", active, ok)
	}

	// 启用的记忆静默超过 memory 才作废；被重新读到就续上。
	Remember(2, true)
	at = at.Add(memory - time.Second)
	if active, ok := Last(2); !ok || !active {
		t.Fatalf("an active account inside memory: active=%v ok=%v, want remembered active", active, ok)
	}
	at = at.Add(2 * time.Second)
	if _, ok := Last(2); ok {
		t.Fatal("an active account quiet past memory must read as unknown")
	}
	Remember(2, true)
	if active, ok := Last(2); !ok || !active {
		t.Fatalf("a refreshed mark: active=%v ok=%v, want remembered active", active, ok)
	}

	// 记忆按账号各记各的；一次读得到的检查改写上一次的结论。
	Remember(1, true)
	if active, ok := Last(1); !ok || !active {
		t.Fatalf("a re-enabled account: active=%v ok=%v, want remembered active", active, ok)
	}
	if active, ok := Last(3); ok {
		t.Fatalf("the conclusion leaked to another account: active=%v", active)
	}
}

// 表有顶：满了只清掉静默的「启用」，停用的记忆不清。
func TestRememberRetiresOnlyQuietActiveMarks(t *testing.T) {
	at := time.Unix(1_800_000_000, 0)
	old := now
	now = func() time.Time { return at }
	t.Cleanup(func() {
		now = old
		mu.Lock()
		seen = map[int]mark{}
		mu.Unlock()
	})

	mu.Lock()
	seen = map[int]mark{}
	mu.Unlock()
	// 先记住一个启用的与一个停用的，再过一小时把表填满。
	Remember(2, true)
	Remember(1, false)
	at = at.Add(time.Hour)
	for id := 3; id < ceiling+3; id++ {
		Remember(id, true)
	}
	if active, ok := Last(1); !ok || active {
		t.Fatalf("the disabled mark was retired: active=%v ok=%v", active, ok)
	}
	// 没填满之前它还在；表满那一次写入把静默的「启用」清掉了。
	mu.Lock()
	_, kept := seen[2]
	mu.Unlock()
	if kept {
		t.Fatal("the quiet active mark survived a full table")
	}
}
