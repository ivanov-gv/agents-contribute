package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Output runs git with the given arguments and returns its trimmed standard output.
func Output(arguments ...string) (string, error) {
	command := exec.CommandContext(context.Background(), "git", arguments...)
	output, err := command.Output()
	if err != nil {
		return "", fmt.Errorf("exec.Cmd.Output [command='git %s']: %w", strings.Join(arguments, " "), err)
	}
	return strings.TrimSpace(string(output)), nil
}

// Push runs git push with the supplied arguments and environment, streaming its output to the terminal.
func Push(arguments, environment []string) error {
	command := exec.CommandContext(context.Background(), "git", arguments...)
	command.Env = environment
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	if err := command.Run(); err != nil {
		return fmt.Errorf("exec.Cmd.Run [command='git %s']: %w", strings.Join(arguments, " "), err)
	}
	return nil
}

// WithPushLock runs push while holding an exclusive lock in the repository's common Git directory.
func WithPushLock(commonDirectory string, push func() error) error {
	if err := withPushLock(commonDirectory, push, nil); err != nil {
		return fmt.Errorf("withPushLock [commonDirectory='%s']: %w", commonDirectory, err)
	}
	return nil
}

func withPushLock(commonDirectory string, push func() error, lockWaiting chan struct{}) (err error) {
	const pushLockFilePermissions = 0o600
	lockPath := filepath.Clean(filepath.Join(commonDirectory, "contribute-push.lock"))
	openFlags := os.O_CREATE | os.O_RDWR
	lockFile, err := os.OpenFile(lockPath, openFlags, pushLockFilePermissions) //nolint:gosec // the path is the git common dir plus a fixed file name
	if err != nil {
		return fmt.Errorf("os.OpenFile [name='%s', flag=%d, perm=%#o]: %w", lockPath, openFlags, pushLockFilePermissions, err)
	}

	unlock, err := lockPushFile(lockFile, lockWaiting)
	if err != nil {
		lockErr := fmt.Errorf("lockPushFile [path='%s']: %w", lockPath, err)
		if closeErr := lockFile.Close(); closeErr != nil {
			return errors.Join(lockErr, fmt.Errorf("os.File.Close [name='%s', reason='lock failure']: %w", lockPath, closeErr))
		}
		return lockErr
	}

	defer func() {
		if unlockErr := unlock(); unlockErr != nil {
			err = errors.Join(err, fmt.Errorf("unlock [lockPath='%s']: %w", lockPath, unlockErr))
		}
		if closeErr := lockFile.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("os.File.Close [name='%s', reason='push complete']: %w", lockPath, closeErr))
		}
	}()

	if err := push(); err != nil {
		return fmt.Errorf("push [lockPath='%s']: %w", lockPath, err)
	}
	return nil
}
