package dial

import "errors"

// ErrUnsupported is what a driver answers for a module the dialect does not
// have (design doc §4): the pool is fine, this capability just is not there.
// Callers degrade — no log sync, no group picker, no pushing — instead of
// failing.
var ErrUnsupported = errors.New("dial: capability not supported by this dialect")
