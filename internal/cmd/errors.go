package cmd

import "errors"

var (
	ErrInvalidPRNumber           = errors.New("PR number must be a positive integer")
	ErrHeadSHARequired           = errors.New("--sha is required")
	ErrInvalidHeadSHA            = errors.New("head SHA must contain 7 to 64 hexadecimal characters")
	ErrInvalidIssueNumber        = errors.New("issue number must be a positive integer")
	ErrIssueTitleRequired        = errors.New("--title is required")
	ErrIssueBodyRequired         = errors.New("exactly one of --body or --body-file is required")
	ErrIssueBodySourcesExclusive = errors.New("--body and --body-file cannot be used together")
	ErrIssueTypeNameRequired     = errors.New("issue type name is required")
	ErrMilestoneNameRequired     = errors.New("milestone number or title is required")
	ErrDuplicateWatchPR          = errors.New("PR number was specified more than once")
	ErrTooManyWatchPRs           = errors.New("watch accepts at most 30 PRs")
	ErrInvalidWatchInterval      = errors.New("watch interval must be positive")
	ErrWatchPRStateMissing       = errors.New("PR state is missing")
	ErrWatchEventLimit           = errors.New("watch event memory limit reached")
	ErrWaitRunTimeout            = errors.New("workflow run wait timed out")
	ErrWorkflowRunFailed         = errors.New("workflow run failed")
	ErrInvalidWaitRunDuration    = errors.New("wait-run durations must be valid and interval must be positive")
)
