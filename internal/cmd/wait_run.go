package cmd

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/spf13/cobra"

	workflowmodel "github.com/ivanov-gv/contribute/internal/model/workflow"
)

const (
	defaultWaitRunTimeout  = 30 * time.Minute
	defaultWaitRunInterval = 30 * time.Second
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
		return fmt.Errorf("context canceled while waiting: %w", ctx.Err())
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
				return fmt.Errorf("%w", ErrHeadSHARequired)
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
			return waitForWorkflowRuns(command.Context(), a.workflowService, realWaitRunClock{}, command.OutOrStdout(), a.cfg.Owner, a.cfg.Repo, headSHA, workflowName, timeout, interval)
		},
	}
	command.Flags().StringVar(&headSHA, "sha", "", "Commit SHA to wait for")
	command.Flags().StringVar(&workflowName, "workflow", "", "Only wait for a workflow with this exact name")
	command.Flags().StringVar(&timeoutString, "timeout", defaultWaitRunTimeout.String(), "Maximum time to wait (e.g. 30m)")
	command.Flags().StringVar(&intervalString, "interval", defaultWaitRunInterval.String(), "Polling interval (e.g. 30s)")
	return command
}

func waitForWorkflowRuns(ctx context.Context, source workflowRunReader, clock waitRunClock, output io.Writer, owner, repo, headSHA, workflowName string, timeout, interval time.Duration) error {
	deadline := clock.Now().Add(timeout)
	for {
		if clock.Now().After(deadline) {
			return workflowRunTimeout(timeout)
		}
		runs, err := source.RunsForCommit(ctx, owner, repo, headSHA, workflowName)
		if err != nil {
			return fmt.Errorf("workflowService.RunsForCommit [owner='%s' repo='%s' headSHA='%s' workflow='%s']: %w", owner, repo, headSHA, workflowName, err)
		}
		observedAt := clock.Now()
		if len(runs) > 0 && workflowRunsCompleted(runs) {
			if observedAt.After(deadline) {
				return workflowRunTimeout(timeout)
			}
			allSuccessful := true
			for _, run := range runs {
				name := run.Name
				if name == "" {
					name = "unknown"
				}
				if _, writeErr := fmt.Fprintf(output, "%s %s %s\n", name, run.Conclusion, run.URL); writeErr != nil {
					return fmt.Errorf("fmt.Fprintf [output='workflow run']: %w", writeErr)
				}
				if !strings.EqualFold(run.Conclusion, "success") {
					allSuccessful = false
				}
			}
			if !allSuccessful {
				return &commandExitError{exitCode: 1, err: fmt.Errorf("%w [headSHA='%s']", ErrWorkflowRunFailed, headSHA)}
			}
			return nil
		}
		if !observedAt.Before(deadline) {
			return workflowRunTimeout(timeout)
		}
		waitInterval := interval
		if remaining := deadline.Sub(observedAt); remaining < waitInterval {
			waitInterval = remaining
		}
		if err := clock.Wait(ctx, waitInterval); err != nil {
			return fmt.Errorf("waitRunClock.Wait [interval=%s]: %w", waitInterval, err)
		}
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
		exitCode: 2,
		err:      fmt.Errorf("%w [timeout='%s']", ErrWaitRunTimeout, timeout),
	}
}
