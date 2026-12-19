package pr

import "time"

// PullRequest contains the fields needed to validate a squash merge.
type PullRequest struct {
	State      string
	HeadSHA    string
	Author     string
	BaseBranch string
}

// Review contains the fields needed to validate an approval.
type Review struct {
	Author      string
	State       string
	CommitSHA   string
	SubmittedAt time.Time
}

// CheckRun contains the fields needed to validate a required check.
type CheckRun struct {
	Name       string
	HeadSHA    string
	Status     string
	Conclusion string
}
