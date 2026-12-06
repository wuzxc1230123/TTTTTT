package channels

import "testing"

// 分组限定匹配：一次提交只命中所选渠道分组的模板——跨组的模板即使模型
// 有交集也不命中（分组是运营定的口径边界：结算折扣/模型范围按组计）。
// 模板可绑多个分组：集合含目标分组即命中，同一模板参与其每个绑定分组的
// 匹配。
func TestTemplatesOfGroup(t *testing.T) {
	tpls := []Template{
		{ID: 1, ChannelType: 1, GroupIDs: []int{11}, Models: "gpt-4o,gpt-4o-mini"},
		{ID: 2, ChannelType: 1, GroupIDs: []int{11}, Models: "gpt-4o,o3"},
		{ID: 3, ChannelType: 1, GroupIDs: []int{12}, Models: "gpt-4o"},
		{ID: 4, ChannelType: 1, GroupIDs: nil, Models: "gpt-4o"},           // 未绑定的存量模板
		{ID: 5, ChannelType: 1, GroupIDs: []int{11, 12}, Models: "gpt-4o"}, // 多绑定：11、12 都命中
	}
	got := templatesOfGroup(tpls, 11)
	if len(got) != 3 || got[0].ID != 1 || got[1].ID != 2 || got[2].ID != 5 {
		t.Fatalf("应保留绑定分组 11 的模板 [1 2 5], 得 %+v", got)
	}
	// 入参不得被就地修改（克隆后过滤）
	if len(tpls) != 5 {
		t.Fatalf("原切片不应被改动, 得 %d 条", len(tpls))
	}
	if got := templatesOfGroup(tpls, 99); len(got) != 0 {
		t.Fatalf("不存在的分组应过滤为空, 得 %+v", got)
	}
	if got := templatesOfGroup(tpls, 12); len(got) != 2 || got[0].ID != 3 || got[1].ID != 5 {
		t.Fatalf("分组 12 应命中模板 [3 5], 得 %+v", got)
	}
}

// GroupIdList 解析绑定列（逗号分隔 id）：坏值按缺席处理，空串为空集合。
func TestGroupIdList(t *testing.T) {
	cases := []struct {
		raw  string
		want []int
	}{
		{"", nil},
		{"11", []int{11}},
		{"11,12", []int{11, 12}},
		{" 11 , 12 ", []int{11, 12}},
		{"x,12", []int{12}},
		{"0,12", []int{12}},
	}
	for _, c := range cases {
		got := GroupIdList(c.raw)
		if len(got) != len(c.want) {
			t.Fatalf("GroupIdList(%q) = %v, 期望 %v", c.raw, got, c.want)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Fatalf("GroupIdList(%q) = %v, 期望 %v", c.raw, got, c.want)
			}
		}
	}
}
