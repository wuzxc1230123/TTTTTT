package channels

import (
	"errors"
	"net/http"
	"testing"

	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
)

// translateRemotePolicy 必须接得住 fanOut 的真实出错形态：applyStatus/SetKey
// 已先用 UpstreamErr 把 *Rejected 转成了普通 502（errors.As 落空），此时只能
// 按错误文本命中远端策略拒绝——此前只查 *Rejected，三个调用点全是死代码，
// 英文原文直接漏给操作员（真机 3.0.33.163 实测）。
func TestTranslateRemotePolicyHitsWrappedRejection(t *testing.T) {
	rej := &newapi.Rejected{Method: "POST", Path: "/api/channel/44/status",
		Message: "Suppliers cannot delete or manually disable channels. To withdraw or disable a channel, contact the platform administrator."}
	for name, err := range map[string]error{
		"raw Rejected":          rej,
		"UpstreamErr wrapped":   UpstreamErr(rej),
		"masked key variant":    UpstreamErr(&newapi.Rejected{Message: "channel cannot be manually disabled by this role"}),
	} {
		got := translateRemotePolicy(err)
		var ce *connection.Error
		if !errors.As(got, &ce) || ce.Status != http.StatusForbidden {
			t.Fatalf("%s: got %#v, want 403 connection.Error", name, got)
		}
		if ce.Msg != "远端平台不允许自助禁用/删除该渠道（供应商账号权限限制），请联系平台管理员处理" {
			t.Fatalf("%s: msg = %q, want 中文提示", name, ce.Msg)
		}
	}
}

func TestTranslateRemotePolicyPassesThroughOthers(t *testing.T) {
	// 其余远端拒绝原文透传（有诊断价值）；普通错误原样返回。
	others := []error{
		UpstreamErr(&newapi.Rejected{Message: "该渠道分类尚未配置接收平台，请联系管理员。"}),
		UpstreamErr(errors.New("connection refused")),
		errf(http.StatusBadRequest, "status 只能为 1 或 2"),
		nil,
	}
	for i, err := range others {
		if got := translateRemotePolicy(err); !sameErr(got, err) {
			t.Fatalf("case %d: got %v, want 原样透传 %v", i, got, err)
		}
	}
}

func sameErr(a, b error) bool {
	if (a == nil) != (b == nil) {
		return false
	}
	if a == nil {
		return true
	}
	var ca, cb *connection.Error
	aok := errors.As(a, &ca)
	bok := errors.As(b, &cb)
	if aok && bok {
		return ca.Status == cb.Status && ca.Msg == cb.Msg
	}
	return a.Error() == b.Error()
}
