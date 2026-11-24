// Package matched is mismatch with the pair corrected: the control that
// shows mismatch fails for the pairing, not for how it is built.
package matched

import (
	"go-admin/common/actions"
	"go-admin/common/actions/testdata/support"
)

var _ = actions.Create[support.Product, support.ProductControl]
