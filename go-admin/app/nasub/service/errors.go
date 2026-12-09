package service

import "fmt"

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
