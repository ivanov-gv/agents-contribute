package cmd

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGitHubHTTPSURL(t *testing.T) {
	tests := []struct {
		name      string
		remoteURL string
		want      string
		wantError error
	}{
		{name: "HTTPS", remoteURL: "https://github.com/owner/repo.git", want: "https://github.com/owner/repo.git"},
		{name: "HTTPS strips credentials", remoteURL: "https://user:secret@github.com/owner/repo.git", want: "https://github.com/owner/repo.git"},
		{name: "SSH URL", remoteURL: "ssh://git@github.com/owner/repo.git", want: "https://github.com/owner/repo.git"},
		{name: "SSH URL with port", remoteURL: "ssh://git@github.com:22/o/r.git", want: "https://github.com/o/r.git"},
		{name: "SCP URL", remoteURL: "git@github.com:owner/repo.git", want: "https://github.com/owner/repo.git"},
		{name: "SCP URL with leading slash", remoteURL: "git@github.com:/owner/repo.git", want: "https://github.com/owner/repo.git"},
		{name: "query in URL", remoteURL: "https://github.com/owner/repo.git?token=secret", wantError: ErrInvalidRepositoryPath},
		{name: "extra path segment", remoteURL: "ssh://git@github.com/owner/repo/extra.git", wantError: ErrInvalidRepositoryPath},
		{name: "non-GitHub host", remoteURL: "git@example.com:owner/repo.git", wantError: ErrNonGitHubHost},
		{name: "unsupported scheme", remoteURL: "file:///owner/repo.git", wantError: ErrUnsupportedOriginScheme},
		{name: "malformed URL", remoteURL: "ssh://[invalid", wantError: ErrMalformedOriginURL},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := githubHTTPSURL(test.remoteURL)
			if test.wantError != nil {
				require.ErrorIs(t, err, test.wantError)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, test.want, got)
		})
	}
}

func TestGitHubHTTPSURLDoesNotExposeCredentialsWhenMalformed(t *testing.T) {
	_, err := githubHTTPSURL("ssh://user:secret@[invalid")
	require.ErrorIs(t, err, ErrMalformedOriginURL)
	assert.NotContains(t, err.Error(), "user")
	assert.NotContains(t, err.Error(), "secret")
}

func TestBuildPushEnvironment(t *testing.T) {
	const existingCredentialHelper = "cache"

	environment, err := buildPushEnvironment([]string{
		"PATH=/bin",
		"GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=credential.https://github.com.helper",
		"GIT_CONFIG_VALUE_0=" + existingCredentialHelper,
		"GIT_CONFIG_PARAMETERS=credential.helper=cache",
		"GIT_TERMINAL_PROMPT=1",
	}, "/path with spaces/contribute")
	require.NoError(t, err)

	values := make(map[string]string, len(environment))
	for _, variable := range environment {
		key, value, ok := strings.Cut(variable, "=")
		require.True(t, ok)
		values[key] = value
	}

	assert.Equal(t, "3", values["GIT_CONFIG_COUNT"])
	assert.Equal(t, "credential.https://github.com.helper", values["GIT_CONFIG_KEY_0"])
	assert.Equal(t, "credential.https://github.com.helper", values["GIT_CONFIG_KEY_1"])
	assert.Empty(t, values["GIT_CONFIG_VALUE_1"])
	assert.Equal(t, "credential.https://github.com.helper", values["GIT_CONFIG_KEY_2"])
	assert.Equal(t, "!'/path with spaces/contribute' git-credentials", values["GIT_CONFIG_VALUE_2"])
	assert.Equal(t, existingCredentialHelper, values["GIT_CONFIG_VALUE_0"])
	assert.Equal(t, "credential.helper=cache", values["GIT_CONFIG_PARAMETERS"])
	assert.Equal(t, "0", values["GIT_TERMINAL_PROMPT"])
	assert.Equal(t, "/bin", values["PATH"])
	joinedEnvironment := strings.Join(environment, "\n")
	assert.Equal(t, 1, strings.Count(joinedEnvironment, "GIT_TERMINAL_PROMPT="))
}

func TestBuildPushEnvironmentRejectsInvalidConfigCount(t *testing.T) {
	tests := []struct {
		name           string
		count          string
		wantError      error
		wantParseError bool
	}{
		{name: "not a number", count: "invalid", wantParseError: true},
		{name: "negative", count: "-1", wantError: ErrInvalidGitConfigCount},
		{name: "integer overflow", count: strconv.Itoa(int(^uint(0) >> 1)), wantError: ErrInvalidGitConfigCount},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := buildPushEnvironment([]string{"GIT_CONFIG_COUNT=" + test.count}, "/contribute")
			require.Error(t, err)
			if test.wantParseError {
				var parseError *strconv.NumError
				require.ErrorAs(t, err, &parseError)
				return
			}
			require.ErrorIs(t, err, test.wantError)
		})
	}
}

func TestBuildPushArgs(t *testing.T) {
	tests := []struct {
		name           string
		forceWithLease bool
		want           []string
	}{
		{name: "without force-with-lease", want: []string{"push", "https://github.com/owner/repo.git", "HEAD:refs/heads/topic"}},
		{name: "with force-with-lease", forceWithLease: true, want: []string{"push", "--force-with-lease", "https://github.com/owner/repo.git", "HEAD:refs/heads/topic"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			args := buildPushArgs("https://github.com/owner/repo.git", "HEAD:refs/heads/topic", test.forceWithLease)
			assert.Equal(t, test.want, args)
		})
	}
}

func TestPushDeleteRequiresExplicitTarget(t *testing.T) {
	_, pushLog := setupFakeGit(t, "main")
	command := newPushCmd()
	command.SetArgs([]string{"--delete"})

	err := command.Execute()
	require.ErrorIs(t, err, ErrMissingPushTarget)
	assert.Contains(t, err.Error(), "--delete requires an explicit branch or --tag")
	_, err = os.Stat(pushLog)
	assert.True(t, os.IsNotExist(err), "push must not run when --delete has no target")
}

func TestPushCommandValidation(t *testing.T) {
	tests := []struct {
		name      string
		branch    string
		arguments []string
		wantError error
	}{
		{name: "tag with branch", branch: "main", arguments: []string{"main", "--tag", "v1"}, wantError: ErrBranchAndTag},
		{name: "empty tag", branch: "main", arguments: []string{"--tag", ""}, wantError: ErrEmptyTag},
		{name: "detached HEAD", branch: "HEAD", wantError: ErrDetachedHEAD},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, pushLog := setupFakeGit(t, test.branch)
			command := newPushCmd()
			command.SetArgs(test.arguments)

			err := command.Execute()
			require.Error(t, err)
			require.ErrorIs(t, err, test.wantError)
			_, err = os.Stat(pushLog)
			assert.True(t, os.IsNotExist(err), "invalid push input must not run git push")
		})
	}
}

func TestNewRootCmdPushSkipsAuthenticatedInitialization(t *testing.T) {
	setupFakeGit(t, "main")
	rootCommand := newRootCmd()
	authenticatedInitializationCalled := false
	rootCommand.PersistentPreRunE = func(_ *cobra.Command, _ []string) error {
		authenticatedInitializationCalled = true
		return nil
	}
	rootCommand.SetArgs([]string{"push", "main"})

	require.NoError(t, rootCommand.Execute())
	assert.False(t, authenticatedInitializationCalled)
}

func TestMain(m *testing.M) {
	if os.Getenv("CONTRIBUTE_TEST_FAKE_GIT") == "1" {
		os.Exit(runFakeGit())
	}
	os.Exit(m.Run())
}

func setupFakeGit(t *testing.T, branch string) (string, string) {
	t.Helper()

	binDirectory := t.TempDir()
	testBinary, err := os.Executable()
	require.NoError(t, err)
	binary, err := os.ReadFile(testBinary) //nolint:gosec // testBinary comes from os.Executable, not user input
	require.NoError(t, err)
	gitName := "git"
	if runtime.GOOS == "windows" {
		gitName += ".exe"
	}
	gitPath := filepath.Join(binDirectory, gitName)
	require.NoError(t, os.WriteFile(gitPath, binary, 0o600)) //nolint:gosec // gitPath is inside this test's TempDir
	require.NoError(t, os.Chmod(gitPath, 0o700))             //nolint:gosec // fake Git binary must be owner-executable for subprocess tests
	t.Setenv("PATH", binDirectory+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("CONTRIBUTE_TEST_FAKE_GIT", "1")
	t.Setenv("CONTRIBUTE_TEST_GIT_BRANCH", branch)
	t.Setenv("CONTRIBUTE_TEST_GIT_COMMON_DIR", t.TempDir())
	gitLog := filepath.Join(binDirectory, "git.log")
	pushLog := filepath.Join(binDirectory, "push.log")
	t.Setenv("CONTRIBUTE_TEST_GIT_LOG", gitLog)
	t.Setenv("CONTRIBUTE_TEST_GIT_PUSH_LOG", pushLog)
	return gitLog, pushLog
}

func runFakeGit() int {
	arguments := os.Args[1:]
	gitLog, err := os.OpenFile(os.Getenv("CONTRIBUTE_TEST_GIT_LOG"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return 1
	}
	if _, err := fmt.Fprintln(gitLog, strings.Join(arguments, " ")); err != nil {
		return 1
	}
	if err := gitLog.Close(); err != nil {
		return 1
	}

	var outputErr error
	switch strings.Join(arguments, " ") {
	case "rev-parse --abbrev-ref HEAD":
		_, outputErr = fmt.Fprintln(os.Stdout, os.Getenv("CONTRIBUTE_TEST_GIT_BRANCH"))
	case "remote get-url --push origin":
		_, outputErr = fmt.Fprintln(os.Stdout, "git@github.com:owner/repo.git")
	case "rev-parse --git-common-dir":
		_, outputErr = fmt.Fprintln(os.Stdout, os.Getenv("CONTRIBUTE_TEST_GIT_COMMON_DIR"))
	default:
		if len(arguments) == 0 || arguments[0] != "push" {
			return 1
		}
		if err := os.WriteFile(os.Getenv("CONTRIBUTE_TEST_GIT_PUSH_LOG"), []byte(strings.Join(arguments, " ")), 0o600); err != nil {
			return 1
		}
		return 0
	}
	if outputErr != nil {
		return 1
	}
	return 0
}

func TestCommandExitCode(t *testing.T) {
	t.Run("preserves process exit code", func(t *testing.T) {
		command := exec.CommandContext(context.Background(), os.Args[0], "-test.run=^TestCommandExitCodeHelper$") //nolint:gosec // runs this test binary to verify process exit handling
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
		wantError error
	}{
		{name: "branch", branch: "topic", want: "HEAD:refs/heads/topic"},
		{name: "delete branch", branch: "topic", delete: true, want: ":refs/heads/topic"},
		{name: "tag", tag: "v1.2.3", want: "refs/tags/v1.2.3:refs/tags/v1.2.3"},
		{name: "delete tag", tag: "v1.2.3", delete: true, want: ":refs/tags/v1.2.3"},
		{name: "missing target", wantError: ErrMissingPushTarget},
		{name: "tag and branch", branch: "topic", tag: "v1.2.3", wantError: ErrBranchAndTag},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := buildPushRefspec(test.branch, test.tag, test.delete)
			if test.wantError != nil {
				require.ErrorIs(t, err, test.wantError)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, test.want, got)
		})
	}
}
