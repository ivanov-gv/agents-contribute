package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ivanov-gv/contribute/internal/client/git"
)

func newPushCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "push [branch]",
		Short: "Push a branch or tag using the GitHub App credentials",
		Args:  cobra.MaximumNArgs(1),
		// Pushing authenticates through git-credentials and does not need the API clients.
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error { return nil },
		RunE: func(cmd *cobra.Command, args []string) error {
			tag, err := cmd.Flags().GetString("tag")
			if err != nil {
				return fmt.Errorf("pflag.FlagSet.GetString [name='tag']: %w", err)
			}
			deleteRemoteRef, err := cmd.Flags().GetBool("delete")
			if err != nil {
				return fmt.Errorf("pflag.FlagSet.GetBool [name='delete']: %w", err)
			}
			forceWithLease, err := cmd.Flags().GetBool("force-with-lease")
			if err != nil {
				return fmt.Errorf("pflag.FlagSet.GetBool [name='force-with-lease']: %w", err)
			}
			tagWasSet := cmd.Flags().Changed("tag")
			if tagWasSet && tag == "" {
				return fmt.Errorf("push: --tag requires a non-empty tag")
			}
			if tagWasSet && len(args) > 0 {
				return fmt.Errorf("push: specify a branch or --tag, not both")
			}

			branch := ""
			if len(args) > 0 {
				branch = args[0]
			} else if !tagWasSet {
				currentBranch, err := git.CurrentBranch()
				if err != nil {
					return fmt.Errorf("git.CurrentBranch: %w", err)
				}
				if currentBranch == "HEAD" {
					return fmt.Errorf("push: detached HEAD requires an explicit branch or tag")
				}
				branch = currentBranch
			}

			refspec, err := buildPushRefspec(branch, tag, deleteRemoteRef)
			if err != nil {
				return fmt.Errorf("buildPushRefspec [branch='%s' tag='%s' delete=%t]: %w", branch, tag, deleteRemoteRef, err)
			}

			originURL, err := gitOutput("remote", "get-url", "--push", "origin")
			if err != nil {
				return fmt.Errorf("gitOutput [args='remote get-url --push origin']: %w", err)
			}
			pushURL, err := githubHTTPSURL(originURL)
			if err != nil {
				return fmt.Errorf("githubHTTPSURL [remote='origin']: %w", err)
			}

			commonDir, err := gitOutput("rev-parse", "--git-common-dir")
			if err != nil {
				return fmt.Errorf("gitOutput [args='rev-parse --git-common-dir']: %w", err)
			}
			commonDir, err = filepath.Abs(commonDir)
			if err != nil {
				return fmt.Errorf("filepath.Abs [path='%s']: %w", commonDir, err)
			}

			executablePath, err := os.Executable()
			if err != nil {
				return fmt.Errorf("os.Executable: %w", err)
			}

			pushArgs := buildPushArgs(pushURL, refspec, forceWithLease)
			pushEnvironment := buildPushEnvironment(os.Environ(), executablePath)
			if err := runWithPushLock(commonDir, func() error {
				return runGitPush(pushArgs, pushEnvironment)
			}); err != nil {
				return fmt.Errorf("runWithPushLock [commonDir='%s']: %w", commonDir, err)
			}
			return nil
		},
	}

	cmd.Flags().String("tag", "", "Push or delete this tag instead of a branch")
	cmd.Flags().Bool("delete", false, "Delete the selected remote branch or tag")
	cmd.Flags().Bool("force-with-lease", false, "Force the update only if the remote ref has not changed")
	return cmd
}

func buildPushRefspec(branch, tag string, deleteRemoteRef bool) (string, error) {
	if tag != "" {
		if branch != "" {
			return "", fmt.Errorf("push: branch and tag cannot both be selected")
		}
		tagRef := "refs/tags/" + tag
		if deleteRemoteRef {
			return ":" + tagRef, nil
		}
		return tagRef + ":" + tagRef, nil
	}
	if branch == "" {
		return "", fmt.Errorf("push: branch or tag is required")
	}

	branchRef := "refs/heads/" + branch
	if deleteRemoteRef {
		return ":" + branchRef, nil
	}
	return "HEAD:" + branchRef, nil
}

func githubHTTPSURL(remoteURL string) (string, error) {
	var host string
	var repositoryPath string
	if scheme, address, hasScheme := strings.Cut(remoteURL, "://"); hasScheme {
		switch strings.ToLower(scheme) {
		case "https", "http", "ssh", "git":
		default:
			return "", fmt.Errorf("unsupported origin URL scheme")
		}
		authority, path, hasPath := strings.Cut(address, "/")
		if !hasPath {
			return "", fmt.Errorf("origin URL has no repository path")
		}
		if userInfoSeparator := strings.LastIndex(authority, "@"); userInfoSeparator >= 0 {
			authority = authority[userInfoSeparator+1:]
		}
		host = authority
		repositoryPath = path
	} else {
		colon := strings.Index(remoteURL, ":")
		if colon < 0 {
			return "", fmt.Errorf("unsupported origin URL format")
		}
		userInfoSeparator := strings.LastIndex(remoteURL[:colon], "@")
		if userInfoSeparator < 0 {
			return "", fmt.Errorf("unsupported origin URL format")
		}
		host = remoteURL[userInfoSeparator+1 : colon]
		repositoryPath = remoteURL[colon+1:]
	}

	if !strings.EqualFold(host, "github.com") {
		return "", fmt.Errorf("origin URL must point to github.com")
	}
	if strings.ContainsAny(repositoryPath, "?#") {
		return "", fmt.Errorf("origin URL contains an invalid repository path")
	}

	repositoryPath = strings.Trim(repositoryPath, "/")
	pathParts := strings.Split(repositoryPath, "/")
	if len(pathParts) != 2 || pathParts[0] == "" || pathParts[1] == "" {
		return "", fmt.Errorf("origin URL must contain an owner and repository")
	}
	return "https://github.com/" + repositoryPath, nil
}

func buildPushArgs(pushURL, refspec string, forceWithLease bool) []string {
	pushArgs := make([]string, 0, 4)
	pushArgs = append(pushArgs, "push")
	if forceWithLease {
		pushArgs = append(pushArgs, "--force-with-lease")
	}
	return append(pushArgs, pushURL, refspec)
}

func buildPushEnvironment(environment []string, executablePath string) []string {
	pushEnvironment := make([]string, 0, len(environment)+5)
	for _, variable := range environment {
		key, _, _ := strings.Cut(variable, "=")
		if key == "GIT_CONFIG_COUNT" || key == "GIT_CONFIG_PARAMETERS" ||
			strings.HasPrefix(key, "GIT_CONFIG_KEY_") || strings.HasPrefix(key, "GIT_CONFIG_VALUE_") {
			continue
		}
		pushEnvironment = append(pushEnvironment, variable)
	}

	helperKey := "credential.https://github.com.helper"
	return append(pushEnvironment,
		"GIT_CONFIG_COUNT=2",
		"GIT_CONFIG_KEY_0="+helperKey,
		"GIT_CONFIG_VALUE_0=",
		"GIT_CONFIG_KEY_1="+helperKey,
		"GIT_CONFIG_VALUE_1=!"+shellQuote(executablePath)+" git-credentials",
	)
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

func gitOutput(args ...string) (string, error) {
	command := exec.CommandContext(context.Background(), "git", args...)
	output, err := command.Output()
	if err != nil {
		return "", fmt.Errorf("exec.Cmd.Output [command='git %s']: %w", strings.Join(args, " "), err)
	}
	return strings.TrimSpace(string(output)), nil
}

func runGitPush(args, environment []string) error {
	command := exec.CommandContext(context.Background(), "git", args...)
	command.Env = environment
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	if err := command.Run(); err != nil {
		return fmt.Errorf("exec.Cmd.Run [command='git %s']: %w", strings.Join(args, " "), err)
	}
	return nil
}

func runWithPushLock(commonDir string, run func() error) (err error) {
	lockPath := filepath.Join(commonDir, "contribute-push.lock")
	lockFile, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("os.OpenFile [name='%s']: %w", lockPath, err)
	}

	unlock, err := lockPushFile(lockFile)
	if err != nil {
		lockErr := fmt.Errorf("lockPushFile [path='%s']: %w", lockPath, err)
		if closeErr := lockFile.Close(); closeErr != nil {
			return errors.Join(lockErr, fmt.Errorf("os.File.Close after lock failure [name='%s']: %w", lockPath, closeErr))
		}
		return lockErr
	}

	defer func() {
		if unlockErr := unlock(); unlockErr != nil {
			err = errors.Join(err, fmt.Errorf("unlockPushFile [path='%s']: %w", lockPath, unlockErr))
		}
		if closeErr := lockFile.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("os.File.Close after push [name='%s']: %w", lockPath, closeErr))
		}
	}()

	if err := run(); err != nil {
		return fmt.Errorf("run [lockPath='%s']: %w", lockPath, err)
	}
	return nil
}
