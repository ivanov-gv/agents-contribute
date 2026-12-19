package pr

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"

	prmodel "github.com/ivanov-gv/contribute/internal/model/pr"
)

const (
	maxCheckWaitPolls = 60
	checkPollInterval = time.Minute
)

type mergeClient interface {
	ViewerLogin(context.Context) (string, error)
	PullRequest(context.Context, string, string, int) (prmodel.PullRequest, error)
	Reviews(context.Context, string, string, int) ([]prmodel.Review, error)
	CheckRuns(context.Context, string, string, string) ([]prmodel.CheckRun, error)
	HasStack(context.Context, string, string, int) (bool, error)
	Merge(context.Context, string, string, int, string) (string, error)
}

// MergeOptions controls the checks required before a squash merge.
type MergeOptions struct {
	HeadSHA    string
	Check      string
	Owner      string
	Author     string
	BasePrefix string
	Wait       bool
	CheckOnly  bool
}

// MergeResult contains output to report after merge validation.
type MergeResult struct {
	MergeSHA string
	Warning  string
	Note     string
}

// MergeService validates pull request policy and performs guarded squash merges.
type MergeService struct {
	client mergeClient
	owner  string
	repo   string
}

// NewMergeService creates a service for guarded pull request merges.
func NewMergeService(client mergeClient, owner, repo string) *MergeService {
	return &MergeService{client: client, owner: owner, repo: repo}
}

// Merge validates each required condition in order, then either checks only or squash-merges.
func (s *MergeService) Merge(ctx context.Context, number int, options MergeOptions) (MergeResult, error) {
	result := MergeResult{}
	if options.Owner == "" {
		options.Owner = s.owner
	}
	if strings.IndexFunc(options.BasePrefix, unicode.IsSpace) >= 0 {
		return result, fmt.Errorf("%w", ErrBasePrefixWhitespace)
	}
	if options.Owner == "" {
		return result, fmt.Errorf("%w", ErrOwnerLoginEmpty)
	}
	if options.Check == "" {
		result.Warning = "warning: no required check; merging without CI"
	}

	var pollCount int
	for {
		// Re-fetch the PR on every poll so a changed head or review cannot use stale approval.
		pullRequest, err := s.client.PullRequest(ctx, s.owner, s.repo, number)
		if err != nil {
			return result, fmt.Errorf("s.client.PullRequest [owner='%s' repo='%s' number=%d]: %w", s.owner, s.repo, number, err)
		}
		if pullRequest.State != "open" {
			return result, fmt.Errorf("%w", ErrPullRequestNotOpen)
		}
		if pullRequest.HeadSHA == "" {
			return result, fmt.Errorf("%w", ErrPullRequestHeadUnavailable)
		}
		if pullRequest.HeadSHA != options.HeadSHA {
			return result, fmt.Errorf("%w", ErrHeadMoved)
		}

		// Verify the app author and the owner's latest approval on this head.
		if err := s.validateAuthor(ctx, pullRequest.Author, options.Author); err != nil {
			return result, fmt.Errorf("s.validateAuthor [actualAuthor='%s' expectedAuthor='%s']: %w", pullRequest.Author, options.Author, err)
		}
		if err := s.validateApproval(ctx, number, pullRequest.HeadSHA, options.Owner); err != nil {
			return result, fmt.Errorf("s.validateApproval [number=%d headSHA='%s' owner='%s']: %w", number, pullRequest.HeadSHA, options.Owner, err)
		}

		// Wait only for this check; restart at the PR fetch after each interval.
		if options.Check != "" {
			state, err := s.requiredCheckState(ctx, pullRequest.HeadSHA, options.Check)
			if err != nil {
				return result, fmt.Errorf("s.requiredCheckState [headSHA='%s' checkName='%s']: %w", pullRequest.HeadSHA, options.Check, err)
			}
			switch state {
			case checkPassed:
			case checkFailed:
				return result, fmt.Errorf("required check %s %w", options.Check, ErrRequiredCheckDidNotPass)
			case checkPending:
				if !options.Wait {
					return result, fmt.Errorf("required check %s %w", options.Check, ErrRequiredCheckIncomplete)
				}
				if pollCount >= maxCheckWaitPolls {
					return result, fmt.Errorf("%w %s", ErrRequiredCheckTimedOut, options.Check)
				}
				if err := waitForCheck(ctx, options.Check); err != nil {
					return result, fmt.Errorf("waitForCheck [checkName='%s']: %w", options.Check, err)
				}
				pollCount++
				continue
			default:
				return result, fmt.Errorf("%w %s", ErrRequiredCheckUnknownState, options.Check)
			}
		}

		// Validate the target branch and avoid directly merging stack members.
		if pullRequest.BaseBranch == "" {
			return result, fmt.Errorf("%w", ErrBaseBranchUnavailable)
		}
		if options.BasePrefix != "" && !strings.HasPrefix(pullRequest.BaseBranch, options.BasePrefix) {
			return result, fmt.Errorf("%w", ErrBasePrefixMismatch)
		}

		stacked, err := s.client.HasStack(ctx, s.owner, s.repo, number)
		if err != nil {
			return result, fmt.Errorf("s.client.HasStack [owner='%s' repo='%s' number=%d]: %w", s.owner, s.repo, number, err)
		}
		if stacked {
			if !options.CheckOnly {
				return result, fmt.Errorf("%w", ErrStackedPullRequest)
			}
			result.Note = "note: stacked PR; check-only passed without merging"
		}
		if options.CheckOnly {
			return result, nil
		}

		// GitHub enforces the expected head again as part of the merge request.
		result.MergeSHA, err = s.client.Merge(ctx, s.owner, s.repo, number, options.HeadSHA)
		if err != nil {
			return result, fmt.Errorf("s.client.Merge [owner='%s' repo='%s' number=%d sha='%s']: %w", s.owner, s.repo, number, options.HeadSHA, err)
		}
		return result, nil
	}
}

func (s *MergeService) validateAuthor(ctx context.Context, actualAuthor, expectedAuthor string) error {
	if actualAuthor == "" {
		return fmt.Errorf("%w", ErrPullRequestAuthorUnavailable)
	}
	if expectedAuthor == "" {
		var err error
		expectedAuthor, err = s.client.ViewerLogin(ctx)
		if err != nil {
			return fmt.Errorf("s.client.ViewerLogin: %w", err)
		}
		if expectedAuthor == "" {
			return fmt.Errorf("%w", ErrAppAuthorUnavailable)
		}
	}
	expectedAppSlug := appSlug(expectedAuthor)
	if expectedAppSlug == "" {
		return fmt.Errorf("%w", ErrAppAuthorEmpty)
	}
	if actualAuthor != "app/"+expectedAppSlug && actualAuthor != expectedAppSlug+"[bot]" {
		return fmt.Errorf("%w", ErrPullRequestAuthorMismatch)
	}
	return nil
}

func (s *MergeService) validateApproval(ctx context.Context, number int, headSHA, owner string) error {
	reviews, err := s.client.Reviews(ctx, s.owner, s.repo, number)
	if err != nil {
		return fmt.Errorf("s.client.Reviews [owner='%s' repo='%s' number=%d]: %w", s.owner, s.repo, number, err)
	}

	var lastOwnerReview prmodel.Review
	hasOwnerReview := false
	for _, review := range reviews {
		if review.Author == owner && review.State != "COMMENTED" &&
			(!hasOwnerReview || !review.SubmittedAt.Before(lastOwnerReview.SubmittedAt)) {
			lastOwnerReview = review
			hasOwnerReview = true
		}
	}
	if !hasOwnerReview || lastOwnerReview.State != "APPROVED" || lastOwnerReview.CommitSHA != headSHA {
		return fmt.Errorf("%w", ErrOwnerHasNotApproved)
	}
	for _, review := range reviews {
		if review.State == "CHANGES_REQUESTED" && review.SubmittedAt.After(lastOwnerReview.SubmittedAt) {
			return fmt.Errorf("%w", ErrChangesRequestedAfterApproval)
		}
	}
	return nil
}

type checkState int

const (
	checkUnknown checkState = iota
	checkPending
	checkPassed
	checkFailed
)

func (s *MergeService) requiredCheckState(ctx context.Context, headSHA, checkName string) (checkState, error) {
	checkRuns, err := s.client.CheckRuns(ctx, s.owner, s.repo, headSHA)
	if err != nil {
		return checkUnknown, fmt.Errorf("s.client.CheckRuns [owner='%s' repo='%s' ref='%s']: %w", s.owner, s.repo, headSHA, err)
	}
	for _, checkRun := range checkRuns {
		if checkRun.Name != checkName || checkRun.HeadSHA != headSHA {
			continue
		}
		switch strings.ToLower(checkRun.Status) {
		case "completed":
			if strings.EqualFold(checkRun.Conclusion, "success") {
				return checkPassed, nil
			}
			return checkFailed, nil
		case "queued", "pending", "in_progress", "waiting", "requested":
			return checkPending, nil
		default:
			return checkUnknown, nil
		}
	}
	return checkPending, nil
}

func appSlug(author string) string {
	return strings.TrimSuffix(strings.TrimPrefix(author, "app/"), "[bot]")
}

func waitForCheck(ctx context.Context, checkName string) error {
	timer := time.NewTimer(checkPollInterval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return fmt.Errorf("waiting for required check %s: %w", checkName, ctx.Err())
	case <-timer.C:
		return nil
	}
}
