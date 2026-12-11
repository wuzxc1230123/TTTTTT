// probe.go 是探针框架的平台无关半边：报告结构、裁决与骨架行定义。探针的
// 执行半边（逐行闭包）由各平台包实现——SiteAPI 接口约定每个平台必须提供
// StreamProbe（保证「对接可运行」是探针的定位，也是硬需求）。
package platform

import "fmt"

// ProbeResult is one interface's answer row. Key 是稳定接口键（前端映射成
// 文案）；Group 是所属降级组；Detail 是给管理员看的摘要——成功时是计数/
// 版本这类事实，失败时是固定文案（不引用站点响应原文，密钥等敏感内容经
// 打码）。Warn 标记「缺席可降级」或「备胎接管」的行；Skipped 标记认证失
// 败后未执行或无可探对象的行；Pending 标记异步探测骨架里还没轮到的行。
type ProbeResult struct {
	Key     string `json:"key"`
	Group   string `json:"group"`
	OK      bool   `json:"ok"`
	Warn    bool   `json:"warn"`
	Skipped bool   `json:"skipped"`
	Pending bool   `json:"pending"`
	Detail  string `json:"detail"`
	Ms      int64  `json:"ms"`
}

// ProbeGroup is one capability group's verdict. Verdict: pass 全绿 /
// degrade 主挂备胎接住（或互补成员缺席）/ fail 全组不可用（报错）/
// skip 认证未过未执行。
type ProbeGroup struct {
	Key     string `json:"key"`
	Verdict string `json:"verdict"`
	Detail  string `json:"detail"`
}

// ProbeReport is the whole probe's answer: per-interface rows plus the
// per-group verdicts the UI summarizes.
type ProbeReport struct {
	Rows   []ProbeResult `json:"rows"`
	Groups []ProbeGroup  `json:"groups"`
}

// ProbeRowSpec is one row of a platform's probe plan: the stable group/key
// pair in execution (and skeleton) order.
type ProbeRowSpec struct {
	Group string
	Key   string
}

// ProbeGroupKeys 是探针能力组的稳定键（前端按它取 i18n 文案；平台在描述
// 符 Capabilities 里声明自己定义了哪些组）。
const (
	ProbeGroupStatus    = "status"
	ProbeGroupAuth      = "auth"
	ProbeGroupLogRead   = "logRead"
	ProbeGroupCatalog   = "catalog"
	ProbeGroupStateRead = "stateRead"
	ProbeGroupBoard     = "board"
	ProbeGroupPushWrite = "pushWrite"
)

// Verdicts 逐组裁决（只看已执行的行——skipped 是「没测到」，不算失败也
// 不算通过）：pass 全绿 / degrade 至少一条路通但有降级或失败 / fail 已执
// 行的行全挂（报错）/ skip 整组未执行。groupKeys 传入本平台声明的组键
// （顺序即展示顺序），rows 里组外的行忽略。
func Verdicts(groupKeys []string, rows []ProbeResult) []ProbeGroup {
	out := make([]ProbeGroup, 0, len(groupKeys))
	for _, gk := range groupKeys {
		ok, warn, fail := 0, 0, 0
		failKeys := make([]string, 0, 2)
		executed := 0
		for _, r := range rows {
			if r.Group != gk || r.Skipped {
				continue
			}
			executed++
			switch {
			case !r.OK:
				fail++
				failKeys = append(failKeys, r.Key)
			case r.Warn:
				warn++
			default:
				ok++
			}
		}
		switch {
		case executed == 0:
			out = append(out, ProbeGroup{Key: gk, Verdict: "skip"})
		case fail == executed:
			out = append(out, ProbeGroup{Key: gk, Verdict: "fail",
				Detail: "组内接口全部不可用：" + joinKeys(failKeys)})
		case fail > 0 || warn > 0:
			out = append(out, ProbeGroup{Key: gk, Verdict: "degrade",
				Detail: fmt.Sprintf("%d 通过，%d 降级，%d 失败", ok, warn, fail)})
		default:
			out = append(out, ProbeGroup{Key: gk, Verdict: "pass",
				Detail: fmt.Sprintf("%d 个接口全通", ok)})
		}
	}
	return out
}

func joinKeys(keys []string) string {
	out := ""
	for i, k := range keys {
		if i > 0 {
			out += "、"
		}
		out += k
	}
	return out
}
