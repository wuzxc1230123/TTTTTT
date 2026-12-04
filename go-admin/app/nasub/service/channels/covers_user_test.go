package channels

import "testing"

// coversUser 把 List 的 user_id 收窄限制在调用方既有可见集内：管理员任意，
// 供应商限本人，总代限名下家族；越界拒绝——可见范围永远由 Caller 划定，
// 过滤参数只能收窄不能放宽。
func TestCallerCoversUser(t *testing.T) {
	family := []int64{20, 21} // 总代 10 的家族（不含自己）
	cases := []struct {
		name   string
		caller Caller
		id     int64
		want   bool
	}{
		{"admin any", Caller{UserID: 1}, 999, true},
		{"supplier self", Caller{UserID: 5, Supplier: true}, 5, true},
		{"supplier other", Caller{UserID: 5, Supplier: true}, 6, false},
		{"master self", Caller{UserID: 10, Supplier: true, FamilyUserIDs: family}, 10, true},
		{"master family", Caller{UserID: 10, Supplier: true, FamilyUserIDs: family}, 21, true},
		{"master outsider", Caller{UserID: 10, Supplier: true, FamilyUserIDs: family}, 999, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.caller.coversUser(tc.id); got != tc.want {
				t.Fatalf("coversUser(%d) = %v, want %v", tc.id, got, tc.want)
			}
		})
	}
}
