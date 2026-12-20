package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	prmodel "github.com/ivanov-gv/contribute/internal/model/pr"
	workflowmodel "github.com/ivanov-gv/contribute/internal/model/workflow"
	"github.com/ivanov-gv/contribute/internal/service/comment"
	prservice "github.com/ivanov-gv/contribute/internal/service/pr"
)

const (
	watchTestHeadSHA        = "c61413ab43068238c99bb5dec73a66469e4a64ae"
	watchTestFirstOldSHA    = "902f9b682cd5ec6011bdc9a17d137857d906b463"
	watchTestSecondOldSHA   = "b21f6c9000000000000000000000000000000000"
	watchTestFirstOldShort  = "902f9b6"
	watchTestSecondOldShort = "b21f6c9"
)

// watchRESTReview builds a review from the REST fields the watch poller maps:
// id, user.login, state, commit_id and submitted_at.
func watchRESTReview(id int64, author, state, commitID, submittedAt string) comment.Review {
	return comment.Review{
		DatabaseID: id,
		Author:     author,
		State:      state,
		CommitID:   commitID,
		CreatedAt:  submittedAt,
	}
}

func watchTestPR48Reviews() []comment.Review {
	return []comment.Review{
		watchRESTReview(6426150503, "ivanov-gv", "APPROVED", watchTestFirstOldSHA, "2026-12-19T20:19:32Z"),
		watchRESTReview(6426270198, "ivanov-gv", "APPROVED", watchTestFirstOldSHA, "2026-12-19T20:49:37Z"),
		watchRESTReview(6428569485, "ivanov-gv", "APPROVED", watchTestHeadSHA, "2026-12-20T05:41:43Z"),
	}
}

func TestWatchCmd_HasCheckFlag(t *testing.T) {
	checkFlag := (&app{}).newWatchCmd().Flags().Lookup("check")
	require.NotNil(t, checkFlag)
	assert.Equal(t, "CI gate", checkFlag.DefValue)
}

func TestWaitRunCommand_Help(t *testing.T) {
	command := (&app{}).newWaitRunCmd()
	command.SetArgs([]string{"--help"})
	var output bytes.Buffer
	command.SetOut(&output)
	require.NoError(t, command.Execute())
	assert.Contains(t, output.String(), "--sha")
}

func TestParseWatchPRNumbers(t *testing.T) {
	t.Run("combines the flag and positional numbers", func(t *testing.T) {
		got, err := parseWatchPRNumbers([]string{"42", "43"}, 41)
		require.NoError(t, err)
		assert.Equal(t, []int{41, 42, 43}, got)
	})

	t.Run("rejects invalid and duplicate numbers", func(t *testing.T) {
		for _, testCase := range []struct {
			name      string
			arguments []string
			flagPR    int
			expected  error
		}{
			{name: "zero", arguments: []string{"0"}, expected: ErrInvalidPRNumber},
			{name: "leading zero", arguments: []string{"042"}, expected: ErrInvalidPRNumber},
			{name: "duplicate", arguments: []string{"42"}, flagPR: 42, expected: ErrDuplicateWatchPR},
		} {
			t.Run(testCase.name, func(t *testing.T) {
				_, err := parseWatchPRNumbers(testCase.arguments, testCase.flagPR)
				assert.ErrorIs(t, err, testCase.expected)
			})
		}
	})
}

func TestWatchCheckResult(t *testing.T) {
	t.Run("reports required check status and failed checks for current head", func(t *testing.T) {
		checkRuns := []prmodel.CheckRun{
			{Name: "CI gate", HeadSHA: "current", Status: "completed", Conclusion: "success"},
			{Name: "lint", HeadSHA: "current", Status: "completed", Conclusion: "failure"},
			{Name: "old failure", HeadSHA: "previous", Status: "completed", Conclusion: "failure"},
		}
		result, failures := watchCheckResult(checkRuns, "current", "CI gate")
		assert.Equal(t, watchCheckPass, result)
		assert.Equal(t, []string{"lint"}, failures)
	})

	t.Run("reports a missing and a pending required check", func(t *testing.T) {
		checkRuns := []prmodel.CheckRun{{Name: "CI gate", HeadSHA: "current", Status: "in_progress"}}
		result, _ := watchCheckResult(checkRuns, "current", "CI gate")
		assert.Equal(t, watchCheckPending, result)
		result, _ = watchCheckResult(checkRuns, "current", "other")
		assert.Equal(t, watchCheckNone, result)
	})

	t.Run("treats skipped and neutral conclusions as passing", func(t *testing.T) {
		checkRuns := []prmodel.CheckRun{
			{Name: "CI gate", HeadSHA: "current", Status: "completed", Conclusion: "skipped"},
			{Name: "docs", HeadSHA: "current", Status: "completed", Conclusion: "neutral"},
		}
		result, failures := watchCheckResult(checkRuns, "current", "CI gate")
		assert.Equal(t, watchCheckPass, result)
		assert.Empty(t, failures)
	})
}

func TestWatchReviewDecision(t *testing.T) {
	reviews := []comment.Review{
		{DatabaseID: 1, Author: "alice", State: "APPROVED", CreatedAt: "2026-01-01T00:00:00Z"},
		{DatabaseID: 2, Author: "alice", State: "COMMENTED", CreatedAt: "2026-01-02T00:00:00Z"},
		{DatabaseID: 3, Author: "bob", State: "APPROVED", CreatedAt: "2026-01-01T00:00:00Z"},
		{DatabaseID: 4, Author: "carol", State: "PENDING", CreatedAt: "2026-01-03T00:00:00Z"},
	}
	assert.Equal(t, "APPROVED", watchReviewDecision(reviews))
	reviews = append(reviews, comment.Review{DatabaseID: 5, Author: "alice", State: "CHANGES_REQUESTED", CreatedAt: "2026-01-03T00:00:00Z"})
	assert.Equal(t, "CHANGES_REQUESTED", watchReviewDecision(reviews))
	assert.Equal(t, "none", watchReviewDecision([]comment.Review{{Author: "alice", State: "PENDING"}}))
	assert.Equal(t, "APPROVED", watchReviewDecision([]comment.Review{
		{DatabaseID: 6, Author: "alice", State: "APPROVED", CreatedAt: "2026-01-01T00:00:00Z"},
		{DatabaseID: 7, Author: "alice", State: "COMMENTED", CreatedAt: "2026-01-02T00:00:00Z"},
	}))
}

func TestWatchReviewDisplay(t *testing.T) {
	t.Run("fixture commit SHAs are full length", func(t *testing.T) {
		assert.Len(t, watchTestHeadSHA, 40)
		assert.Len(t, watchTestFirstOldSHA, 40)
		assert.Len(t, watchTestSecondOldSHA, 40)
	})

	t.Run("approval at head shows plain decision", func(t *testing.T) {
		reviews := []comment.Review{
			watchRESTReview(201, "alice", "APPROVED", watchTestHeadSHA, "2026-03-10T12:01:00Z"),
		}
		assert.Equal(t, "APPROVED", watchReviewDisplay("", reviews, watchTestHeadSHA))
	})

	t.Run("approval on an older commit shows commit", func(t *testing.T) {
		reviews := []comment.Review{
			watchRESTReview(201, "alice", "APPROVED", watchTestFirstOldSHA, "2026-03-10T12:01:00Z"),
		}
		assert.Equal(t, "APPROVED@"+watchTestFirstOldShort, watchReviewDisplay("", reviews, watchTestHeadSHA))
	})

	t.Run("changes requested on an older commit shows commit", func(t *testing.T) {
		reviews := []comment.Review{
			watchRESTReview(201, "alice", "CHANGES_REQUESTED", watchTestFirstOldSHA, "2026-03-10T12:01:00Z"),
		}
		assert.Equal(t, "CHANGES_REQUESTED@"+watchTestFirstOldShort, watchReviewDisplay("", reviews, watchTestHeadSHA))
	})

	t.Run("github changes requested on an older commit shows commit", func(t *testing.T) {
		reviews := []comment.Review{
			watchRESTReview(201, "alice", "CHANGES_REQUESTED", watchTestFirstOldSHA, "2026-03-10T12:01:00Z"),
		}
		assert.Equal(t, "CHANGES_REQUESTED@"+watchTestFirstOldShort, watchReviewDisplay("CHANGES_REQUESTED", reviews, watchTestHeadSHA))
	})

	t.Run("github approval with no approval on head shows commit", func(t *testing.T) {
		reviews := []comment.Review{
			watchRESTReview(201, "alice", "APPROVED", watchTestFirstOldSHA, "2026-03-10T12:01:00Z"),
		}
		assert.Equal(t, "APPROVED@"+watchTestFirstOldShort, watchReviewDisplay("APPROVED", reviews, watchTestHeadSHA))
	})

	t.Run("approval at old commit followed by approval at head shows plain decision", func(t *testing.T) {
		reviews := []comment.Review{
			watchRESTReview(201, "alice", "APPROVED", watchTestFirstOldSHA, "2026-03-10T12:01:00Z"),
			watchRESTReview(202, "alice", "APPROVED", watchTestHeadSHA, "2026-03-10T12:05:00Z"),
		}
		assert.Equal(t, "APPROVED", watchReviewDisplay("", reviews, watchTestHeadSHA))
		assert.Equal(t, "APPROVED", watchReviewDisplay("APPROVED", reviews, watchTestHeadSHA))
	})

	t.Run("real PR 48 reviews use the approval at the current head", func(t *testing.T) {
		assert.Equal(t, "APPROVED", watchReviewDisplay("APPROVED", watchTestPR48Reviews(), watchTestHeadSHA))
	})

	t.Run("head approval from another reviewer remains current despite an older approval", func(t *testing.T) {
		reviews := []comment.Review{
			watchRESTReview(201, "alice", "APPROVED", watchTestFirstOldSHA, "2026-03-10T12:01:00Z"),
			watchRESTReview(202, "bob", "APPROVED", watchTestHeadSHA, "2026-03-10T12:05:00Z"),
		}
		assert.Equal(t, "APPROVED", watchReviewDisplay("APPROVED", reviews, watchTestHeadSHA))
	})

	t.Run("head approval remains current despite a newer stale approval", func(t *testing.T) {
		reviews := []comment.Review{
			watchRESTReview(203, "bob", "APPROVED", watchTestHeadSHA, "2026-03-10T12:05:00Z"),
			watchRESTReview(204, "alice", "APPROVED", watchTestFirstOldSHA, "2026-03-10T12:10:00Z"),
		}
		assert.Equal(t, "APPROVED", watchReviewDisplay("", reviews, watchTestHeadSHA))
		assert.Equal(t, "APPROVED", watchReviewDisplay("APPROVED", reviews, watchTestHeadSHA))
	})

	t.Run("changes requested by another reviewer on an older commit is qualified", func(t *testing.T) {
		reviews := []comment.Review{
			watchRESTReview(201, "alice", "APPROVED", watchTestHeadSHA, "2026-03-10T12:01:00Z"),
			watchRESTReview(202, "bob", "CHANGES_REQUESTED", watchTestFirstOldSHA, "2026-03-10T12:05:00Z"),
		}
		expected := "CHANGES_REQUESTED@" + watchTestFirstOldShort
		assert.Equal(t, expected, watchReviewDisplay("", reviews, watchTestHeadSHA))
		assert.Equal(t, expected, watchReviewDisplay("CHANGES_REQUESTED", reviews, watchTestHeadSHA))
	})

	t.Run("two approvals on old commits show the latest one when head is unapproved", func(t *testing.T) {
		reviews := []comment.Review{
			watchRESTReview(201, "alice", "APPROVED", watchTestFirstOldSHA, "2026-03-10T12:01:00Z"),
			watchRESTReview(202, "alice", "APPROVED", watchTestSecondOldSHA, "2026-03-10T12:05:00Z"),
		}
		assert.Equal(t, "APPROVED@"+watchTestSecondOldShort, watchReviewDisplay("", reviews, watchTestHeadSHA))
		assert.Equal(t, "APPROVED@"+watchTestSecondOldShort, watchReviewDisplay("APPROVED", reviews, watchTestHeadSHA))
	})

	t.Run("changes requested after an approval at head is not approved", func(t *testing.T) {
		reviews := []comment.Review{
			watchRESTReview(201, "alice", "APPROVED", watchTestHeadSHA, "2026-03-10T12:01:00Z"),
			watchRESTReview(202, "alice", "CHANGES_REQUESTED", watchTestHeadSHA, "2026-03-10T12:05:00Z"),
		}
		assert.Equal(t, "CHANGES_REQUESTED", watchReviewDisplay("", reviews, watchTestHeadSHA))
		assert.Equal(t, "CHANGES_REQUESTED", watchReviewDisplay("APPROVED", reviews, watchTestHeadSHA))
	})

	t.Run("dismissed review replaces the reviewer's approval", func(t *testing.T) {
		reviews := []comment.Review{
			watchRESTReview(201, "alice", "APPROVED", watchTestHeadSHA, "2026-03-10T12:01:00Z"),
			watchRESTReview(202, "alice", "DISMISSED", watchTestHeadSHA, "2026-03-10T12:05:00Z"),
		}
		assert.Equal(t, "none", watchReviewDisplay("", reviews, watchTestHeadSHA))
	})

	t.Run("approval without a commit ID is not qualified", func(t *testing.T) {
		reviews := []comment.Review{
			watchRESTReview(201, "alice", "APPROVED", "", "2026-03-10T12:01:00Z"),
		}
		assert.Equal(t, "APPROVED", watchReviewDisplay("", reviews, watchTestHeadSHA))
	})

	t.Run("github approval with only approvals at head stays plain", func(t *testing.T) {
		reviews := []comment.Review{
			watchRESTReview(202, "bob", "APPROVED", watchTestHeadSHA, "2026-03-10T12:05:00Z"),
		}
		assert.Equal(t, "APPROVED", watchReviewDisplay("APPROVED", reviews, watchTestHeadSHA))
	})
}

func TestSameWatchAuthorMatchesAppAliases(t *testing.T) {
	assert.True(t, sameWatchAuthor("app/example", "example[bot]"))
	assert.True(t, sameWatchAuthor("example[bot]", "app/example"))
	assert.False(t, sameWatchAuthor("example", "other[bot]"))
}

func TestRememberWatchEventEvictsOldestAndRemembersZero(t *testing.T) {
	states := map[int]*watchPRState{1: {eventIDs: make(map[int64]struct{})}}
	eventOrder := make([]watchEventReference, 0, maxRememberedWatchEvents)
	eventOrderHead := 0
	for eventID := range maxRememberedWatchEvents {
		require.True(t, rememberWatchEvent(states, 1, int64(eventID), &eventOrder, &eventOrderHead))
	}
	assert.False(t, rememberWatchEvent(states, 1, 0, &eventOrder, &eventOrderHead))
	require.True(t, rememberWatchEvent(states, 1, int64(maxRememberedWatchEvents), &eventOrder, &eventOrderHead))
	assert.Len(t, states[1].eventIDs, maxRememberedWatchEvents)
	assert.NotContains(t, states[1].eventIDs, int64(0))
	assert.Contains(t, states[1].eventIDs, int64(maxRememberedWatchEvents))
}

func TestAddKnownIDEvictsOldestAndRemembersZero(t *testing.T) {
	knownIDs := make(map[int64]bool, watchMaxKnownIDs)
	knownIDOrder := make([]int64, 0, watchMaxKnownIDs)
	knownIDOrderHead := 0
	for eventID := range watchMaxKnownIDs {
		assert.True(t, addKnownID(knownIDs, int64(eventID), &knownIDOrder, &knownIDOrderHead))
	}
	assert.False(t, addKnownID(knownIDs, 0, &knownIDOrder, &knownIDOrderHead))
	assert.True(t, addKnownID(knownIDs, int64(watchMaxKnownIDs), &knownIDOrder, &knownIDOrderHead))
	assert.Len(t, knownIDs, watchMaxKnownIDs)
	assert.NotContains(t, knownIDs, int64(0))
	assert.Contains(t, knownIDs, int64(watchMaxKnownIDs))
}

func TestRunWatchSeedsAndDeduplicatesEvents(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var pullRequestCalls int
	var commentCalls int
	pullRequests := watchPullRequestReaderFunc(func(_ context.Context, number int) (*prservice.Info, error) {
		if number != 41 {
			return nil, errors.New("unexpected PR")
		}
		pullRequestCalls++
		if pullRequestCalls == 3 {
			cancel()
		}
		return &prservice.Info{
			State:          "open",
			HeadCommitSHA:  "abcde12345",
			ReviewDecision: "APPROVED",
			MergeState:     "CLEAN",
		}, nil
	})
	comments := &countingWatchCommentReader{watchCommentReaderFunc: func(context.Context, int, time.Time) (*comment.CommentsResult, error) {
		commentCalls++
		result := &comment.CommentsResult{
			ViewerLogin: "viewer",
			IssueComments: []comment.IssueComment{
				{DatabaseID: 1, Author: "reviewer", Body: "old comment"},
				{DatabaseID: 2, Author: "Viewer", Body: "own comment"},
			},
			Reviews: []comment.Review{{DatabaseID: 3, Author: "reviewer", State: "COMMENTED"}},
		}
		if commentCalls >= 2 {
			result.IssueComments = append(result.IssueComments, comment.IssueComment{DatabaseID: 4, Author: "reviewer", Body: "late comment\nsecond line"})
			result.Reviews = append(result.Reviews, comment.Review{DatabaseID: 5, Author: "reviewer", State: "APPROVED"})
		}
		return result, nil
	}}
	checkRuns := watchCheckRunReaderFunc(func(context.Context, string, string, string) ([]prmodel.CheckRun, error) {
		return []prmodel.CheckRun{{Name: "CI gate", HeadSHA: "abcde12345", Status: "completed", Conclusion: "success"}}, nil
	})
	var output bytes.Buffer
	err := runWatch(ctx, watchOptions{
		pullRequestNumbers: []int{41},
		checkName:          "CI gate",
		interval:           time.Millisecond,
	}, watchServices{pullRequests: pullRequests, comments: comments, checkRuns: checkRuns}, &output)
	require.NoError(t, err)
	assert.Equal(t, 1, comments.viewerLoginCalls)
	assert.Equal(t, 3, pullRequestCalls)
	assert.Equal(t, 1, strings.Count(output.String(), "PR #41 OPEN"))
	assert.Equal(t, 1, strings.Count(output.String(), "PR #41 comment by @reviewer: late comment"))
	assert.Equal(t, 1, strings.Count(output.String(), "PR #41 review APPROVED by @reviewer\n"))
	assert.NotContains(t, output.String(), "old comment")
	assert.NotContains(t, output.String(), "own comment")
	assert.NotContains(t, output.String(), "review APPROVED by @reviewer:")
}

func TestRunWatchPrintsCommentsCreatedDuringFailedRound(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var pullRequestCalls int
	pullRequests := watchPullRequestReaderFunc(func(_ context.Context, _ int) (*prservice.Info, error) {
		pullRequestCalls++
		if pullRequestCalls == 3 {
			cancel()
		}
		return &prservice.Info{State: "open"}, nil
	})
	var commentCalls int
	var commentCreatedAt time.Time
	comments := watchCommentReaderFunc(func(_ context.Context, _ int, since time.Time) (*comment.CommentsResult, error) {
		commentCalls++
		if commentCalls == 1 {
			time.Sleep(100 * time.Millisecond)
			commentCreatedAt = time.Now()
			return &comment.CommentsResult{}, nil
		}
		if commentCalls == 2 {
			return nil, errors.New("temporary comment fetch failure")
		}
		if commentCalls == 3 && !since.Before(commentCreatedAt) {
			return &comment.CommentsResult{}, nil
		}
		if commentCalls == 3 {
			return &comment.CommentsResult{IssueComments: []comment.IssueComment{{
				DatabaseID: 2,
				Author:     "reviewer",
				Body:       "created during failed round",
			}}}, nil
		}
		return &comment.CommentsResult{}, nil
	})
	var output bytes.Buffer
	err := runWatch(ctx, watchOptions{
		pullRequestNumbers: []int{47},
		interval:           watchCommentSinceOverlap + 500*time.Millisecond,
	}, watchServices{pullRequests: pullRequests, comments: comments}, &output)
	require.NoError(t, err)
	assert.Contains(t, output.String(), "PR #47 comment by @reviewer: created during failed round")
}

func TestRunWatchReportsAPIRecovery(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var pullRequestCalls int
	pullRequests := watchPullRequestReaderFunc(func(_ context.Context, _ int) (*prservice.Info, error) {
		pullRequestCalls++
		if pullRequestCalls == 5 {
			cancel()
			return &prservice.Info{State: "closed"}, nil
		}
		return &prservice.Info{State: "open", HeadCommitSHA: "headsha"}, nil
	})
	var checkCalls int
	checkRuns := watchCheckRunReaderFunc(func(context.Context, string, string, string) ([]prmodel.CheckRun, error) {
		checkCalls++
		if checkCalls <= 3 {
			return nil, errors.New("temporary API failure")
		}
		return nil, nil
	})
	comments := watchCommentReaderFunc(func(context.Context, int, time.Time) (*comment.CommentsResult, error) {
		return &comment.CommentsResult{}, nil
	})
	var output bytes.Buffer
	err := runWatch(ctx, watchOptions{pullRequestNumbers: []int{42}, checkName: "CI gate", interval: time.Millisecond}, watchServices{
		pullRequests: pullRequests,
		comments:     comments,
		checkRuns:    checkRuns,
	}, &output)
	require.NoError(t, err)
	assert.Equal(t, 5, pullRequestCalls)
	assert.Equal(t, 1, strings.Count(output.String(), "watch: GitHub failing since "))
	assert.Equal(t, 1, strings.Count(output.String(), "watch: GitHub recovered"))
	assert.Contains(t, output.String(), "temporary API failure")
}

func TestRunWatchDoesNotPrintSummaryWhenCheckRunsFail(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var pullRequestCalls int
	pullRequests := watchPullRequestReaderFunc(func(_ context.Context, _ int) (*prservice.Info, error) {
		pullRequestCalls++
		if pullRequestCalls == 2 {
			cancel()
		}
		return &prservice.Info{State: "open", HeadCommitSHA: "headsha"}, nil
	})
	checkRuns := watchCheckRunReaderFunc(func(context.Context, string, string, string) ([]prmodel.CheckRun, error) {
		return nil, errors.New("temporary check-run failure")
	})
	comments := watchCommentReaderFunc(func(context.Context, int, time.Time) (*comment.CommentsResult, error) {
		return &comment.CommentsResult{}, nil
	})
	var output bytes.Buffer
	err := runWatch(ctx, watchOptions{
		pullRequestNumbers: []int{44},
		checkName:          "CI gate",
		interval:           time.Millisecond,
	}, watchServices{
		pullRequests: pullRequests,
		comments:     comments,
		checkRuns:    checkRuns,
	}, &output)
	require.NoError(t, err)
	assert.NotContains(t, output.String(), "PR #44")
}

func TestRunWatchPreservesSummaryWhenCheckRunsFail(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var pullRequestCalls int
	pullRequests := watchPullRequestReaderFunc(func(_ context.Context, _ int) (*prservice.Info, error) {
		pullRequestCalls++
		if pullRequestCalls == 3 {
			cancel()
		}
		return &prservice.Info{State: "open", HeadCommitSHA: "headsha", ReviewDecision: "APPROVED"}, nil
	})
	var checkRunCalls int
	checkRuns := watchCheckRunReaderFunc(func(context.Context, string, string, string) ([]prmodel.CheckRun, error) {
		checkRunCalls++
		if checkRunCalls == 2 {
			return nil, errors.New("temporary check-run failure")
		}
		return []prmodel.CheckRun{{Name: "CI gate", HeadSHA: "headsha", Status: "completed", Conclusion: "success"}}, nil
	})
	comments := watchCommentReaderFunc(func(context.Context, int, time.Time) (*comment.CommentsResult, error) {
		return &comment.CommentsResult{}, nil
	})
	var output bytes.Buffer
	err := runWatch(ctx, watchOptions{
		pullRequestNumbers: []int{46},
		checkName:          "CI gate",
		interval:           time.Millisecond,
	}, watchServices{
		pullRequests: pullRequests,
		comments:     comments,
		checkRuns:    checkRuns,
	}, &output)
	require.NoError(t, err)
	assert.Equal(t, 1, strings.Count(output.String(), "PR #46 "))
}

func TestRunWatchUsesLatestReviewDecisionFallback(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var pullRequestCalls int
	pullRequests := watchPullRequestReaderFunc(func(_ context.Context, _ int) (*prservice.Info, error) {
		pullRequestCalls++
		if pullRequestCalls == 2 {
			cancel()
		}
		return &prservice.Info{State: "open"}, nil
	})
	comments := watchCommentReaderFunc(func(context.Context, int, time.Time) (*comment.CommentsResult, error) {
		return &comment.CommentsResult{Reviews: []comment.Review{
			{Author: "reviewer", State: "APPROVED", CreatedAt: "2026-01-01T00:00:00Z"},
			{Author: "reviewer", State: "CHANGES_REQUESTED", CreatedAt: "2026-01-02T00:00:00Z"},
		}}, nil
	})
	var output bytes.Buffer
	err := runWatch(ctx, watchOptions{pullRequestNumbers: []int{45}, interval: time.Millisecond}, watchServices{
		pullRequests: pullRequests,
		comments:     comments,
	}, &output)
	require.NoError(t, err)
	assert.Contains(t, output.String(), "review=CHANGES_REQUESTED")
}

func TestRunWatchWaitsForEveryPRToClose(t *testing.T) {
	pullRequestCallsByNumber := map[int]int{}
	pullRequests := watchPullRequestReaderFunc(func(_ context.Context, number int) (*prservice.Info, error) {
		pullRequestCallsByNumber[number]++
		if number == 42 {
			return &prservice.Info{State: "closed"}, nil
		}
		if pullRequestCallsByNumber[number] == 1 {
			return &prservice.Info{State: "open"}, nil
		}
		return &prservice.Info{State: "merged"}, nil
	})
	comments := watchCommentReaderFunc(func(context.Context, int, time.Time) (*comment.CommentsResult, error) {
		return &comment.CommentsResult{}, nil
	})
	var output bytes.Buffer
	err := runWatch(context.Background(), watchOptions{
		pullRequestNumbers: []int{42, 43},
		checkName:          "CI gate",
		interval:           time.Millisecond,
	}, watchServices{
		pullRequests: pullRequests,
		comments:     comments,
	}, &output)
	require.NoError(t, err)
	assert.Equal(t, 2, pullRequestCallsByNumber[42])
	assert.Equal(t, 2, pullRequestCallsByNumber[43])
	assert.Equal(t, 1, strings.Count(output.String(), "PR #42 CLOSED"))
	assert.Equal(t, 1, strings.Count(output.String(), "PR #43 OPEN"))
	assert.Equal(t, 1, strings.Count(output.String(), "PR #43 MERGED"))
}

func TestWaitForWorkflowRuns(t *testing.T) {
	start := time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)
	t.Run("prints all successful completed runs", func(t *testing.T) {
		source := workflowRunReaderFunc(func(context.Context, string, string, string, string) ([]workflowmodel.Run, error) {
			return []workflowmodel.Run{
				{Name: "CI", Status: "completed", Conclusion: "success", URL: "https://example.test/1"},
				{Name: "Docs", Status: "completed", Conclusion: "success", URL: "https://example.test/2"},
			}, nil
		})
		clock := &fakeWaitRunClock{now: start}
		var output bytes.Buffer
		err := waitForWorkflowRuns(context.Background(), source, clock, &output, "owner", "repo", "abcdef1", "", time.Minute, time.Second)
		require.NoError(t, err)
		assert.Contains(t, output.String(), "CI success https://example.test/1")
		assert.Contains(t, output.String(), "Docs success https://example.test/2")
	})
	t.Run("treats skipped and neutral conclusions as success", func(t *testing.T) {
		for _, conclusion := range []string{"skipped", "neutral"} {
			t.Run(conclusion, func(t *testing.T) {
				source := workflowRunReaderFunc(func(context.Context, string, string, string, string) ([]workflowmodel.Run, error) {
					return []workflowmodel.Run{{Name: "CI", Status: "completed", Conclusion: conclusion}}, nil
				})
				clock := &fakeWaitRunClock{now: start}
				var output bytes.Buffer
				err := waitForWorkflowRuns(context.Background(), source, clock, &output, "owner", "repo", "abcdef1", "CI", time.Minute, time.Second)
				require.NoError(t, err)
				assert.Contains(t, output.String(), "CI "+conclusion)
			})
		}
	})

	t.Run("returns exit one for a failed conclusion", func(t *testing.T) {
		source := workflowRunReaderFunc(func(context.Context, string, string, string, string) ([]workflowmodel.Run, error) {
			return []workflowmodel.Run{{Name: "CI", Status: "completed", Conclusion: "failure", URL: "https://example.test/1"}}, nil
		})
		clock := &fakeWaitRunClock{now: start}
		var output bytes.Buffer
		err := waitForWorkflowRuns(context.Background(), source, clock, &output, "owner", "repo", "abcdef1", "", time.Minute, time.Second)
		require.ErrorIs(t, err, ErrWorkflowRunFailed)
		assert.Equal(t, 1, commandExitCode(err))
		assert.Contains(t, output.String(), "CI failure https://example.test/1")
	})

	t.Run("times out with exit two when no run appears", func(t *testing.T) {
		var polls int
		source := workflowRunReaderFunc(func(context.Context, string, string, string, string) ([]workflowmodel.Run, error) {
			polls++
			return nil, nil
		})
		clock := &fakeWaitRunClock{now: start}
		var output bytes.Buffer
		err := waitForWorkflowRuns(context.Background(), source, clock, &output, "owner", "repo", "abcdef1", "", 2*time.Second, time.Second)
		require.ErrorIs(t, err, ErrWaitRunTimeout)
		assert.Equal(t, 2, commandExitCode(err))
		assert.Equal(t, 4, polls)
	})

	t.Run("prints no-runs notice once and keeps waiting until timeout", func(t *testing.T) {
		var polls int
		source := workflowRunReaderFunc(func(context.Context, string, string, string, string) ([]workflowmodel.Run, error) {
			polls++
			return nil, nil
		})
		clock := &fakeWaitRunClock{now: start}
		var output bytes.Buffer
		err := waitForWorkflowRuns(context.Background(), source, clock, &output, "owner", "repo", "abcdef1234567890", "", 5*time.Minute, time.Minute)
		require.ErrorIs(t, err, ErrWaitRunTimeout)
		var exitErr *commandExitError
		require.ErrorAs(t, err, &exitErr)
		assert.Equal(t, exitCodeWaitRunTimeout, exitErr.ExitCode())
		assert.Equal(t, 1, strings.Count(output.String(), "wait-run: no workflow runs for abcdef1 yet; the workflows may not run on this event"))
		assert.GreaterOrEqual(t, polls, 5)
	})

	t.Run("waits for both the poll and time thresholds before printing the no-runs notice", func(t *testing.T) {
		t.Run("four polls before two minutes do not print the notice", func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			polls := 0
			source := workflowRunReaderFunc(func(context.Context, string, string, string, string) ([]workflowmodel.Run, error) {
				polls++
				if polls == 4 {
					cancel()
				}
				return nil, nil
			})
			clock := &fakeWaitRunClock{now: start, nowStep: 14 * time.Second}
			var output bytes.Buffer
			err := waitForWorkflowRuns(ctx, source, clock, &output, "owner", "repo", "abcdef1234567890", "", 10*time.Minute, time.Second)
			require.ErrorIs(t, err, context.Canceled)
			assert.Equal(t, 4, polls)
			assert.NotContains(t, output.String(), "no workflow runs")
		})

		t.Run("two minutes before four polls do not print the notice", func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			polls := 0
			source := workflowRunReaderFunc(func(context.Context, string, string, string, string) ([]workflowmodel.Run, error) {
				polls++
				if polls == 3 {
					cancel()
				}
				return nil, nil
			})
			clock := &fakeWaitRunClock{now: start}
			var output bytes.Buffer
			err := waitForWorkflowRuns(ctx, source, clock, &output, "owner", "repo", "abcdef1234567890", "", 10*time.Minute, time.Minute)
			require.ErrorIs(t, err, context.Canceled)
			assert.Equal(t, 3, polls)
			assert.NotContains(t, output.String(), "no workflow runs")
		})

		t.Run("prints exactly once after both thresholds are met", func(t *testing.T) {
			polls := 0
			source := workflowRunReaderFunc(func(context.Context, string, string, string, string) ([]workflowmodel.Run, error) {
				polls++
				return nil, nil
			})
			clock := &fakeWaitRunClock{now: start}
			var output bytes.Buffer
			err := waitForWorkflowRuns(context.Background(), source, clock, &output, "owner", "repo", "abcdef1234567890", "", 3*time.Minute, time.Minute)
			require.ErrorIs(t, err, ErrWaitRunTimeout)
			assert.Equal(t, 1, strings.Count(output.String(), "no workflow runs"))
			assert.Equal(t, 5, polls)
		})
	})

	t.Run("accepts success first observed at the deadline", func(t *testing.T) {
		polls := 0
		clock := &fakeWaitRunClock{now: start, nowStep: 100 * time.Millisecond}
		source := workflowRunReaderFunc(func(context.Context, string, string, string, string) ([]workflowmodel.Run, error) {
			polls++
			clock.now = clock.now.Add(400 * time.Millisecond)
			if polls == 1 {
				return nil, nil
			}
			return []workflowmodel.Run{{Name: "CI", Status: "completed", Conclusion: "success"}}, nil
		})
		var output bytes.Buffer
		err := waitForWorkflowRuns(context.Background(), source, clock, &output, "owner", "repo", "abcdef1", "CI", time.Second, time.Second)
		require.NoError(t, err)
		assert.Equal(t, 2, polls)
	})

	t.Run("keeps polling after a transient GitHub error", func(t *testing.T) {
		polls := 0
		source := workflowRunReaderFunc(func(context.Context, string, string, string, string) ([]workflowmodel.Run, error) {
			polls++
			if polls <= 2 {
				return nil, errors.New("temporary error")
			}
			return []workflowmodel.Run{{Name: "CI", Status: "completed", Conclusion: "success"}}, nil
		})
		clock := &fakeWaitRunClock{now: start}
		var output bytes.Buffer
		err := waitForWorkflowRuns(context.Background(), source, clock, &output, "owner", "repo", "abcdef1", "CI", time.Minute, time.Second)
		require.NoError(t, err)
		assert.Equal(t, 3, polls)
		assert.NotContains(t, output.String(), "GitHub failing")
	})

	t.Run("returns exit three after repeated GitHub errors at the final poll", func(t *testing.T) {
		source := workflowRunReaderFunc(func(context.Context, string, string, string, string) ([]workflowmodel.Run, error) {
			return nil, errors.New("temporary error")
		})
		clock := &fakeWaitRunClock{now: start}
		var output bytes.Buffer
		err := waitForWorkflowRuns(context.Background(), source, clock, &output, "owner", "repo", "abcdef1", "", time.Second, time.Second)
		require.ErrorIs(t, err, ErrGitHubUnreachable)
		assert.Equal(t, 3, commandExitCode(err))
		assert.Equal(t, 1, strings.Count(output.String(), "wait-run: GitHub failing since "))
	})

	t.Run("waits through pending runs until stable completed workflows", func(t *testing.T) {
		polls := 0
		source := workflowRunReaderFunc(func(context.Context, string, string, string, string) ([]workflowmodel.Run, error) {
			polls++
			if polls == 1 {
				return []workflowmodel.Run{{Name: "CI", Status: "in_progress"}}, nil
			}
			return []workflowmodel.Run{{Name: "CI", Status: "completed", Conclusion: "success"}}, nil
		})
		clock := &fakeWaitRunClock{now: start}
		var output bytes.Buffer
		err := waitForWorkflowRuns(context.Background(), source, clock, &output, "owner", "repo", "abcdef1", "", time.Minute, time.Second)
		require.NoError(t, err)
		assert.Equal(t, 3, polls)
	})
}

func TestNewestWorkflowRunsKeepsLatestRunPerWorkflow(t *testing.T) {
	runs := []workflowmodel.Run{
		{Name: "CI", RunNumber: 4, Conclusion: "failure", CreatedAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)},
		{Name: "Docs", RunNumber: 2, Conclusion: "success"},
		{Name: "CI", RunNumber: 5, Conclusion: "success", CreatedAt: time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)},
		{Name: "CI", RunNumber: 5, Conclusion: "skipped", CreatedAt: time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)},
	}
	latestRuns := newestWorkflowRuns(runs)
	require.Len(t, latestRuns, 2)
	assert.Equal(t, "CI", latestRuns[0].Name)
	assert.Equal(t, "skipped", latestRuns[0].Conclusion)
	assert.Equal(t, "Docs", latestRuns[1].Name)
}

type watchPullRequestReaderFunc func(ctx context.Context, number int) (*prservice.Info, error)

func (read watchPullRequestReaderFunc) Get(ctx context.Context, number int) (*prservice.Info, error) {
	return read(ctx, number)
}

type watchCommentReaderFunc func(ctx context.Context, prNumber int, since time.Time) (*comment.CommentsResult, error)

func (watchCommentReaderFunc) ViewerLogin(context.Context) (string, error) {
	return "viewer", nil
}

func (read watchCommentReaderFunc) ListForWatch(ctx context.Context, prNumber int, since time.Time, _ string) (*comment.CommentsResult, error) {
	return read(ctx, prNumber, since)
}

type countingWatchCommentReader struct {
	watchCommentReaderFunc
	viewerLoginCalls int
}

func (read *countingWatchCommentReader) ViewerLogin(context.Context) (string, error) {
	read.viewerLoginCalls++
	return "viewer", nil
}

type watchCheckRunReaderFunc func(ctx context.Context, owner, repo, ref string) ([]prmodel.CheckRun, error)

func (read watchCheckRunReaderFunc) CheckRuns(ctx context.Context, owner, repo, ref string) ([]prmodel.CheckRun, error) {
	return read(ctx, owner, repo, ref)
}

type workflowRunReaderFunc func(ctx context.Context, owner, repo, headSHA, workflowName string) ([]workflowmodel.Run, error)

func (read workflowRunReaderFunc) RunsForCommit(ctx context.Context, owner, repo, headSHA, workflowName string) ([]workflowmodel.Run, error) {
	return read(ctx, owner, repo, headSHA, workflowName)
}

type fakeWaitRunClock struct {
	now     time.Time
	nowStep time.Duration
	polls   int
}

func (clock *fakeWaitRunClock) Now() time.Time {
	now := clock.now
	clock.now = clock.now.Add(clock.nowStep)
	return now
}

func (clock *fakeWaitRunClock) Wait(ctx context.Context, interval time.Duration) error {
	clock.polls++
	clock.now = clock.now.Add(interval)
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("ctx.Err: %w", err)
	}
	return nil
}
