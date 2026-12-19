package cmd

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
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

func TestWatchCmd_HasCheckFlag(t *testing.T) {
	checkFlag := (&app{}).newWatchCmd().Flags().Lookup("check")
	require.NotNil(t, checkFlag)
	assert.Equal(t, "CI gate", checkFlag.DefValue)
}

func TestWaitRunCommand_Help(t *testing.T) {
	command := exec.Command("go", "run", "../../cmd/contribute", "wait-run", "--help")
	output, err := command.CombinedOutput()
	require.NoError(t, err, string(output))
	assert.Contains(t, string(output), "--sha")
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
		assert.Equal(t, "pass", result)
		assert.Equal(t, []string{"lint"}, failures)
	})

	t.Run("reports a missing and a pending required check", func(t *testing.T) {
		checkRuns := []prmodel.CheckRun{{Name: "CI gate", HeadSHA: "current", Status: "in_progress"}}
		result, _ := watchCheckResult(checkRuns, "current", "CI gate")
		assert.Equal(t, "pending", result)
		result, _ = watchCheckResult(checkRuns, "current", "other")
		assert.Equal(t, "none", result)
	})
}

func TestRunWatchSeedsAndDeduplicatesEvents(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var pullRequestCalls int
	var commentCalls int
	pullRequests := watchPullRequestReaderFunc(func(number int) (*prservice.Info, error) {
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
	comments := watchCommentReaderFunc(func(int) (*comment.CommentsResult, error) {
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
	})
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
	assert.Equal(t, 3, pullRequestCalls)
	assert.Equal(t, 1, strings.Count(output.String(), "PR #41 OPEN"))
	assert.Equal(t, 1, strings.Count(output.String(), "PR #41 comment by @reviewer: late comment"))
	assert.Equal(t, 1, strings.Count(output.String(), "PR #41 review APPROVED by @reviewer\n"))
	assert.NotContains(t, output.String(), "old comment")
	assert.NotContains(t, output.String(), "own comment")
	assert.NotContains(t, output.String(), "review APPROVED by @reviewer:")
}

func TestRunWatchReportsAPIRecovery(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var pullRequestCalls int
	pullRequests := watchPullRequestReaderFunc(func(int) (*prservice.Info, error) {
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
	comments := watchCommentReaderFunc(func(int) (*comment.CommentsResult, error) {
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

func TestRunWatchWaitsForEveryPRToClose(t *testing.T) {
	var pullRequestCallsByNumber = map[int]int{}
	pullRequests := watchPullRequestReaderFunc(func(number int) (*prservice.Info, error) {
		pullRequestCallsByNumber[number]++
		if number == 42 {
			return &prservice.Info{State: "closed"}, nil
		}
		if pullRequestCallsByNumber[number] == 1 {
			return &prservice.Info{State: "open"}, nil
		}
		return &prservice.Info{State: "merged"}, nil
	})
	comments := watchCommentReaderFunc(func(int) (*comment.CommentsResult, error) {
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
		assert.Equal(t, 3, polls)
	})

	t.Run("accepts success first observed at the deadline", func(t *testing.T) {
		polls := 0
		source := workflowRunReaderFunc(func(context.Context, string, string, string, string) ([]workflowmodel.Run, error) {
			polls++
			if polls == 1 {
				return nil, nil
			}
			return []workflowmodel.Run{{Name: "CI", Status: "completed", Conclusion: "success"}}, nil
		})
		clock := &fakeWaitRunClock{now: start}
		var output bytes.Buffer
		err := waitForWorkflowRuns(context.Background(), source, clock, &output, "owner", "repo", "abcdef1", "", time.Second, time.Second)
		require.NoError(t, err)
		assert.Equal(t, 2, polls)
	})
}

type watchPullRequestReaderFunc func(number int) (*prservice.Info, error)

func (read watchPullRequestReaderFunc) Get(number int) (*prservice.Info, error) {
	return read(number)
}

type watchCommentReaderFunc func(prNumber int) (*comment.CommentsResult, error)

func (read watchCommentReaderFunc) List(prNumber int) (*comment.CommentsResult, error) {
	return read(prNumber)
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
	now   time.Time
	polls int
}

func (clock *fakeWaitRunClock) Now() time.Time {
	return clock.now
}

func (clock *fakeWaitRunClock) Wait(_ context.Context, interval time.Duration) error {
	clock.polls++
	clock.now = clock.now.Add(interval)
	return nil
}
