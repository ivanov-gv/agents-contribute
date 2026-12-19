//go:build !darwin && !linux && !windows

package git

import (
	"fmt"
	"os"
	"runtime"
)

func lockPushFile(_ *os.File, _ chan struct{}) (func() error, error) {
	return nil, fmt.Errorf("%w [GOOS='%s']", ErrUnsupportedPushLockPlatform, runtime.GOOS)
}
