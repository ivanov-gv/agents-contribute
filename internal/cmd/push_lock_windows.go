//go:build windows

package cmd

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

func lockPushFile(lockFile *os.File) (func() error, error) {
	fileHandle := windows.Handle(lockFile.Fd())
	overlapped := new(windows.Overlapped)
	if err := windows.LockFileEx(fileHandle, windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, overlapped); err != nil {
		return nil, fmt.Errorf("windows.LockFileEx [handle=%d]: %w", fileHandle, err)
	}
	return func() error {
		if err := windows.UnlockFileEx(fileHandle, 0, 1, 0, overlapped); err != nil {
			return fmt.Errorf("windows.UnlockFileEx [handle=%d]: %w", fileHandle, err)
		}
		return nil
	}, nil
}
