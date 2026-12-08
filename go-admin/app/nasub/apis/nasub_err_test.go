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
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/dto"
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

var failDBRun atomic.Int64

// templateService wires a template service to a fresh library holding one
// group and a pool row that is not live in the runtime (a unit test loads no
// pool set). It is how the two failures the service layer marks by kind are
// had for real — they cannot be built outside the service package: reading a
// missing template is a ValidationError, saving a template for a pool whose
// site cannot be asked is an UpstreamError.
func templateService(t *testing.T) (*service.Templates, int) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), failDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	for _, m := range []any{&models.Template{}, &models.ChannelGroup{}, &models.Pool{}, &models.TypeModels{}} {
		if err := db.AutoMigrate(m); err != nil {
			t.Fatalf("migrate %T: %v", m, err)
		}
	}
	group := models.ChannelGroup{Name: "A", ChannelType: 1, Models: "gpt-4o", Enabled: true}
	if err := db.Create(&group).Error; err != nil {
		t.Fatalf("seed group: %v", err)
	}
	if err := db.Create(&models.Pool{Id: 7, Name: "p7", BaseUrl: "https://p7.example", AcceptNew: true}).Error; err != nil {
		t.Fatalf("seed pool: %v", err)
	}
	return &service.Templates{Service: sdkservice.Service{Orm: db}}, group.Id
}

// 三个出口（渠道族 clientErr、服务族 nasubBizErr、站点自己的那份）合成一个
// fail：错误按种类归类，同一种失败不再因为落在哪个 handler 而答得不一样。
// 站点那一族从前不写 X-Nasub-Error-Code——现在与其它出口同一条防线。
func TestFailSortsAServiceFailureByItsKind(t *testing.T) {
	s, groupID := templateService(t)
	validation := s.Get(999, &dto.TemplateView{})
	if validation == nil {
		t.Fatal("reading a missing template must fail")
	}
	_, upstream := s.Insert(context.Background(), dto.TemplateControl{Name: "t", GroupIds: []int{groupID},
		PoolId: 7, Models: "gpt-4o", GroupName: "g"}, 1, "tester")
	if !errors.As(upstream, &service.UpstreamError{}) {
		t.Fatalf("a template for a pool that is not live = %v; want the service's UpstreamError", upstream)
	}

	named := &connection.Error{Status: http.StatusNotFound, Msg: "站点不存在"}
	conflict := fmt.Errorf("save: %w", connection.ErrConflict)
	internal := errors.New("sql: connection is closed")

	cases := []struct {
		name string
		err  error
		want answer // through clientErr, with the handler's wording
	}{
		{"the service decided: its code and text go out", named, answer{http.StatusNotFound, "站点不存在", "pool.not_found"}},
		{"wrapped, the kind still reads", fmt.Errorf("update: %w", named), answer{http.StatusNotFound, "站点不存在", "pool.not_found"}},
		{"the caller's own mistake", validation, answer{http.StatusBadRequest, "模板不存在", "template.not_found"}},
		{"the bound pool's side", upstream, answer{http.StatusBadGateway, "站点连接不可用，无法校验分组，请稍后重试", ""}},
		{"a save that lost a race", conflict, answer{http.StatusConflict, "名称或地址已被使用", ""}},
		{"an internal error quotes nothing", internal, answer{http.StatusInternalServerError, "获取站点列表失败", ""}},
	}
	for _, tc := range cases {
		if got := answered(t, func(e *api.Api) { clientErr(e, tc.err, "获取站点列表失败") }); got != tc.want {
			t.Errorf("%s: clientErr = %+v, want %+v", tc.name, got, tc.want)
		}
		want := tc.want
		if want.code == http.StatusInternalServerError {
			want.msg = genericFail // the service family has no wording of its own
		}
		if got := answered(t, func(e *api.Api) { nasubBizErr(e, tc.err) }); got != want {
			t.Errorf("%s: nasubBizErr = %+v, want %+v", tc.name, got, want)
		}
	}
}
