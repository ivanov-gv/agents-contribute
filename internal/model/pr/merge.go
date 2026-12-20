package pr

import "time"

const (
	PullRequestStateOpen        string = "open"
	ReviewStateApproved         string = "APPROVED"
	ReviewStateChangesRequested string = "CHANGES_REQUESTED"
	ReviewStateCommented        string = "COMMENTED"
	CheckRunStatusCompleted     string = "completed"
	CheckRunConclusionSuccess   string = "success"
)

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

// AppID identifies the GitHub App that created a check run.
type AppID int64

// CheckRun contains the fields needed to validate a required check.
type CheckRun struct {
	Name       string
	HeadSHA    string
	Status     string
	Conclusion string
	AppID      AppID
	AppSlug    string
}
