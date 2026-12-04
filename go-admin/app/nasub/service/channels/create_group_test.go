package channels

import "testing"

// 分组限定匹配：一次提交只命中所选渠道分组的模板——跨组的模板即使模型
// 有交集也不命中（分组是运营定的口径边界：结算折扣/模型范围按组计）。
func TestTemplatesOfGroup(t *testing.T) {
	tpls := []Template{
		{ID: 1, ChannelType: 1, GroupID: 11, Models: "gpt-4o,gpt-4o-mini"},
		{ID: 2, ChannelType: 1, GroupID: 11, Models: "gpt-4o,o3"},
		{ID: 3, ChannelType: 1, GroupID: 12, Models: "gpt-4o"},
		{ID: 4, ChannelType: 1, GroupID: 0, Models: "gpt-4o"}, // 未绑定的存量模板
	}
	got := templatesOfGroup(tpls, 11)
	if len(got) != 2 || got[0].ID != 1 || got[1].ID != 2 {
		t.Fatalf("应只保留分组 11 的模板 [1 2], 得 %+v", got)
	}
	// 入参不得被就地修改（克隆后过滤）
	if len(tpls) != 4 {
		t.Fatalf("原切片不应被改动, 得 %d 条", len(tpls))
	}
	if got := templatesOfGroup(tpls, 99); len(got) != 0 {
		t.Fatalf("不存在的分组应过滤为空, 得 %+v", got)
	}
}
