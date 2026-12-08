package channels

import "testing"

// TestAWSClaudeProxyBaseOK 锁定 AWS Claude 代理 Base URL 白名单的收口：
// 正常官方地址放行，走私语法与假后缀全部拒绝。旧实现对原始字符串做前后
// 缀匹配、无 url.Parse——`bedrock-runtime.attacker.com#.amazonaws.com`
// 能过校验而站点实际解析的 host 是 attacker.com（fragment 被丢弃），
// `?` 变体可打回环地址：供应商借上号/换密钥把上游指向内网，再借测试接口
// 回显报错文本，形成内网端口探针 oracle。本用例保证这些语料不再通过。
func TestAWSClaudeProxyBaseOK(t *testing.T) {
	allow := []string{
		"https://bedrock-runtime.us-east-1.amazonaws.com",
		"bedrock-runtime.us-east-1.amazonaws.com",
		"bedrock-runtime.us-east-1.amazonaws.com/",
		"https://bedrock-mantle.eu-central-1.api.aws",
		"https://aws-external-anthropic.ap-northeast-1.api.aws",
		"https://bedrock-runtime.cn-north-1.amazonaws.com",
		"https://Bedrock-Runtime.US-East-1.AmazonAWS.com",
	}
	for _, base := range allow {
		if !awsClaudeProxyBaseOK(base, nil) {
			t.Errorf("awsClaudeProxyBaseOK(%q) = false, want true", base)
		}
	}
	bypass := []string{
		// fragment 藏后缀：站点实际解析 attacker.com
		"https://bedrock-runtime.attacker.com#.amazonaws.com",
		// query 藏后缀：命中站点本机
		"https://bedrock-runtime.127.0.0.1/?.amazonaws.com",
		// userinfo 变形
		"https://bedrock-runtime.us-east-1.amazonaws.com@evil.com",
		"https://evil.com\\@bedrock-runtime.us-east-1.amazonaws.com",
		// 显式端口
		"https://bedrock-runtime.us-east-1.amazonaws.com:8443",
		// 非根路径
		"https://bedrock-runtime.us-east-1.amazonaws.com/openai",
		// 前缀不在开头 / 真后缀假域
		"https://evilbedrock-runtime.us-east-1.amazonaws.com",
		"https://bedrock-runtime.us-east-1.amazonaws.com.evil.com",
		"bedrock-runtime.attacker.com/x#.amazonaws.com",
		// 内网/云 metadata
		"http://169.254.169.254",
		"http://127.0.0.1:6379",
	}
	for _, base := range bypass {
		if awsClaudeProxyBaseOK(base, nil) {
			t.Errorf("awsClaudeProxyBaseOK(%q) = true, want false", base)
		}
	}
}

// TestAzureEndpoint 锁定 Azure 资源段的收口：官方域放行、内网/走私语法/
// 假后缀全部拒绝。旧实现资源段含 :// 时只校验 scheme——
// `http://127.0.0.1:6379`、`http://169.254.169.254`（云 metadata）原样放
// 行作渠道 base_url，ForbiddenProxyHost 只挂在代理入口，地址入口全裸。
func TestAzureEndpoint(t *testing.T) {
	allow := map[string]string{
		"https://docs-xxx.openai.azure.com":            "https://docs-xxx.openai.azure.com",
		"docs-xxx.openai.azure.com":                    "https://docs-xxx.openai.azure.com",
		"https://myres.services.ai.azure.com/":         "https://myres.services.ai.azure.com",
		"https://myres.cognitiveservices.azure.com":    "https://myres.cognitiveservices.azure.com",
		"https://res.openai.azure.us":                  "https://res.openai.azure.us",
		"https://eastus.api.cognitive.microsoft.com":   "https://eastus.api.cognitive.microsoft.com",
		"eastus":                                       "https://eastus.api.cognitive.microsoft.com",
		"myresource":                                   "https://myresource.openai.azure.com",
	}
	for in, want := range allow {
		got, err := azureEndpoint(in, nil)
		if err != nil {
			t.Errorf("azureEndpoint(%q) error = %v, want %q", in, err, want)
		} else if got != want {
			t.Errorf("azureEndpoint(%q) = %q, want %q", in, got, want)
		}
	}
	bypass := []string{
		"http://127.0.0.1:6379",
		"http://169.254.169.254",
		"https://evil.azure.com.attacker.com",
		"https://attacker.com#.openai.azure.com",
		"https://myres.openai.azure.com?x=1",
		"https://u@myres.openai.azure.com",
		"https://myres.openai.azure.com:8443",
		"ftp://myres.openai.azure.com",
		"https://myres.openai.azure.com\\@evil.com",
	}
	for _, seg := range bypass {
		got, err := azureEndpoint(seg, nil)
		if err == nil {
			t.Errorf("azureEndpoint(%q) = %q, want error", seg, got)
		}
	}
}
