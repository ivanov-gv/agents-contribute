package cmd

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGitHubHTTPSURL(t *testing.T) {
	tests := []struct {
		name      string
		remoteURL string
		want      string
		wantError bool
	}{
		{name: "HTTPS", remoteURL: "https://github.com/owner/repo.git", want: "https://github.com/owner/repo.git"},
		{name: "HTTPS strips credentials", remoteURL: "https://user:secret@github.com/owner/repo.git", want: "https://github.com/owner/repo.git"},
		{name: "SSH URL", remoteURL: "ssh://git@github.com/owner/repo.git", want: "https://github.com/owner/repo.git"},
		{name: "SCP URL", remoteURL: "git@github.com:owner/repo.git", want: "https://github.com/owner/repo.git"},
		{name: "SCP URL with leading slash", remoteURL: "git@github.com:/owner/repo.git", want: "https://github.com/owner/repo.git"},
		{name: "non-GitHub host", remoteURL: "git@example.com:owner/repo.git", wantError: true},
		{name: "unsupported scheme", remoteURL: "file:///owner/repo.git", wantError: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := githubHTTPSURL(test.remoteURL)
			if test.wantError {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, test.want, got)
		})
	}
}

func TestBuildPushEnvironment(t *testing.T) {
	const staleCredential = "ghp_secret_must_not_reach_git"

	environment := buildPushEnvironment([]string{
		"PATH=/bin",
		"GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=credential.https://github.com.helper",
		"GIT_CONFIG_VALUE_0=" + staleCredential,
		"GIT_CONFIG_PARAMETERS=credential.helper=" + staleCredential,
	}, "/path with spaces/contribute")

	values := make(map[string]string, len(environment))
	for _, variable := range environment {
		key, value, ok := strings.Cut(variable, "=")
		require.True(t, ok)
		values[key] = value
	}

	assert.Equal(t, "2", values["GIT_CONFIG_COUNT"])
	assert.Equal(t, "credential.https://github.com.helper", values["GIT_CONFIG_KEY_0"])
	assert.Empty(t, values["GIT_CONFIG_VALUE_0"])
	assert.Equal(t, "credential.https://github.com.helper", values["GIT_CONFIG_KEY_1"])
	assert.Equal(t, "!'/path with spaces/contribute' git-credentials", values["GIT_CONFIG_VALUE_1"])
	assert.NotContains(t, strings.Join(environment, "\n"), staleCredential)
	assert.Equal(t, "/bin", values["PATH"])
}

func TestBuildPushArgs(t *testing.T) {
	args := buildPushArgs("https://github.com/owner/repo.git", "HEAD:refs/heads/topic", true)
	assert.Equal(t, []string{"push", "--force-with-lease", "https://github.com/owner/repo.git", "HEAD:refs/heads/topic"}, args)
}

func TestCommandExitCode(t *testing.T) {
	t.Run("preserves process exit code", func(t *testing.T) {
		command := exec.Command(os.Args[0], "-test.run=^TestCommandExitCodeHelper$")
		command.Env = append(os.Environ(), "TEST_COMMAND_EXIT_CODE_HELPER=1")
		err := command.Run()

		var exitError *exec.ExitError
		require.ErrorAs(t, err, &exitError)
		assert.Equal(t, 37, commandExitCode(err))
	})

	t.Run("uses one for non-process errors", func(t *testing.T) {
		assert.Equal(t, 1, commandExitCode(fmt.Errorf("failed")))
	})
}

func TestCommandExitCodeHelper(t *testing.T) {
	if os.Getenv("TEST_COMMAND_EXIT_CODE_HELPER") == "1" {
		os.Exit(37)
	}
}

func TestBuildPushRefspec(t *testing.T) {
	tests := []struct {
		name      string
		branch    string
		tag       string
		delete    bool
		want      string
		wantError bool
	}{
		{name: "branch", branch: "topic", want: "HEAD:refs/heads/topic"},
		{name: "delete branch", branch: "topic", delete: true, want: ":refs/heads/topic"},
		{name: "tag", tag: "v1.2.3", want: "refs/tags/v1.2.3:refs/tags/v1.2.3"},
		{name: "delete tag", tag: "v1.2.3", delete: true, want: ":refs/tags/v1.2.3"},
		{name: "missing target", wantError: true},
		{name: "tag and branch", branch: "topic", tag: "v1.2.3", wantError: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := buildPushRefspec(test.branch, test.tag, test.delete)
			if test.wantError {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, test.want, got)
		})
	}
}

func TestRunWithPushLockSerializes(t *testing.T) {
	commonDir := t.TempDir()
	firstLocked := make(chan struct{})
	finishFirst := make(chan struct{})
	secondStarted := make(chan struct{})
	secondLocked := make(chan error, 1)

	firstDone := make(chan error, 1)
	go func() {
		firstDone <- runWithPushLock(commonDir, func() error {
			close(firstLocked)
			<-finishFirst
			return nil
		})
	}()
	<-firstLocked

	go func() {
		close(secondStarted)
		secondLocked <- runWithPushLock(commonDir, func() error { return nil })
	}()
	<-secondStarted

	select {
	case err := <-secondLocked:
		require.NoError(t, err)
		t.Fatal("second push acquired the repository lock before the first released it")
	case <-time.After(25 * time.Millisecond):
	}

	close(finishFirst)
	require.NoError(t, <-firstDone)
	require.NoError(t, <-secondLocked)

	lockPath := filepath.Join(commonDir, "contribute-push.lock")
	_, err := os.Stat(lockPath)
	require.NoError(t, err)
}
