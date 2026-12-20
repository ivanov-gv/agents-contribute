package github

import "errors"

// ErrMergeNotConfirmed indicates GitHub did not confirm that the pull request was merged.
var ErrMergeNotConfirmed = errors.New("GitHub did not confirm the merge")

var (
	// ErrIssueNotFound indicates an issue number does not exist in the repository.
	ErrIssueNotFound = errors.New("issue not found")
	// ErrIssueNumberOutOfRange indicates an issue number cannot be represented by GraphQL's Int type.
	ErrIssueNumberOutOfRange = errors.New("issue number is outside GraphQL's signed 32-bit range")
	// ErrIssueTypeNotFound indicates no issue type matched the requested name.
	ErrIssueTypeNotFound = errors.New("issue type not found")
	// ErrMilestoneNotFound indicates no open milestone matched the requested value.
	ErrMilestoneNotFound = errors.New("open milestone not found")
	// ErrCreatedIssueResponseEmpty indicates GitHub omitted the created issue number or URL.
	ErrCreatedIssueResponseEmpty = errors.New("created issue response is incomplete")
	// ErrIssueCannotParentItself indicates the child and parent issue numbers are equal.
	ErrIssueCannotParentItself = errors.New("an issue cannot be its own parent")
)
