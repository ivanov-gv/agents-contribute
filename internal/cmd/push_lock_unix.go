//go:build darwin || linux

package cmd

import (
	"fmt"
	"os"
	"syscall"
)

func lockPushFile(lockFile *os.File) (func() error, error) {
	if err := syscall.Flock(int(lockFile.Fd()), syscall.LOCK_EX); err != nil {
		return nil, fmt.Errorf("syscall.Flock [operation='lock' fd=%d]: %w", lockFile.Fd(), err)
	}
	return func() error {
		if err := syscall.Flock(int(lockFile.Fd()), syscall.LOCK_UN); err != nil {
			return fmt.Errorf("syscall.Flock [operation='unlock' fd=%d]: %w", lockFile.Fd(), err)
		}
		return nil
	}, nil
}
