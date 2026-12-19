package git

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWithPushLockSerializes(t *testing.T) {
	commonDirectory := t.TempDir()
	firstLocked := make(chan struct{})
	finishFirst := make(chan struct{})
	secondWaiting := make(chan struct{})
	secondPushStarted := make(chan struct{})

	firstDone := make(chan error, 1)
	go func() {
		firstDone <- withPushLock(commonDirectory, func() error {
			close(firstLocked)
			<-finishFirst
			return nil
		}, nil)
	}()
	<-firstLocked

	secondDone := make(chan error, 1)
	go func() {
		secondDone <- withPushLock(commonDirectory, func() error {
			close(secondPushStarted)
			return nil
		}, secondWaiting)
	}()
	<-secondWaiting

	select {
	case <-secondPushStarted:
		t.Fatal("second push acquired the repository lock before the first released it")
	default:
	}

	close(finishFirst)
	require.NoError(t, <-firstDone)
	require.NoError(t, <-secondDone)
	<-secondPushStarted

	lockPath := filepath.Join(commonDirectory, "contribute-push.lock")
	_, err := os.Stat(lockPath)
	require.NoError(t, err)
}

func TestWithPushLockReturnsPushErrorAndUnlocks(t *testing.T) {
	pushError := errors.New("push failed")
	commonDirectory := t.TempDir()

	err := WithPushLock(commonDirectory, func() error { return pushError })
	require.ErrorIs(t, err, pushError)

	pushStarted := false
	err = WithPushLock(commonDirectory, func() error {
		pushStarted = true
		return nil
	})
	require.NoError(t, err)
	assert.True(t, pushStarted)
}
