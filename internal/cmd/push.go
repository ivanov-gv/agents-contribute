package cmd

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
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
				return fmt.Errorf("%w [tag='%s']", ErrEmptyTag, tag)
			}
			if deleteRemoteRef && len(args) == 0 && !tagWasSet {
				return fmt.Errorf(
					"%w [delete=%t, tag='%s']: --delete requires an explicit branch or --tag",
					ErrMissingPushTarget,
					deleteRemoteRef,
					tag,
				)
			}

			branch := ""
			if len(args) > 0 {
				branch = args[0]
			} else if !tagWasSet {
				currentBranch, err := git.CurrentBranch()
				if err != nil {
					return fmt.Errorf("git.CurrentBranch []: %w", err)
				}
				if currentBranch == "HEAD" {
					return fmt.Errorf("%w [branch='%s']", ErrDetachedHEAD, currentBranch)
				}
				branch = currentBranch
			}

			refspec, err := buildPushRefspec(branch, tag, deleteRemoteRef)
			if err != nil {
				return fmt.Errorf("buildPushRefspec [branch='%s' tag='%s' delete=%t]: %w", branch, tag, deleteRemoteRef, err)
			}

			originURL, err := git.Output("remote", "get-url", "--push", "origin")
			if err != nil {
				return fmt.Errorf("git.Output [args='remote get-url --push origin']: %w", err)
			}
			pushURL, err := githubHTTPSURL(originURL)
			if err != nil {
				return fmt.Errorf("githubHTTPSURL [remoteURL='%s']: %w", safeOriginURL(originURL), err)
			}

			commonDir, err := git.Output("rev-parse", "--git-common-dir")
			if err != nil {
				return fmt.Errorf("git.Output [args='rev-parse --git-common-dir']: %w", err)
			}
			commonDir, err = filepath.Abs(commonDir)
			if err != nil {
				return fmt.Errorf("filepath.Abs [path='%s']: %w", commonDir, err)
			}

			executablePath, err := os.Executable()
			if err != nil {
				return fmt.Errorf("os.Executable []: %w", err)
			}

			pushArgs := buildPushArgs(pushURL, refspec, forceWithLease)
			environment := os.Environ()
			pushEnvironment, err := buildPushEnvironment(environment, executablePath)
			if err != nil {
				return fmt.Errorf(
					"buildPushEnvironment [environmentVariableCount=%d, executablePath='%s']: %w",
					len(environment),
					executablePath,
					err,
				)
			}
			push := func() error {
				return git.Push(pushArgs, pushEnvironment)
			}
			if err := git.WithPushLock(commonDir, push); err != nil {
				return fmt.Errorf("git.WithPushLock [commonDir='%s']: %w", commonDir, err)
			}
			return nil
		},
	}

	cmd.Flags().String("tag", "", "Push or delete this tag instead of a branch")
	cmd.Flags().Bool("delete", false, "Delete the selected remote branch or tag")
	cmd.Flags().Bool("force-with-lease", false, "Force the update only if the remote ref has not changed")
	return cmd
}

// buildPushRefspec maps a selected branch or tag to Git's source:destination syntax.
func buildPushRefspec(branch, tag string, deleteRemoteRef bool) (string, error) {
	if tag != "" {
		if branch != "" {
			return "", fmt.Errorf("%w [branch='%s', tag='%s']", ErrBranchAndTag, branch, tag)
		}
		tagRef := "refs/tags/" + tag
		if deleteRemoteRef {
			return ":" + tagRef, nil
		}
		return tagRef + ":" + tagRef, nil
	}
	if branch == "" {
		return "", fmt.Errorf("%w [branch='%s', tag='%s']", ErrMissingPushTarget, branch, tag)
	}

	branchRef := "refs/heads/" + branch
	if deleteRemoteRef {
		return ":" + branchRef, nil
	}
	return "HEAD:" + branchRef, nil
}

// githubHTTPSURL accepts https://, http://, ssh://, git:// and user@github.com:owner/repo.git remotes, then returns HTTPS.
func githubHTTPSURL(remoteURL string) (string, error) {
	var host string
	var repositoryPath string
	if _, _, hasScheme := strings.Cut(remoteURL, "://"); hasScheme {
		parsedURL, err := url.Parse(remoteURL)
		if err != nil {
			safeURL := safeOriginURL(remoteURL)
			var parseError *url.Error
			if errors.As(err, &parseError) {
				err = parseError.Err
			}
			return "", fmt.Errorf("%w [origin='%s']: url.Parse [reference='%s']: %w", ErrMalformedOriginURL, safeURL, safeURL, err)
		}
		switch strings.ToLower(parsedURL.Scheme) {
		case "https", "http", "ssh", "git":
		default:
			return "", fmt.Errorf("%w [scheme='%s']", ErrUnsupportedOriginScheme, parsedURL.Scheme)
		}
		if parsedURL.Opaque != "" {
			return "", fmt.Errorf("%w [origin='%s', reason='opaque URL']", ErrMalformedOriginURL, safeOriginURL(remoteURL))
		}
		if parsedURL.Host == "" || parsedURL.Hostname() == "" {
			return "", fmt.Errorf("%w [origin='%s', reason='missing host']", ErrMalformedOriginURL, safeOriginURL(remoteURL))
		}
		if parsedURL.RawQuery != "" || parsedURL.ForceQuery || parsedURL.Fragment != "" {
			return "", fmt.Errorf("%w [origin='%s', reason='query or fragment']", ErrInvalidRepositoryPath, safeOriginURL(remoteURL))
		}
		host = parsedURL.Hostname()
		repositoryPath = parsedURL.Path
	} else {
		colon := strings.Index(remoteURL, ":")
		if colon < 0 {
			return "", fmt.Errorf("%w [origin='%s']", ErrMalformedOriginURL, safeOriginURL(remoteURL))
		}
		authority := remoteURL[:colon]
		userInfoSeparator := strings.LastIndex(authority, "@")
		if userInfoSeparator < 0 || userInfoSeparator == len(authority)-1 {
			return "", fmt.Errorf("%w [origin='%s']", ErrMalformedOriginURL, safeOriginURL(remoteURL))
		}
		host = authority[userInfoSeparator+1:]
		repositoryPath = remoteURL[colon+1:]
	}

	if !strings.EqualFold(host, "github.com") {
		return "", fmt.Errorf("%w [host='%s']", ErrNonGitHubHost, host)
	}
	if strings.ContainsAny(repositoryPath, "?#") {
		return "", fmt.Errorf("%w [origin='%s']", ErrInvalidRepositoryPath, safeOriginURL(remoteURL))
	}

	repositoryPath = strings.Trim(repositoryPath, "/")
	pathParts := strings.Split(repositoryPath, "/")
	if len(pathParts) != 2 || pathParts[0] == "" || pathParts[1] == "" {
		return "", fmt.Errorf("%w [origin='%s', reason='expected owner/repository']", ErrInvalidRepositoryPath, safeOriginURL(remoteURL))
	}
	return "https://github.com/" + repositoryPath, nil
}

// safeOriginURL removes URL credentials and query data before an origin appears in an error.
func safeOriginURL(remoteURL string) string {
	if scheme, address, hasScheme := strings.Cut(remoteURL, "://"); hasScheme {
		authority, path, hasPath := strings.Cut(address, "/")
		if userInfoSeparator := strings.LastIndex(authority, "@"); userInfoSeparator >= 0 {
			authority = authority[userInfoSeparator+1:]
		}
		safeURL := authority
		if hasPath {
			safeURL += "/" + path
		}
		safeURL = scheme + "://" + safeURL
		if queryIndex := strings.IndexAny(safeURL, "?#"); queryIndex >= 0 {
			safeURL = safeURL[:queryIndex]
		}
		return safeURL
	}
	colon := strings.Index(remoteURL, ":")
	if colon >= 0 {
		if userInfoSeparator := strings.LastIndex(remoteURL[:colon], "@"); userInfoSeparator >= 0 {
			return remoteURL[userInfoSeparator+1:]
		}
	}
	return remoteURL
}

func buildPushArgs(pushURL, refspec string, forceWithLease bool) []string {
	const maximumPushArgumentCount = 4
	pushArgs := make([]string, 0, maximumPushArgumentCount)
	pushArgs = append(pushArgs, "push")
	if forceWithLease {
		pushArgs = append(pushArgs, "--force-with-lease")
	}
	return append(pushArgs, pushURL, refspec)
}

// buildPushEnvironment appends the GitHub credential helper and disables terminal prompts.
func buildPushEnvironment(environment []string, executablePath string) ([]string, error) {
	const credentialHelperConfigCount = 2
	const additionalPushEnvironmentVariableCount = 6
	maxConfigCount := int(^uint(0)>>1) - credentialHelperConfigCount
	pushEnvironment := make([]string, 0, len(environment)+additionalPushEnvironmentVariableCount)
	nextConfigIndex := 0
	for _, variable := range environment {
		key, value, _ := strings.Cut(variable, "=")
		if key == "GIT_CONFIG_COUNT" {
			count, err := strconv.Atoi(value)
			if err != nil {
				return nil, fmt.Errorf("strconv.Atoi [value='%s']: %w", value, err)
			}
			if count < 0 || count > maxConfigCount {
				return nil, fmt.Errorf("%w [value='%s']", ErrInvalidGitConfigCount, value)
			}
			if count > nextConfigIndex {
				nextConfigIndex = count
			}
			continue
		}
		if key == "GIT_TERMINAL_PROMPT" {
			continue
		}
		pushEnvironment = append(pushEnvironment, variable)
	}
	secondHelperConfigIndex := nextConfigIndex + 1
	helperKey := "credential.https://github.com.helper"
	pushEnvironment = append(pushEnvironment,
		"GIT_CONFIG_COUNT="+strconv.Itoa(secondHelperConfigIndex+1),
		"GIT_CONFIG_KEY_"+strconv.Itoa(nextConfigIndex)+"="+helperKey,
		"GIT_CONFIG_VALUE_"+strconv.Itoa(nextConfigIndex)+"=",
		"GIT_CONFIG_KEY_"+strconv.Itoa(secondHelperConfigIndex)+"="+helperKey,
		"GIT_CONFIG_VALUE_"+strconv.Itoa(secondHelperConfigIndex)+"=!"+shellQuote(executablePath)+" git-credentials",
		"GIT_TERMINAL_PROMPT=0",
	)
	return pushEnvironment, nil
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}
