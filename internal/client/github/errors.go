package github

import "errors"

// ErrMergeNotConfirmed indicates GitHub did not confirm that the pull request was merged.
var ErrMergeNotConfirmed = errors.New("GitHub did not confirm the merge")
