package apis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-admin-team/go-admin-core/v2/sdk/api"
	sdkservice "github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service"
)

// answer is what one fail() wrote: the envelope's code and message, and the
// stable-code header.
type answer struct {
	code    int32
	msg     string
	errCode string
}

func answered(t *testing.T, write func(e *api.Api)) answer {
	t.Helper()
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/", nil) // the envelope stamps the request's trace id
	e := &api.Api{}
	e.Context = ctx
	write(e)
	var body struct {
		Code int32  `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode the answer %q: %v", rec.Body.String(), err)
	}
	return answer{code: body.Code, msg: body.Msg, errCode: rec.Header().Get("X-Nasub-Error-Code")}
}

// failDBRun 让每次开库都拿一份全新的共享内存库（-count=N 重跑不撞旧行）。
var failDBRun atomic.Int64

// broadcastService wires the broadcast service to a fresh in-memory library.
// It is how a real ValidationError is had for real — the kind cannot be built
// outside the service package: removing a missing broadcast is the service's
// own rule rejection.
func broadcastService(t *testing.T) *service.Broadcasts {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), failDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Broadcast{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return &service.Broadcasts{Service: sdkservice.Service{Orm: db}}
}

// 两个出口（带自己的措辞的 clientErr、用通用措辞的 nasubBizErr）合成一个
// fail：错误按种类归类，同一种失败不再因为落在哪个 handler 而答得不一样。
func TestFailSortsAServiceFailureByItsKind(t *testing.T) {
	s := broadcastService(t)
	validation := s.Remove(context.Background(), 999) // 播报不存在或已删除
	if !errors.As(validation, &service.ValidationError{}) {
		t.Fatalf("removing a missing broadcast = %v; want the service's ValidationError", validation)
	}

	cases := []struct {
		name string
		err  error
		want answer
	}{
		{"the caller's own mistake", validation, answer{http.StatusBadRequest, "播报不存在或已删除", "broadcast.not_found"}},
		{"a wrapped rule rejection", fmt.Errorf("update: %w", validation), answer{http.StatusBadRequest, "播报不存在或已删除", "broadcast.not_found"}},
		{"an internal error quotes nothing", errors.New("sql: connection is closed"), answer{http.StatusInternalServerError, genericFail, ""}},
	}
	for _, tc := range cases {
		if got := answered(t, func(e *api.Api) { nasubBizErr(e, tc.err) }); got != tc.want {
			t.Errorf("%s: nasubBizErr = %+v, want %+v", tc.name, got, tc.want)
		}
		want := tc.want
		if want.msg == genericFail {
			want.msg = "获取播报列表失败" // clientErr's own wording stands in for the fallback
		}
		if got := answered(t, func(e *api.Api) { clientErr(e, tc.err, "获取播报列表失败") }); got != want {
			t.Errorf("%s: clientErr = %+v, want %+v", tc.name, got, want)
		}
	}
}
