//go:build windows

package git

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

func lockPushFile(lockFile *os.File, lockWaiting chan struct{}) (func() error, error) {
	fileHandle := windows.Handle(lockFile.Fd())
	overlapped := new(windows.Overlapped)
	lockFlags := uint32(windows.LOCKFILE_EXCLUSIVE_LOCK | windows.LOCKFILE_FAIL_IMMEDIATELY)
	if err := windows.LockFileEx(fileHandle, lockFlags, 0, 1, 0, overlapped); err != nil {
		if !errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			return nil, fmt.Errorf("windows.LockFileEx [operation='try-lock' handle=%d]: %w", fileHandle, err)
		}
		if lockWaiting != nil {
			close(lockWaiting)
		}
		lockFlags &^= windows.LOCKFILE_FAIL_IMMEDIATELY
		if err := windows.LockFileEx(fileHandle, lockFlags, 0, 1, 0, overlapped); err != nil {
			return nil, fmt.Errorf("windows.LockFileEx [operation='lock' handle=%d]: %w", fileHandle, err)
		}
	}

	return func() error {
		if err := windows.UnlockFileEx(fileHandle, 0, 1, 0, overlapped); err != nil {
			return fmt.Errorf("windows.UnlockFileEx [handle=%d]: %w", fileHandle, err)
		}
		return nil
	}, nil
}
