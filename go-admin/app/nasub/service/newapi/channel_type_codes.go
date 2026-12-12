// channel_type_codes.go 是 nasub 渠道分类 → newapi 数字渠道类型号的映射：
// new-api 的类型号是上游源码里的固定枚举（不是部署配置），所以映射以代
// 码表收敛在 newapi adapter 内，不再落库——渠道分类目录（nasub_channel_
// types）保持平台中立，其他平台 adapter 各自带自己的类型体系。
//
// 管理员新登记的渠道分类要推 newapi 时在这里补一行（与前端上传模板
// VALUE_TEMPLATES/CATEGORY_META 的按 value 收录模式一致）；未收录的分类
// 建渠道返回确认拒绝（*Rejected），推送行落可读终态原因，不重试。
package newapi

import (
	"fmt"
	"net/http"
)

// typeCodeByValue 渠道分类 value → new-api 渠道类型号（值与 new-api 主线
// 渠道类型一致，即迁移 1831000000000 种子的口径）。OpenRouter 两个变体与
// 主入口同码（20，OpenAI 协议直通上游，模型名单用厂商前缀 slug，见 1892
// 播种注释）。awsb_proxy（Claude 代理 api.aws）暂不收录——现网未配码，
// new-api 侧形态待定。
var typeCodeByValue = map[string]int{
	"anthropic":         14,
	"openai":            1,
	"ai_studio":         24,
	"awsb":              33,
	"azure":             3,
	"azure_claude":      3,
	"vertexai":          41,
	"vertexai_claude":   41,
	"openrouter":        20,
	"openrouter_claude": 20,
	"openrouter_gemini": 20,
}

// resolveTypeCode 把中立的渠道分类 value 翻译成 newapi 渠道类型号；空
// value 与未收录 value 同样以确认拒绝收场（推送侧不重试、不按名找回）。
func resolveTypeCode(channelType string) (int, error) {
	rejectf := func(format string, a ...any) error {
		return &Rejected{Method: http.MethodPost, Path: "/api/channel/", Message: fmt.Sprintf(format, a...)}
	}
	if channelType == "" {
		return 0, rejectf("渠道分类缺失，无法建渠道")
	}
	code, ok := typeCodeByValue[channelType]
	if !ok {
		return 0, rejectf("newapi 平台不支持渠道分类 %s：请在其类型映射表补码", channelType)
	}
	return code, nil
}
