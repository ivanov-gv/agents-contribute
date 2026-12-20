package cmd

import "errors"

var (
	ErrInvalidPRNumber = errors.New("PR number must be a positive integer")
	ErrHeadSHARequired = errors.New("--sha is required")
	ErrInvalidHeadSHA  = errors.New("head SHA must contain 40 or 64 lowercase hexadecimal characters")
	// ErrEmptyTag marks a push request with an empty tag name.
	ErrEmptyTag = errors.New("push tag must not be empty")
	// ErrBranchAndTag marks a push request that selects both a branch and a tag.
	ErrBranchAndTag = errors.New("push cannot select both a branch and a tag")
	// ErrMissingPushTarget marks a push request that does not select a target.
	ErrMissingPushTarget = errors.New("push requires an explicit target")
	// ErrDetachedHEAD marks a push without a target while HEAD is detached.
	ErrDetachedHEAD = errors.New("push from detached HEAD requires an explicit branch or tag")
	// ErrUnsupportedOriginScheme marks an origin URL with a scheme not supported by GitHub.
	ErrUnsupportedOriginScheme = errors.New("origin URL uses an unsupported scheme")
	// ErrMalformedOriginURL marks an origin URL that cannot be parsed.
	ErrMalformedOriginURL = errors.New("origin URL is malformed")
	// ErrNonGitHubHost marks an origin URL that does not use github.com.
	ErrNonGitHubHost = errors.New("origin URL host is not github.com")
	// ErrInvalidRepositoryPath marks an origin URL without exactly an owner and repository path.
	ErrInvalidRepositoryPath = errors.New("origin URL has an invalid repository path")
	// ErrInvalidGitConfigCount marks an invalid inherited GIT_CONFIG_COUNT value.
	ErrInvalidGitConfigCount     = errors.New("inherited Git config count is invalid")
	ErrInvalidIssueNumber        = errors.New("issue number must be a positive integer")
	ErrIssueTitleRequired        = errors.New("--title is required")
	ErrIssueBodyRequired         = errors.New("exactly one of --body or --body-file is required")
	ErrIssueBodyBlank            = errors.New("issue body must not be empty or whitespace-only")
	ErrIssueBodySourcesExclusive = errors.New("--body and --body-file cannot be used together")
	ErrIssueTypeNameRequired     = errors.New("issue type name is required")
	ErrMilestoneNameRequired     = errors.New("milestone number or title is required")
	ErrDuplicateWatchPR          = errors.New("PR number was specified more than once")
	ErrTooManyWatchPRs           = errors.New("watch accepts at most 30 PRs")
	ErrInvalidWatchInterval      = errors.New("watch interval must be positive")
	ErrWatchPRStateMissing       = errors.New("PR state is missing")
	ErrWaitRunTimeout            = errors.New("workflow run wait timed out")
	ErrWorkflowRunFailed         = errors.New("workflow run failed")
	ErrInvalidWaitRunDuration    = errors.New("wait-run durations must be valid and interval must be positive")
	ErrGitHubUnreachable         = errors.New("GitHub API remained unreachable")
)
