package pr

import "errors"

// Errors returned when a pull request cannot meet the guarded-merge policy.
var (
	ErrPullRequestNotOpen            = errors.New("PR is not open")
	ErrPullRequestHeadUnavailable    = errors.New("PR head is unavailable")
	ErrHeadMoved                     = errors.New("head moved")
	ErrAppAuthorUnavailable          = errors.New("cannot determine the app author")
	ErrAppAuthorEmpty                = errors.New("app author must not be empty")
	ErrPullRequestAuthorUnavailable  = errors.New("PR author is unavailable")
	ErrPullRequestAuthorMismatch     = errors.New("PR author does not match app")
	ErrOwnerHasNotApproved           = errors.New("owner has not approved")
	ErrChangesRequestedAfterApproval = errors.New("changes requested after approval")
	ErrRequiredCheckDidNotPass       = errors.New("did not pass")
	ErrRequiredCheckIncomplete       = errors.New("is not complete")
	ErrRequiredCheckTimedOut         = errors.New("timed out waiting for required check")
	ErrRequiredCheckUnknownState     = errors.New("unknown state for required check")
	ErrBaseBranchUnavailable         = errors.New("PR base branch is unavailable")
	ErrBasePrefixMismatch            = errors.New("base branch does not match prefix")
	ErrBasePrefixWhitespace          = errors.New("base prefix must not contain whitespace")
	ErrOwnerLoginEmpty               = errors.New("owner login must not be empty")
	ErrStackedPullRequest            = errors.New("stacked PR: merge the stack with gh stack merge after this check passes")
)
