package actions

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	log "github.com/go-admin-team/go-admin-core/v2/logger"
	"github.com/go-admin-team/go-admin-core/v2/response"
	"github.com/go-admin-team/go-admin-core/v2/sdk/pkg"
	"gorm.io/gorm"

	"go-admin/common/dto"
	"go-admin/common/models"
)

// IndexAction 通用查询动作
//
// Deprecated: Use Index[Model, Search](). It builds its values per request, so the
// Generate() copies this action depends on are not needed, and a model
// paired with the wrong request does not compile. See generic.go.
func IndexAction(m models.ActiveRecord, d dto.Index, f func() interface{}) gin.HandlerFunc {
	return func(c *gin.Context) {
		db, err := pkg.GetOrm(c)
		if err != nil {
			log.Error(err)
			return
		}

		msgID := pkg.GenerateMsgIDFromContext(c)
		list := f()
		object := m.Generate()
		req := d.Generate()
		var count int64

		//查询列表
		err = req.Bind(c)
		if err != nil {
			response.Error(c, http.StatusUnprocessableEntity, err, "参数验证失败")
			return
		}

		//数据权限检查
		p := GetPermissionFromContext(c)

		// 分页数据与总数拆开:总数走 3s TTL 缓存(count_cache.go),轮询类
		// 列表在数据未变时不再每次全表 COUNT。
		err = db.WithContext(c.Request.Context()).Model(object).
			Scopes(
				dto.MakeCondition(req.GetNeedSearch()),
				dto.Paginate(req.GetPageSize(), req.GetPageIndex()),
				Permission(object.TableName(), p),
			).
			Find(list).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			log.Errorf("MsgID[%s] Index error: %s", msgID, err)
			response.Error(c, 500, err, "查询失败")
			return
		}
		count, err = cachedCount(
			countCacheKey(object.TableName(), p, c.Request.URL.RawQuery),
			func() (int64, error) {
				var n int64
				e := db.WithContext(c.Request.Context()).Model(object).
					Scopes(
						dto.MakeCondition(req.GetNeedSearch()),
						Permission(object.TableName(), p),
					).
					Count(&n).Error
				return n, e
			})
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			log.Errorf("MsgID[%s] Index count error: %s", msgID, err)
			response.Error(c, 500, err, "查询失败")
			return
		}
		response.PageOK(c, list, int(count), req.GetPageIndex(), req.GetPageSize(), "查询成功")
		c.Next()
	}
}
