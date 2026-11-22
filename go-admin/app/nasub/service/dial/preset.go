package dial

import (
	_ "embed"
	"fmt"
)

//go:embed presets/newapi.json
var presetNewAPI []byte

//go:embed presets/subapi.json
var presetSubAPI []byte

// NewAPIDescriptor parses the built-in new-api preset: the dialect the whole
// module spoke before this package existed, now declared instead of coded.
func NewAPIDescriptor() (Descriptor, error) {
	return ParseDescriptor(presetNewAPI)
}

// SubAPIDescriptor parses the built-in sub-api preset: a login-flow,
// read-mostly dialect (status/groups through the pool's own management
// surface). sub-api hosts no channels of its own, so it declares no channel
// modules — Check reports the pool as monitor-only (design doc §7).
func SubAPIDescriptor() (Descriptor, error) {
	return ParseDescriptor(presetSubAPI)
}

// Preset answers the built-in descriptor of a named dialect. "subapi" is a
// legacy alias of "sub2api" (rows saved before the rename).
func Preset(dialect string) (Descriptor, error) {
	switch dialect {
	case "newapi", "":
		return NewAPIDescriptor()
	case "sub2api", "subapi":
		return SubAPIDescriptor()
	default:
		if !knownDialect(dialect) {
			return Descriptor{}, fmt.Errorf("dial: no built-in preset for dialect %q", dialect)
		}
		return Descriptor{}, fmt.Errorf("dial: dialect %q requires its own descriptor (no built-in preset)", dialect)
	}
}
