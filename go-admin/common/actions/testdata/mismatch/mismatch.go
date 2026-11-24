// Package mismatch pairs a model with another model's request, which must
// not compile. TestGenericActionsRefuseAMismatchedPair builds it and expects
// the build to fail; testdata keeps it out of ./... .
package mismatch

import (
	"go-admin/common/actions"
	"go-admin/common/actions/testdata/support"
)

var _ = actions.Create[support.Product, support.OrderControl]
