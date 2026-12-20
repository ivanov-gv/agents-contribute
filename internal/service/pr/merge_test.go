package pr

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	prmodel "github.com/ivanov-gv/contribute/internal/model/pr"
)

const mergeTestHeadSHA = "abcdef1234567890abcdef1234567890abcdef12"

type mergeClientFake struct {
	pullRequest       prmodel.PullRequest
	viewerLogin       string
	reviews           []prmodel.Review
	checkRuns         []prmodel.CheckRun
	checkRunResponses [][]prmodel.CheckRun
	checkRunCalls     int
	checkRunObserved  chan struct{}
	stacked           bool
	mergeSHA          string
	mergeCalls        int
}

func (f *mergeClientFake) ViewerLogin(context.Context) (string, error) {
	return f.viewerLogin, nil
}

func (f *mergeClientFake) PullRequest(context.Context, string, string, int) (prmodel.PullRequest, error) {
	return f.pullRequest, nil
}

func (f *mergeClientFake) Reviews(context.Context, string, string, int) ([]prmodel.Review, error) {
	return f.reviews, nil
}

func (f *mergeClientFake) CheckRuns(context.Context, string, string, string) ([]prmodel.CheckRun, error) {
	if f.checkRunObserved != nil {
		select {
		case f.checkRunObserved <- struct{}{}:
		default:
		}
	}
	if len(f.checkRunResponses) == 0 {
		return f.checkRuns, nil
	}
	responseIndex := min(f.checkRunCalls, len(f.checkRunResponses)-1)
	f.checkRunCalls++
	return f.checkRunResponses[responseIndex], nil
}

func (f *mergeClientFake) HasStack(context.Context, string, string, int) (bool, error) {
	return f.stacked, nil
}

func (f *mergeClientFake) Merge(context.Context, string, string, int, string) (string, error) {
	f.mergeCalls++
	return f.mergeSHA, nil
}

func TestMergeService_RefusesPolicyViolations(t *testing.T) {
	tests := []struct {
		name             string
		configure        func(*mergeClientFake, *MergeOptions)
		configureService func(*MergeService)
		wantError        error
		wantValues       []string
	}{
		{
			name: "owner login is empty",
			configureService: func(service *MergeService) {
				service.owner = ""
			},
			wantError: ErrOwnerLoginEmpty,
		},
		{
			name: "base prefix contains whitespace",
			configure: func(_ *mergeClientFake, options *MergeOptions) {
				options.BasePrefix = "release branch/"
			},
			wantError: ErrBasePrefixWhitespace,
		},
		{
			name: "PR is not open",
			configure: func(client *mergeClientFake, _ *MergeOptions) {
				client.pullRequest.State = "closed"
			},
			wantError:  ErrPullRequestNotOpen,
			wantValues: []string{"state='closed'"},
		},
		{
			name: "PR head is unavailable",
			configure: func(client *mergeClientFake, _ *MergeOptions) {
				client.pullRequest.HeadSHA = ""
			},
			wantError: ErrPullRequestHeadUnavailable,
		},
		{
			name: "PR author is unavailable",
			configure: func(client *mergeClientFake, _ *MergeOptions) {
				client.pullRequest.Author = ""
			},
			wantError: ErrPullRequestAuthorUnavailable,
		},
		{
			name: "app author is unavailable",
			configure: func(client *mergeClientFake, _ *MergeOptions) {
				client.viewerLogin = ""
			},
			wantError: ErrAppAuthorUnavailable,
		},
		{
			name: "app author is empty",
			configure: func(client *mergeClientFake, _ *MergeOptions) {
				client.viewerLogin = "app/"
			},
			wantError: ErrAppAuthorEmpty,
		},
		{
			name: "head moved",
			configure: func(client *mergeClientFake, _ *MergeOptions) {
				client.pullRequest.HeadSHA = "fedcba0987654321fedcba0987654321fedcba09"
			},
			wantError:  ErrHeadMoved,
			wantValues: []string{"actualSHA='fedcba0'", "expectedSHA='abcdef1'"},
		},
		{
			name: "author mismatch",
			configure: func(client *mergeClientFake, options *MergeOptions) {
				client.pullRequest.Author = "other[bot]"
				options.Author = "expected"
			},
			wantError:  ErrPullRequestAuthorMismatch,
			wantValues: []string{"actualAuthor='other[bot]'", "expectedAuthor='expected'"},
		},
		{
			name: "owner has not approved",
			configure: func(client *mergeClientFake, _ *MergeOptions) {
				client.reviews = nil
			},
			wantError: ErrOwnerHasNotApproved,
		},
		{
			name: "changes requested after approval in list order",
			configure: func(client *mergeClientFake, _ *MergeOptions) {
				approvalTime := time.Date(2026, time.March, 10, 12, 0, 0, 0, time.UTC)
				client.reviews = []prmodel.Review{
					{Author: "owner", State: "APPROVED", CommitSHA: mergeTestHeadSHA, SubmittedAt: approvalTime},
					{Author: "reviewer", State: "CHANGES_REQUESTED", CommitSHA: mergeTestHeadSHA, SubmittedAt: approvalTime},
				}
			},
			wantError: ErrChangesRequestedAfterApproval,
		},
		{
			name: "required check failed",
			configure: func(client *mergeClientFake, _ *MergeOptions) {
				client.checkRuns = []prmodel.CheckRun{{
					Name: "CI gate", HeadSHA: mergeTestHeadSHA, Status: "completed", Conclusion: "failure",
				}}
			},
			wantError: ErrRequiredCheckDidNotPass,
		},
		{
			name: "required check incomplete",
			configure: func(client *mergeClientFake, _ *MergeOptions) {
				client.checkRuns = []prmodel.CheckRun{{
					Name: "CI gate", HeadSHA: mergeTestHeadSHA, Status: "in_progress",
				}}
			},
			wantError: ErrRequiredCheckIncomplete,
		},
		{
			name: "required check is missing",
			configure: func(client *mergeClientFake, _ *MergeOptions) {
				client.checkRuns = nil
			},
			wantError: ErrRequiredCheckIncomplete,
		},
		{
			name: "base branch unavailable",
			configure: func(client *mergeClientFake, _ *MergeOptions) {
				client.pullRequest.BaseBranch = ""
			},
			wantError: ErrBaseBranchUnavailable,
		},
		{
			name: "base prefix mismatch",
			configure: func(_ *mergeClientFake, options *MergeOptions) {
				options.BasePrefix = "release/"
			},
			wantError:  ErrBasePrefixMismatch,
			wantValues: []string{"branch='main'", "prefix='release/'"},
		},
		{
			name: "stacked PR",
			configure: func(client *mergeClientFake, _ *MergeOptions) {
				client.stacked = true
			},
			wantError:  ErrStackedPullRequest,
			wantValues: []string{"number=42"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			service, client := newMergeServiceTestFixture()
			options := MergeOptions{HeadSHA: mergeTestHeadSHA, Check: "CI gate"}
			if test.configureService != nil {
				test.configureService(service)
			}
			if test.configure != nil {
				test.configure(client, &options)
			}

			result, err := service.Merge(context.Background(), 42, options)

			require.ErrorIs(t, err, test.wantError)
			for _, value := range test.wantValues {
				assert.Contains(t, err.Error(), value)
			}
			assert.Zero(t, client.mergeCalls)
			assert.Empty(t, result.Warning)
		})
	}
}

func TestMergeService_MergesApprovedPullRequest(t *testing.T) {
	service, client := newMergeServiceTestFixture()
	result, err := service.Merge(context.Background(), 42, MergeOptions{HeadSHA: mergeTestHeadSHA, Check: "CI gate"})

	require.NoError(t, err)
	assert.Equal(t, "merge-sha", result.MergeSHA)
	assert.Equal(t, 1, client.mergeCalls)
}

func TestMergeService_WaitsForRequiredCheck(t *testing.T) {
	tests := []struct {
		name           string
		checkResponses [][]prmodel.CheckRun
		wantError      error
		wantMerge      bool
	}{
		{
			name: "pending then success",
			checkResponses: [][]prmodel.CheckRun{
				{{Name: "CI gate", HeadSHA: mergeTestHeadSHA, Status: "queued"}},
				{{Name: "CI gate", HeadSHA: mergeTestHeadSHA, Status: "completed", Conclusion: "success"}},
			},
			wantMerge: true,
		},
		{
			name: "pending then failure",
			checkResponses: [][]prmodel.CheckRun{
				{{Name: "CI gate", HeadSHA: mergeTestHeadSHA, Status: "pending"}},
				{{Name: "CI gate", HeadSHA: mergeTestHeadSHA, Status: "completed", Conclusion: "failure"}},
			},
			wantError: ErrRequiredCheckDidNotPass,
		},
		{
			name: "pending until timeout",
			checkResponses: [][]prmodel.CheckRun{
				{{Name: "CI gate", HeadSHA: mergeTestHeadSHA, Status: "queued"}},
			},
			wantError: ErrRequiredCheckTimedOut,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			service, client := newMergeServiceTestFixture()
			service.pollInterval = time.Nanosecond
			client.checkRunResponses = test.checkResponses

			_, err := service.Merge(context.Background(), 42, MergeOptions{
				HeadSHA: mergeTestHeadSHA,
				Check:   "CI gate",
				Wait:    true,
			})

			if test.wantError != nil {
				require.ErrorIs(t, err, test.wantError)
				assert.Zero(t, client.mergeCalls)
				return
			}
			require.NoError(t, err)
			assert.True(t, test.wantMerge)
			assert.Equal(t, 2, client.checkRunCalls)
			assert.Equal(t, 1, client.mergeCalls)
		})
	}
}

func TestMergeService_WaitStopsOnContextCancellation(t *testing.T) {
	service, client := newMergeServiceTestFixture()
	service.pollInterval = time.Hour
	client.checkRuns = []prmodel.CheckRun{{Name: "CI gate", HeadSHA: mergeTestHeadSHA, Status: "queued"}}
	client.checkRunObserved = make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := service.Merge(ctx, 42, MergeOptions{HeadSHA: mergeTestHeadSHA, Check: "CI gate", Wait: true})
		result <- err
	}()
	select {
	case <-client.checkRunObserved:
		cancel()
	case <-time.After(time.Second):
		cancel()
		require.FailNow(t, "timed out waiting for the required check lookup")
	}

	select {
	case err := <-result:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(time.Second):
		require.FailNow(t, "merge did not stop after context cancellation")
	}

	assert.Zero(t, client.mergeCalls)
}

func TestMergeService_UsesCaseInsensitiveLogins(t *testing.T) {
	service, client := newMergeServiceTestFixture()
	client.reviews[0].Author = "alice"
	options := MergeOptions{HeadSHA: mergeTestHeadSHA, Check: "CI gate", Owner: "Alice", Author: "ALICE"}
	client.pullRequest.Author = "alice[bot]"

	_, err := service.Merge(context.Background(), 42, options)

	require.NoError(t, err)
	assert.Equal(t, 1, client.mergeCalls)
}

func newMergeServiceTestFixture() (*MergeService, *mergeClientFake) {
	client := &mergeClientFake{
		pullRequest: prmodel.PullRequest{State: "open", HeadSHA: mergeTestHeadSHA, Author: "app/x", BaseBranch: "main"},
		viewerLogin: "x[bot]",
		reviews: []prmodel.Review{{
			Author: "owner", State: "APPROVED", CommitSHA: mergeTestHeadSHA,
			SubmittedAt: time.Date(2026, time.March, 10, 12, 0, 0, 0, time.UTC),
		}},
		checkRuns: []prmodel.CheckRun{{
			Name: "CI gate", HeadSHA: mergeTestHeadSHA, Status: "completed", Conclusion: "success",
		}},
		mergeSHA: "merge-sha",
	}
	service := NewMergeService(client, "owner", "repo")
	service.pollInterval = time.Millisecond
	return service, client
}

func TestMergeService_NoRequiredCheckWarningFollowsValidation(t *testing.T) {
	service, client := newMergeServiceTestFixture()
	client.stacked = true

	result, err := service.Merge(context.Background(), 42, MergeOptions{HeadSHA: mergeTestHeadSHA, Check: ""})

	require.ErrorIs(t, err, ErrStackedPullRequest)
	assert.Empty(t, result.Warning)
	assert.Contains(t, err.Error(), "number=42")
}
