package github

import "errors"

// ErrMergeCommitSHAUnavailable indicates a successful merge response omitted its commit SHA.
var ErrMergeCommitSHAUnavailable = errors.New("merge commit SHA is unavailable")

var (
	// ErrIssueNotFound indicates an issue number does not exist in the repository.
	ErrIssueNotFound = errors.New("issue not found")
	// ErrIssueTypeNotFound indicates no issue type matched the requested name.
	ErrIssueTypeNotFound = errors.New("issue type not found")
	// ErrMilestoneNotFound indicates no open milestone matched the requested value.
	ErrMilestoneNotFound = errors.New("open milestone not found")
	// ErrCreatedIssueResponseEmpty indicates GitHub omitted the created issue number or URL.
	ErrCreatedIssueResponseEmpty = errors.New("created issue response is incomplete")
	// ErrIssueCannotParentItself indicates the child and parent issue numbers are equal.
	ErrIssueCannotParentItself = errors.New("an issue cannot be its own parent")
)
