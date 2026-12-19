package git

import "errors"

// ErrUnsupportedPushLockPlatform marks an operating system without push lock support.
var ErrUnsupportedPushLockPlatform = errors.New("push file locking is unsupported on this operating system")
