package channels

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"gorm.io/gorm"

	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/newapi"
)

// 渠道编辑（Service.SetKey）的分段：校验 → 拆密钥 → 附加配置 → 出口/RPM →
// 模型范围 → 推全部在投站点 → 落库。每个阶段一个函数，SetKey 的函数体只剩
// 它们的先后顺序与收尾。

// keyChange is the key of one edit as the pools take it: the pure key ("" =
// the edit does not change it) and, for the two key shapes that carry an
// address, what else the key line came with.
type keyChange struct {
	key string
	// base/ver：Azure 三段式密钥（资源段|密钥|API版本）带出的上游地址与
	// API 版本；awsMode/awsBase：AWS Claude 代理形态「密钥,BaseURL」的标记
	// 与白名单地址。四者全空 = 普通形态的换密钥。
	base, ver        string
	awsMode, awsBase string
}

// takeKeyApart takes the submitted key apart by the channel type's shape:
// Azure's resource|key|version and the AWS Claude proxy's key,BaseURL (the
// three official addresses only — an AWS key without a comma is Bedrock's and
// stays whole). A malformed line is a 400.
func takeKeyApart(ctx context.Context, channelType int, key string) (keyChange, error) {
	kc := keyChange{key: key}
	switch {
	case channelType == typeAzure && key != "":
		granted := UpstreamGrantSet(ctx, runtime.Orm())
		pure, base, ver, err := parseAzureKey(key, granted)
		if err != nil {
			return kc, err
		}
		kc.key, kc.base, kc.ver = pure, base, ver
	case channelType == typeAWS && key != "" && strings.Contains(key, ","):
		granted := UpstreamGrantSet(ctx, runtime.Orm())
		pure, base, err := parseAwsClaudeProxyKey(key, granted)
		if err != nil {
			return kc, err
		}
		kc.key, kc.awsMode, kc.awsBase = pure, "claude_proxy", base
	}
	return kc, nil
}

// applyExtraEdit answers the extra config the edit pushes to the pools and
// moves sp to what the channel records. Nothing submitted keeps the spec's
// current value (a replayed patch is harmless). A submitted patch is laid
// over the current value by the submission's governance rules — the same
// ruler as 上号: the relay exit goes through RelayPolicy's own fields, and a
// supplier keeps every baseline field the template froze. A new key that
// carries an address has the last word on it, in the patch and after it.
func applyExtraEdit(sp *Spec, kc keyChange, raw json.RawMessage, supplier bool) (newapi.Extra, error) {
	extra := sp.Extra
	if len(raw) > 0 {
		parsed, err := newapi.ParseExtra(raw)
		if err != nil {
			return extra, errf(http.StatusBadRequest, "%s", err)
		}
		// 与上号同一治理口径：代理/RPM 走编辑表单的专用字段（RelayPolicy），
		// 不接受客户端直接写 setting。
		if parsed.Setting != "" {
			return extra, errf(http.StatusBadRequest, "出口代理与 RPM 保护请用编辑表单的专用字段（proxy / rpm），不接受 extra.setting")
		}
		// Azure 的地址对供应商端是隐藏的（EditExtra 不回传），留空提交时
		// 回填 spec 里的现值——「留空 = 不动」；管理员清空则按必填报错。
		if sp.Type == typeAzure && strings.TrimSpace(parsed.BaseURL) == "" {
			parsed.BaseURL = sp.BaseURL
		}
		// 动态字段（other/settings/组织/地址）以提交为准（可清空）；
		// 基线字段（映射/覆盖/标签）——管理员按请求键替换，供应商一律保留
		// spec 冻结值（模板基线不能被供应商改掉或抹掉）。
		merged := overlayEditExtra(sp.Extra, parsed)
		if !supplier {
			merged = mergeEditExtra(sp.Extra, parsed, editExtraKeys(raw))
		}
		// Azure：表单已不渲染地址与版本（都随三段式密钥走）。无新密钥的
		// extra 编辑按「留空 = 不动」回填渠道现值——提交里的空值是字段
		// 不存在的形状，不是要清掉；有新密钥则下面整体以密钥为准。
		if sp.Type == typeAzure && kc.base == "" {
			if strings.TrimSpace(merged.BaseURL) == "" {
				merged.BaseURL = sp.BaseURL
			}
			if strings.TrimSpace(merged.Other) == "" {
				merged.Other = sp.Extra.Other
			}
		}
		if kc.base != "" {
			merged.BaseURL, merged.Other = kc.base, kc.ver
		}
		if kc.awsBase != "" {
			merged.BaseURL = kc.awsBase
		}
		out, err := extraRules(sp.Type, merged, sp.BaseURL, kc.awsMode)
		if err != nil {
			return extra, err
		}
		extra = out.extra
		sp.BaseURL, sp.Extra = out.baseURL, extra
	}
	// 有新密钥：地址与版本无条件随密钥换装（覆盖上面从 spec/表单合出来的值）。
	// AWS claude_proxy 换密钥：Base URL 随密钥行换装；bedrock 换密钥保持
	// 渠道级地址（sp.BaseURL 权威），只同步 extra 镜像。
	if kc.base != "" {
		sp.BaseURL, sp.Extra.BaseURL, sp.Extra.Other = kc.base, kc.base, kc.ver
		extra = sp.Extra
	}
	if kc.awsBase != "" {
		sp.BaseURL, sp.Extra.BaseURL = kc.awsBase, kc.awsBase
		extra = sp.Extra
	}
	return extra, nil
}

// applyRelayEdit patches the channel's relay exit — proxy, RPM limit, RPM
// ramp — from the edit's dedicated fields. Patch semantics like the extra: a
// nil field stays, an explicit empty clears. It answers the proxy the channel
// had before and has after the edit (both "" when the edit leaves the relay
// alone — that pair is what the pool-proxy assignment count follows), and
// re-syncs extra to the spec's new setting: the fan-out pushes extra, and
// without the sync an RPM/proxy change would land in the local spec but never
// reach the pools (reconcile does not catch up either — config_dirty is only
// set when a push fails).
func applyRelayEdit(sp *Spec, extra *newapi.Extra, pol RelayPolicy) (proxyWas, proxyNow string, err error) {
	if !pol.present() {
		return "", "", nil
	}
	cur := parseSettingPublic(sp.Extra.Setting)
	proxyWas = cur.Proxy
	if pol.Proxy != nil {
		// 掩码回显的往返：供应商拿到的是去掉凭据的池代理（maskPoolProxy），
		// 编辑表单原样提交回来 = 没改——照单全收会把凭据抹掉、把渠道的
		// 出口改坏。清空（空串）与换成别的地址都照常生效。
		submitted := strings.TrimSpace(*pol.Proxy)
		if cur.Proxy == "" || submitted != maskProxy(cur.Proxy) {
			cur.Proxy = submitted
		}
	}
	if pol.RpmLimit != nil {
		cur.RpmLimit = *pol.RpmLimit
	}
	if pol.RpmRampMinutes != nil {
		cur.RpmRampMinutes = *pol.RpmRampMinutes
	}
	if cur.Proxy != "" {
		if err := validRelayProxy(cur.Proxy); err != nil {
			return proxyWas, "", err
		}
	}
	if cur.RpmLimit < 0 {
		return proxyWas, "", errf(http.StatusBadRequest, "RPM 上限不能为负数")
	}
	if cur.RpmRampMinutes < 0 || cur.RpmRampMinutes > 60 {
		return proxyWas, "", errf(http.StatusBadRequest, "RPM 爬坡时间须在 0–60 分钟")
	}
	if cur.RpmRampMinutes > 0 && cur.RpmLimit <= 0 {
		return proxyWas, "", errf(http.StatusBadRequest, "配置了爬坡时间就必须启用 RPM 上限")
	}
	sp.Extra.Setting = composeSetting(cur.Proxy, cur.RpmLimit, cur.RpmRampMinutes)
	*extra = sp.Extra
	return proxyWas, cur.Proxy, nil
}

// editModels answers the model range the edit asks for, by the submission's
// ruler (pickModels: at least one, none outside the template's list, in the
// template's order). A channel whose template is gone or model-less cannot
// have its range adjusted — refused, not guessed around.
func editModels(ctx context.Context, orm *gorm.DB, templateID *int64, requested string) (string, error) {
	tpls, err := ListTemplates(ctx, orm, false)
	if err != nil {
		return "", err
	}
	var tplModels string
	for _, tp := range tpls {
		if templateID != nil && tp.ID == *templateID {
			tplModels = tp.Models
			break
		}
	}
	if strings.TrimSpace(tplModels) == "" {
		return "", errf(http.StatusBadRequest, "渠道模板已删除或未配置模型，无法调整模型范围")
	}
	return pickModels(tplModels, requested)
}
