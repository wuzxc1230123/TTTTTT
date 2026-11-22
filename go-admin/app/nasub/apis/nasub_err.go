package apis

import (
	"errors"

	"github.com/go-admin-team/go-admin-core/v2/sdk/api"

	"go-admin/app/nasub/service"
)

// nasubBizErr sorts a nasub service failure by kind: the caller's own mistake
// (form/business rule) answers 400 with the rule's text, the bound pool's
// side answers 502 with a retry hint, everything else keeps the opaque 500
// that quotes nothing.
func nasubBizErr(e *api.Api, err error) {
	var ve service.ValidationError
	if errors.As(err, &ve) {
		e.Error(400, err, ve.Error())
		return
	}
	var ue service.UpstreamError
	if errors.As(err, &ue) {
		e.Error(502, err, ue.Error())
		return
	}
	e.Error(500, err, "操作失败，请稍后再试")
}
