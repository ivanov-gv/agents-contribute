//go:build !darwin && !linux && !windows

package cmd

import (
	"fmt"
	"os"
)

func lockPushFile(lockFile *os.File) (func() error, error) {
	return nil, fmt.Errorf("push file locking is unsupported on this operating system")
}
