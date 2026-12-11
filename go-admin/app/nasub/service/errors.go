package service

import (
	"context"
	"fmt"

	"gorm.io/gorm"
)

// ValidationError marks the caller's own mistake (a form the service rules
// reject): the API layer answers 400 with the text, everything else stays an
// opaque 500 so a user never reads a database error.
type ValidationError struct{ error }

func (e ValidationError) Unwrap() error { return e.error }

// verrf is the shorthand for hand-wrapping a ValidationError:
// verrf("播报不存在或已删除") / verrf("标题最多 %d 个字符", n). The text stays
// the key the ErrCodes registry reverse-maps (errcode_test keeps both in
// sync); this only collapses the wrap boilerplate. An already-built error
// still wraps as ValidationError{err}.
func verrf(format string, a ...any) error {
	return ValidationError{fmt.Errorf(format, a...)}
}

// rowsExist 是「RowsAffected == 0」的存在性复核（全量审计 2026-12-11 P2）：
// MySQL 默认按**变更行数**计 RowsAffected——把开关设回原值、内容存成与库
// 内一致的值都得 0，被当成「不存在」就是幂等重放/双击的假错误（前端弹
// 「已删除」，诱导重复操作）。复核走与更新同口径的谓词（含归属/软删条
// 件）：行在即视为同值更新成功。查询失败按不存在回（调用方落「不存在」
// 文案，与旧行为一致）。
func rowsExist(ctx context.Context, orm *gorm.DB, model interface{}, query interface{}, args ...interface{}) bool {
	var n int64
	if err := orm.WithContext(ctx).Model(model).Where(query, args...).Count(&n).Error; err != nil {
		return false
	}
	return n > 0
}
