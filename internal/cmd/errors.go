package cmd

import "errors"

var (
	ErrInvalidPRNumber           = errors.New("PR number must be a positive integer")
	ErrHeadSHARequired           = errors.New("--sha is required")
	ErrInvalidHeadSHA            = errors.New("head SHA must contain 7 to 64 hexadecimal characters")
	ErrInvalidIssueNumber        = errors.New("issue number must be a positive integer")
	ErrIssueTitleRequired        = errors.New("--title is required")
	ErrIssueBodyRequired         = errors.New("exactly one of --body or --body-file is required")
	ErrIssueBodyBlank            = errors.New("issue body must not be empty or whitespace-only")
	ErrIssueBodySourcesExclusive = errors.New("--body and --body-file cannot be used together")
	ErrIssueTypeNameRequired     = errors.New("issue type name is required")
	ErrMilestoneNameRequired     = errors.New("milestone number or title is required")
)
