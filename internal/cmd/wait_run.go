package cmd

import (
	"context"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	workflowmodel "github.com/ivanov-gv/contribute/internal/model/workflow"
)

const (
	defaultWaitRunTimeout          = 30 * time.Minute
	defaultWaitRunInterval         = 30 * time.Second
	requiredCompletedWorkflowPolls = 2
	exitCodeGitHubUnreachable      = 3
	exitCodeWaitRunTimeout         = 2
	waitRunNoRunsNoticeAfter       = 2 * time.Minute
	waitRunNoRunsNoticePolls       = 4
	waitRunShortSHALength          = 7
)

type workflowRunReader interface {
	RunsForCommit(ctx context.Context, owner, repo, headSHA, workflowName string) ([]workflowmodel.Run, error)
}

type waitRunClock interface {
	Now() time.Time
	Wait(ctx context.Context, interval time.Duration) error
}

type realWaitRunClock struct{}

func (realWaitRunClock) Now() time.Time {
	return time.Now()
}

func (realWaitRunClock) Wait(ctx context.Context, interval time.Duration) error {
	timer := time.NewTimer(interval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return fmt.Errorf("ctx.Err: %w", ctx.Err())
	case <-timer.C:
		return nil
	}
}

type commandExitError struct {
	exitCode int
	err      error
}

func (e *commandExitError) Error() string {
	return e.err.Error()
}

func (e *commandExitError) Unwrap() error {
	return e.err
}

func (e *commandExitError) ExitCode() int {
	return e.exitCode
}

func (a *app) newWaitRunCmd() *cobra.Command {
	var headSHA string
	var workflowName string
	var timeoutString string
	var intervalString string
	command := &cobra.Command{
		Use:   "wait-run --sha <commit>",
		Short: "Wait for GitHub Actions runs on a commit",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, args []string) error {
			if !command.Flags().Changed("sha") {
				return ErrHeadSHARequired
			}
			if !validHeadSHA(headSHA) {
				return fmt.Errorf("%w [sha='%s']", ErrInvalidHeadSHA, headSHA)
			}
			timeout, err := time.ParseDuration(timeoutString)
			if err != nil {
				return fmt.Errorf("time.ParseDuration [timeout='%s']: %w", timeoutString, err)
			}
			if timeout < 0 {
				return fmt.Errorf("%w [timeout='%s']", ErrInvalidWaitRunDuration, timeoutString)
			}
			interval, err := time.ParseDuration(intervalString)
			if err != nil {
				return fmt.Errorf("time.ParseDuration [interval='%s']: %w", intervalString, err)
			}
			if interval <= 0 {
				return fmt.Errorf("%w [interval='%s']", ErrInvalidWaitRunDuration, intervalString)
			}
			if err := waitForWorkflowRuns(command.Context(), a.workflowService, realWaitRunClock{}, command.OutOrStdout(), a.cfg.Owner, a.cfg.Repo, headSHA, workflowName, timeout, interval); err != nil {
				return fmt.Errorf("waitForWorkflowRuns [owner='%s' repo='%s' headSHA='%s' workflow='%s']: %w", a.cfg.Owner, a.cfg.Repo, headSHA, workflowName, err)
			}
			return nil
		},
	}
	command.Flags().StringVar(&headSHA, "sha", "", "Commit SHA to wait for")
	command.Flags().StringVar(&workflowName, "workflow", "", "Only wait for a workflow with this exact name")
	command.Flags().StringVar(&timeoutString, "timeout", defaultWaitRunTimeout.String(), "Maximum time to wait (e.g. 30m)")
	command.Flags().StringVar(&intervalString, "interval", defaultWaitRunInterval.String(), "Polling interval (e.g. 30s)")
	return command
}

func waitForWorkflowRuns(ctx context.Context, source workflowRunReader, clock waitRunClock, output io.Writer, owner, repo, headSHA, workflowName string, timeout, interval time.Duration) error {
	startedAt := clock.Now()
	deadline := startedAt.Add(timeout)
	var lastCompletedWorkflowNames []string
	completedWorkflowPolls := 0
	consecutiveAPIErrors := 0
	var failureSince time.Time
	var lastAPIErr error
	failureReported := false
	noRunsNoticePrinted := false
	noRunPolls := 0
	runsEverSeen := false
	for {
		pollStartedAt := clock.Now()
		runs, err := source.RunsForCommit(ctx, owner, repo, headSHA, workflowName)
		if err != nil {
			lastAPIErr = fmt.Errorf("workflowService.RunsForCommit [owner='%s' repo='%s' headSHA='%s' workflow='%s']: %w", owner, repo, headSHA, workflowName, err)
			lastCompletedWorkflowNames = nil
			completedWorkflowPolls = 0
			if consecutiveAPIErrors == 0 {
				failureSince = clock.Now().UTC()
				failureReported = false
			}
			consecutiveAPIErrors++
			if consecutiveAPIErrors >= watchFailureThreshold && !failureReported {
				line := strings.Join(strings.Fields(lastAPIErr.Error()), " ")
				if _, writeErr := fmt.Fprintf(output, "wait-run: GitHub failing since %s: %s\n", failureSince.Format(time.RFC3339), line); writeErr != nil {
					return fmt.Errorf("fmt.Fprintf [output='wait-run API failure']: %w", writeErr)
				}
				failureReported = true
			}
			observedAt := clock.Now()
			if pollStartedAt.After(deadline) {
				return waitRunGitHubUnreachable(failureSince, lastAPIErr)
			}
			waitInterval, waitErr := waitRunUntilNextPoll(ctx, clock, observedAt, deadline, interval)
			if waitErr != nil {
				return fmt.Errorf("waitRunClock.Wait [interval=%s]: %w", waitInterval, waitErr)
			}
			continue
		}
		consecutiveAPIErrors = 0
		lastAPIErr = nil
		failureReported = false
		observedAt := clock.Now()
		if workflowName != "" {
			matchingRuns := make([]workflowmodel.Run, 0, len(runs))
			for _, run := range runs {
				if run.Name == workflowName {
					matchingRuns = append(matchingRuns, run)
				}
			}
			runs = matchingRuns
		}
		runs = newestWorkflowRuns(runs)
		if len(runs) > 0 {
			runsEverSeen = true
		} else if !runsEverSeen {
			noRunPolls++
			if !noRunsNoticePrinted && noRunPolls >= waitRunNoRunsNoticePolls && !clock.Now().Before(startedAt.Add(waitRunNoRunsNoticeAfter)) {
				if _, writeErr := fmt.Fprintf(output, "wait-run: no workflow runs for %s yet; the workflows may not run on this event\n", shortWaitRunSHA(headSHA)); writeErr != nil {
					return fmt.Errorf("fmt.Fprintf [output='wait-run no runs notice']: %w", writeErr)
				}
				noRunsNoticePrinted = true
			}
		}
		if len(runs) > 0 && workflowRunsCompleted(runs) {
			workflowNames := namesForWorkflowRuns(runs)
			if workflowName == "" {
				if slices.Equal(lastCompletedWorkflowNames, workflowNames) {
					completedWorkflowPolls++
				} else {
					lastCompletedWorkflowNames = workflowNames
					completedWorkflowPolls = 1
				}
			} else {
				completedWorkflowPolls = requiredCompletedWorkflowPolls
			}
			allSuccessful := true
			for _, run := range runs {
				if !passingCheckConclusion(run.Conclusion) {
					allSuccessful = false
				}
			}
			if !allSuccessful {
				if err := printWorkflowRuns(output, runs); err != nil {
					return fmt.Errorf("printWorkflowRuns [runCount=%d]: %w", len(runs), err)
				}
				return &commandExitError{exitCode: 1, err: fmt.Errorf("%w [headSHA='%s']", ErrWorkflowRunFailed, headSHA)}
			}
			if completedWorkflowPolls >= requiredCompletedWorkflowPolls {
				if err := printWorkflowRuns(output, runs); err != nil {
					return fmt.Errorf("printWorkflowRuns [runCount=%d]: %w", len(runs), err)
				}
				return nil
			}
		} else {
			lastCompletedWorkflowNames = nil
			completedWorkflowPolls = 0
		}
		if pollStartedAt.After(deadline) {
			return workflowRunTimeout(timeout)
		}
		waitInterval, waitErr := waitRunUntilNextPoll(ctx, clock, observedAt, deadline, interval)
		if waitErr != nil {
			return fmt.Errorf("waitRunClock.Wait [interval=%s]: %w", waitInterval, waitErr)
		}
	}
}

func waitRunUntilNextPoll(ctx context.Context, clock waitRunClock, observedAt, deadline time.Time, interval time.Duration) (time.Duration, error) {
	waitInterval := interval
	if remaining := deadline.Sub(observedAt); remaining < waitInterval {
		waitInterval = remaining
	}
	if waitInterval <= 0 {
		waitInterval = time.Nanosecond
	}
	return waitInterval, clock.Wait(ctx, waitInterval)
}

func newestWorkflowRuns(runs []workflowmodel.Run) []workflowmodel.Run {
	latestByName := make(map[string]workflowmodel.Run, len(runs))
	for _, run := range runs {
		latestRun, exists := latestByName[run.Name]
		if !exists || run.RunNumber > latestRun.RunNumber || run.RunNumber == latestRun.RunNumber && run.CreatedAt.After(latestRun.CreatedAt) {
			latestByName[run.Name] = run
		}
	}
	latestRuns := make([]workflowmodel.Run, 0, len(latestByName))
	for _, run := range latestByName {
		latestRuns = append(latestRuns, run)
	}
	sort.Slice(latestRuns, func(left, right int) bool {
		return latestRuns[left].Name < latestRuns[right].Name
	})
	return latestRuns
}

func namesForWorkflowRuns(runs []workflowmodel.Run) []string {
	names := make([]string, 0, len(runs))
	for _, run := range runs {
		names = append(names, run.Name)
	}
	sort.Strings(names)
	return names
}

func printWorkflowRuns(output io.Writer, runs []workflowmodel.Run) error {
	for _, run := range runs {
		name := run.Name
		if name == "" {
			name = "unknown"
		}
		if _, err := fmt.Fprintf(output, "%s %s %s\n", name, run.Conclusion, run.URL); err != nil {
			return fmt.Errorf("fmt.Fprintf [output='workflow run']: %w", err)
		}
	}
	return nil
}

func waitRunGitHubUnreachable(failureSince time.Time, err error) error {
	return &commandExitError{
		exitCode: exitCodeGitHubUnreachable,
		err:      fmt.Errorf("%w [since='%s']: %w", ErrGitHubUnreachable, failureSince.Format(time.RFC3339), err),
	}
}

func workflowRunsCompleted(runs []workflowmodel.Run) bool {
	for _, run := range runs {
		if !strings.EqualFold(run.Status, "completed") {
			return false
		}
	}
	return true
}

func workflowRunTimeout(timeout time.Duration) error {
	return &commandExitError{
		exitCode: exitCodeWaitRunTimeout,
		err:      fmt.Errorf("%w [timeout='%s']", ErrWaitRunTimeout, timeout),
	}
}

func shortWaitRunSHA(headSHA string) string {
	if len(headSHA) > waitRunShortSHALength {
		return headSHA[:waitRunShortSHALength]
	}
	return headSHA
}
