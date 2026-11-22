package connection

import (
	"errors"
	"fmt"

	"go-admin/app/nasub/service/dial"
	"go-admin/app/nasub/service/newapi"
)

// Dialects 是号池表单类型下拉的数据源（后端注册表下发，前端不写死）。
func Dialects() []dial.DialectInfo { return dial.Dialects() }

// resolveDescriptor is the dialect's descriptor: its built-in preset. Unknown
// dialects fail here — there is no custom escape hatch: only registry dialects
// are served.
func resolveDescriptor(dialect string) (dial.Descriptor, error) {
	if !dial.KnownDialect(dialect) {
		return dial.Descriptor{}, fmt.Errorf("未知号池类型 %q（支持：new-api、Sub2API）", dialect)
	}
	return dial.Preset(dialect)
}

// buildPoolAPI is the dialect dispatch: new-api keeps the legacy client
// (byte-for-byte the behavior the business grew up with), everything else
// runs on the generic driver behind a bridge to the same surface.
func buildPoolAPI(base, secret string, c ConnConfig) (newapi.PoolAPI, error) {
	switch c.DialectName() {
	case "", "newapi":
		return newapi.NewClient(base, secret), nil
	default:
		desc, err := resolveDescriptor(c.DialectName())
		if err != nil {
			return nil, err
		}
		drv, err := dial.NewDriver(base, secret, desc, dial.Options{Mask: newapi.MaskKeys})
		if err != nil {
			return nil, err
		}
		return dialBridge{d: drv}, nil
	}
}

// unsupported tells an ErrUnsupported apart: the pool is fine, the capability
// is not in its dialect (design doc §7).
func unsupported(err error) bool { return errors.Is(err, dial.ErrUnsupported) }
