//go:build darwin || linux

package git

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

func lockPushFile(lockFile *os.File, lockWaiting chan struct{}) (func() error, error) {
	fileDescriptor := int(lockFile.Fd())
	if err := syscall.Flock(fileDescriptor, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
			return nil, fmt.Errorf("syscall.Flock [operation='try-lock' fd=%d]: %w", fileDescriptor, err)
		}
		if lockWaiting != nil {
			close(lockWaiting)
		}
		if err := syscall.Flock(fileDescriptor, syscall.LOCK_EX); err != nil {
			return nil, fmt.Errorf("syscall.Flock [operation='lock' fd=%d]: %w", fileDescriptor, err)
		}
	}

	return func() error {
		if err := syscall.Flock(fileDescriptor, syscall.LOCK_UN); err != nil {
			return fmt.Errorf("syscall.Flock [operation='unlock' fd=%d]: %w", fileDescriptor, err)
		}
		return nil
	}, nil
}
