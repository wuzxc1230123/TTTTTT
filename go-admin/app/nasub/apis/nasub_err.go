package apis

import (
	"errors"
	"net/http"

	"github.com/go-admin-team/go-admin-core/v2/sdk/api"

	"go-admin/app/nasub/service"
)

// genericFail is the 500 text of a handler that has no wording of its own.
const genericFail = "操作失败，请稍后再试"

// fail answers a nasub service failure the one way the module has — by the
// error's kind, in this order:
//   - service.ValidationError: 400 with the rule's text;
//   - anything else: an internal error that quotes nothing — 500 with the
//     handler's fallback text, genericFail when the handler has none.
//
// 文案能反查出稳定错误码时随响应头下发（X-Nasub-Error-Code），前端按 code 做
// 英文映射——文案改动只影响中文显示，不再破坏翻译映射。
func fail(e *api.Api, err error, fallback string) {
	if fallback == "" {
		fallback = genericFail
	}
	var ve service.ValidationError
	if errors.As(err, &ve) {
		setErrCodeHeader(e, ve.Error())
		e.Error(http.StatusBadRequest, err, ve.Error())
		return
	}
	setErrCodeHeader(e, fallback)
	e.Error(http.StatusInternalServerError, err, fallback)
}

// clientErr answers a handler's failure with the handler's own wording for
// what the service did not explain.
func clientErr(e *api.Api, err error, fallback string) {
	fail(e, err, fallback)
}

// nasubBizErr answers a handler's failure the same way, with the generic
// wording for what the service did not explain (the service family).
func nasubBizErr(e *api.Api, err error) {
	fail(e, err, "")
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
