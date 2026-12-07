package apis

import (
	"errors"

	"github.com/go-admin-team/go-admin-core/v2/sdk/api"

	"go-admin/app/nasub/service"
)

// nasubBizErr sorts a nasub service failure by kind: the caller's own mistake
// (form/business rule) answers 400 with the rule's text, the bound pool's
// side answers 502 with a retry hint, everything else keeps the opaque 500
// that quotes nothing. 文案能反查出稳定错误码时随响应头下发（
// X-Nasub-Error-Code），前端按 code 做英文映射——文案改动只影响中文显示，
// 不再破坏翻译映射。
func nasubBizErr(e *api.Api, err error) {
	var ve service.ValidationError
	if errors.As(err, &ve) {
		setErrCodeHeader(e, ve.Error())
		e.Error(400, err, ve.Error())
		return
	}
	var ue service.UpstreamError
	if errors.As(err, &ue) {
		setErrCodeHeader(e, ue.Error())
		e.Error(502, err, ue.Error())
		return
	}
	setErrCodeHeader(e, "操作失败，请稍后再试")
	e.Error(500, err, "操作失败，请稍后再试")
}

// setErrCodeHeader 把文案反查出的稳定错误码放进响应头（未收录不设置）。
func setErrCodeHeader(e *api.Api, msg string) {
	if e.Context == nil {
		return
	}
	if code := service.ErrorCodeOf(msg); code != "" {
		e.Context.Header("X-Nasub-Error-Code", code)
	}
}
