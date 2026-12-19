package github

import "errors"

// ErrMergeCommitSHAUnavailable indicates a successful merge response omitted its commit SHA.
var ErrMergeCommitSHAUnavailable = errors.New("merge commit SHA is unavailable")
