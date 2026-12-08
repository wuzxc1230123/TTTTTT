package apis

import (
	"errors"
	"net/http"

	"github.com/go-admin-team/go-admin-core/v2/sdk/api"

	"go-admin/app/nasub/service"
	"go-admin/app/nasub/service/connection"
)

// genericFail is the 500 text of a handler that has no wording of its own.
const genericFail = "操作失败，请稍后再试"

// conflictFail is what a save that lost a race says: the row changed
// meanwhile, or another took its name or address.
const conflictFail = "名称或地址已被使用"

// fail answers a nasub service failure the one way the module has — by the
// error's kind, in this order:
//   - *connection.Error: the service already decided; its code and text go
//     out as they are (the caller's own mistake, a refusal, a pool that is
//     down);
//   - connection.ErrConflict: 409 (conflictFail);
//   - service.UpstreamError: 502 with the text (the bound pool's side
//     failed);
//   - service.ValidationError: 400 with the rule's text;
//   - anything else: an internal error that quotes nothing — 500 with the
//     handler's fallback text, genericFail when the handler has none.
//
// Whose failure it is outranks whose mistake: the template rules wrap
// everything they reject in a ValidationError, the bound site not answering
// included, so a 400 was blamed on the operator's form where a retry was the
// answer — UpstreamError is read first, through the wrapping.
//
// 文案能反查出稳定错误码时随响应头下发（X-Nasub-Error-Code），前端按 code 做
// 英文映射——文案改动只影响中文显示，不再破坏翻译映射。Three writers used
// to sort these kinds each in its own way — a kind one did not know fell
// through to its 500 — so one failure answered differently depending on
// which handler caught it.
func fail(e *api.Api, err error, fallback string) {
	if fallback == "" {
		fallback = genericFail
	}
	var ce *connection.Error
	if errors.As(err, &ce) {
		setErrCodeHeader(e, ce.Msg)
		e.Error(ce.Status, err, ce.Msg)
		return
	}
	if errors.Is(err, connection.ErrConflict) {
		setErrCodeHeader(e, conflictFail)
		e.Error(http.StatusConflict, err, conflictFail)
		return
	}
	var ue service.UpstreamError
	if errors.As(err, &ue) {
		setErrCodeHeader(e, ue.Error())
		e.Error(http.StatusBadGateway, err, ue.Error())
		return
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
// what the service did not explain (the channel family: channels, request
// logs, anomalies, pools).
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
