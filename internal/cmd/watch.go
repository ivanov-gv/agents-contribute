package cmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ivanov-gv/contribute/internal/model/pr"
	"github.com/ivanov-gv/contribute/internal/service/comment"
	prservice "github.com/ivanov-gv/contribute/internal/service/pr"
)

const (
	defaultWatchInterval     = 60 * time.Second
	watchMaxConsecErrors     = 5
	watchMaxKnownIDs         = 1000
	watchErrorBackoffBase    = 5 * time.Second
	maxRememberedWatchEvents = 10000
	watchFailureThreshold    = 3
)

func (a *app) newWatchCmd() *cobra.Command {
	var prNumber int
	var intervalStr string
	var checkName string

	cmd := &cobra.Command{
		Use:   "watch [<pr>...]",
		Short: "Poll one or more PRs for status and activity changes",
		Long:  "Polls PR state, checks, comments, and reviews at a regular interval. With one --pr and no other options, the legacy activity-only watch is retained.",
		Args:  cobra.MaximumNArgs(30),
		RunE: func(cmd *cobra.Command, args []string) error {
			interval, err := time.ParseDuration(intervalStr)
			if err != nil {
				return fmt.Errorf("time.ParseDuration [interval='%s']: %w", intervalStr, err)
			}
			if interval <= 0 {
				return fmt.Errorf("%w [interval='%s']", ErrInvalidWatchInterval, intervalStr)
			}

			useLegacyWatch := cmd.Flags().Changed("pr") && len(args) == 0 && !cmd.Flags().Changed("check") && !cmd.Flags().Changed("interval")
			if useLegacyWatch {
				number, resolveErr := a.resolvePR(prNumber)
				if resolveErr != nil {
					return fmt.Errorf("resolvePR [pr=%d]: %w", prNumber, resolveErr)
				}
				ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt)
				defer stop()
				return a.watchLoop(ctx, number, interval)
			}

			pullRequestNumbers, err := parseWatchPRNumbers(args, prNumber)
			if err != nil {
				return err
			}
			if len(pullRequestNumbers) == 0 {
				number, resolveErr := a.resolvePR(prNumber)
				if resolveErr != nil {
					return fmt.Errorf("resolvePR [pr=%d]: %w", prNumber, resolveErr)
				}
				pullRequestNumbers = []int{number}
			}

			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt)
			defer stop()
			return runWatch(ctx, watchOptions{
				pullRequestNumbers: pullRequestNumbers,
				checkName:          checkName,
				interval:           interval,
			}, watchServices{
				pullRequests: a.prService,
				comments:     a.commentService,
				checkRuns:    a.checkRunService,
				owner:        a.cfg.Owner,
				repo:         a.cfg.Repo,
			}, cmd.OutOrStdout())
		},
	}

	cmd.Flags().IntVar(&prNumber, "pr", 0, "PR number (auto-detected from current branch if not set)")
	cmd.Flags().StringVar(&intervalStr, "interval", defaultWatchInterval.String(), "Poll interval (e.g. 30s, 1m)")
	cmd.Flags().StringVar(&checkName, "check", defaultRequiredCheck, "Required check name to report")

	return cmd
}

// watchLoop polls for new comments and reviews, printing new items to stdout.
// It stops on SIGINT (via ctx cancellation), applies exponential backoff after repeated errors,
// and caps knownIDs to avoid unbounded memory growth.
func (a *app) watchLoop(ctx context.Context, prNumber int, interval time.Duration) error {
	// get initial state
	known, err := a.commentService.List(prNumber)
	if err != nil {
		return fmt.Errorf("commentService.List [pr=%d]: %w", prNumber, err)
	}

	// build set of known comment/review IDs (capped ring-buffer style)
	knownIDs := make(map[int64]bool)
	for _, c := range known.IssueComments {
		knownIDs[c.DatabaseID] = true
	}
	for _, r := range known.Reviews {
		knownIDs[r.DatabaseID] = true
	}

	fmt.Printf("watching PR #%d (interval %s, %d existing items)\n", prNumber, interval, len(knownIDs))

	var consecErrors int
	backoff := interval

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(backoff):
		}

		current, err := a.commentService.List(prNumber)
		if err != nil {
			consecErrors++
			fmt.Printf("error polling (attempt %d/%d): %v\n", consecErrors, watchMaxConsecErrors, err)
			if consecErrors >= watchMaxConsecErrors {
				return fmt.Errorf("commentService.List [pr=%d]: %d consecutive errors, last: %w",
					prNumber, consecErrors, err)
			}
			backoff = watchErrorBackoffBase * time.Duration(consecErrors)
			continue
		}

		// reset on success
		consecErrors = 0
		backoff = interval

		// detect new issue comments
		for _, c := range current.IssueComments {
			if !knownIDs[c.DatabaseID] {
				addKnownID(knownIDs, c.DatabaseID)
				fmt.Printf("\n--- new comment #%d by @%s at %s ---\n%s\n",
					c.DatabaseID, c.Author, c.CreatedAt, c.Body)
			}
		}

		// detect new reviews
		for _, r := range current.Reviews {
			if !knownIDs[r.DatabaseID] {
				addKnownID(knownIDs, r.DatabaseID)
				fmt.Printf("\n--- new review #%d (%s) by @%s at %s ---\n",
					r.DatabaseID, r.State, r.Author, r.CreatedAt)
				if r.Body != "" {
					fmt.Println(r.Body)
				}
				if r.CommentCount > 0 {
					fmt.Printf("(%d inline comments — run: contribute review %d --pr %d)\n",
						r.CommentCount, r.DatabaseID, prNumber)
				}
			}
		}
	}
}

// addKnownID adds id to the set, evicting the oldest entry when the cap is reached.
// This prevents knownIDs from growing unboundedly over long-running watch sessions.
func addKnownID(ids map[int64]bool, id int64) {
	if len(ids) >= watchMaxKnownIDs {
		// evict an arbitrary entry (map iteration order is random in Go)
		for old := range ids {
			delete(ids, old)
			break
		}
	}
	ids[id] = true
}

type watchPullRequestReader interface {
	Get(number int) (*prservice.Info, error)
}

type watchCommentReader interface {
	List(prNumber int) (*comment.CommentsResult, error)
}

type watchCheckRunReader interface {
	CheckRuns(ctx context.Context, owner, repo, ref string) ([]pr.CheckRun, error)
}

type watchOptions struct {
	pullRequestNumbers []int
	checkName          string
	interval           time.Duration
}

type watchServices struct {
	pullRequests watchPullRequestReader
	comments     watchCommentReader
	checkRuns    watchCheckRunReader
	owner        string
	repo         string
}

type watchPRState struct {
	lastSummary  string
	eventIDs     map[int64]struct{}
	eventsSeeded bool
}

func parseWatchPRNumbers(arguments []string, flagPR int) ([]int, error) {
	pullRequestNumbers := make([]int, 0, len(arguments)+1)
	if flagPR > 0 {
		pullRequestNumbers = append(pullRequestNumbers, flagPR)
	} else if flagPR < 0 {
		return nil, fmt.Errorf("%w [pr='%d']", ErrInvalidPRNumber, flagPR)
	}
	seen := make(map[int]struct{}, len(arguments)+1)
	for _, number := range pullRequestNumbers {
		seen[number] = struct{}{}
	}
	for _, argument := range arguments {
		number, err := strconv.Atoi(argument)
		if err != nil || number <= 0 || strconv.Itoa(number) != argument {
			return nil, fmt.Errorf("%w [pr='%s']", ErrInvalidPRNumber, argument)
		}
		if _, ok := seen[number]; ok {
			return nil, fmt.Errorf("%w [pr='%s']", ErrDuplicateWatchPR, argument)
		}
		seen[number] = struct{}{}
		pullRequestNumbers = append(pullRequestNumbers, number)
	}
	if len(pullRequestNumbers) > 30 {
		return nil, fmt.Errorf("%w [count=%d]", ErrTooManyWatchPRs, len(pullRequestNumbers))
	}
	return pullRequestNumbers, nil
}

func runWatch(ctx context.Context, options watchOptions, services watchServices, output io.Writer) error {
	// Keep one bounded event cache and last summary for each PR.
	states := make(map[int]*watchPRState, len(options.pullRequestNumbers))
	for _, number := range options.pullRequestNumbers {
		states[number] = &watchPRState{
			eventIDs: make(map[int64]struct{}),
		}
	}
	ticker := time.NewTicker(options.interval)
	defer ticker.Stop()

	var rememberedEvents int
	var failedRounds int
	var failureSince time.Time
	var firstFailure string
	failureReported := false
	for {
		// Poll every PR and report only status changes.
		allClosed := true
		roundFailed := false
		var firstRoundError error
		for _, number := range options.pullRequestNumbers {
			state := states[number]
			info, err := services.pullRequests.Get(number)
			if err != nil {
				roundFailed = true
				if firstRoundError == nil {
					firstRoundError = fmt.Errorf("prService.Get [number=%d]: %w", number, err)
				}
			} else if info == nil || info.State == "" {
				roundFailed = true
				if firstRoundError == nil {
					firstRoundError = fmt.Errorf("%w [pr=%d]", ErrWatchPRStateMissing, number)
				}
			} else {
				stateName := strings.ToUpper(info.State)
				if stateName != "CLOSED" && stateName != "MERGED" {
					allClosed = false
				}
				checkResult := "none"
				failedChecks := []string(nil)
				if info.HeadCommitSHA != "" {
					checkRuns, checkErr := services.checkRuns.CheckRuns(ctx, services.owner, services.repo, info.HeadCommitSHA)
					if checkErr != nil {
						roundFailed = true
						if firstRoundError == nil {
							firstRoundError = fmt.Errorf("checkRunService.CheckRuns [pr=%d headSHA='%s']: %w", number, info.HeadCommitSHA, checkErr)
						}
					} else {
						checkResult, failedChecks = watchCheckResult(checkRuns, info.HeadCommitSHA, options.checkName)
					}
				}
				headSHA := info.HeadCommitSHA
				if headSHA == "" {
					headSHA = "none"
				} else if len(headSHA) > 8 {
					headSHA = headSHA[:8]
				}
				reviewDecision := info.ReviewDecision
				if reviewDecision == "" {
					reviewDecision = "none"
				}
				mergeState := info.MergeState
				if mergeState == "" {
					mergeState = "none"
				}
				summary := "PR #" + strconv.Itoa(number) + " " + stateName + " head=" + headSHA + " review=" + reviewDecision + " merge=" + mergeState + " check=" + checkResult
				if len(failedChecks) > 0 {
					summary = summary + " failed=[" + strings.Join(failedChecks, ", ") + "]"
				}
				if summary != state.lastSummary {
					if _, writeErr := fmt.Fprintln(output, summary); writeErr != nil {
						return fmt.Errorf("fmt.Fprintln [output='watch summary']: %w", writeErr)
					}
					state.lastSummary = summary
				}
			}

			// Seed the first successful event list, then emit each new event once.
			comments, err := services.comments.List(number)
			if err != nil {
				roundFailed = true
				if firstRoundError == nil {
					firstRoundError = fmt.Errorf("commentService.List [pr=%d]: %w", number, err)
				}
				continue
			}
			if comments == nil {
				comments = &comment.CommentsResult{}
			}
			for _, issueComment := range comments.IssueComments {
				if strings.EqualFold(issueComment.Author, comments.ViewerLogin) {
					continue
				}
				added, rememberErr := rememberWatchEvent(state.eventIDs, issueComment.DatabaseID, &rememberedEvents)
				if rememberErr != nil {
					return fmt.Errorf("rememberWatchEvent [pr=%d commentID=%d]: %w", number, issueComment.DatabaseID, rememberErr)
				}
				if added && state.eventsSeeded {
					line := "PR #" + strconv.Itoa(number) + " comment by " + watchAuthor(issueComment.Author)
					if body := watchEventBody(issueComment.Body); body != "" {
						line = line + ": " + body
					}
					if _, writeErr := fmt.Fprintln(output, line); writeErr != nil {
						return fmt.Errorf("fmt.Fprintln [output='watch comment']: %w", writeErr)
					}
				}
			}
			for _, review := range comments.Reviews {
				if strings.EqualFold(review.Author, comments.ViewerLogin) {
					continue
				}
				added, rememberErr := rememberWatchEvent(state.eventIDs, review.DatabaseID, &rememberedEvents)
				if rememberErr != nil {
					return fmt.Errorf("rememberWatchEvent [pr=%d reviewID=%d]: %w", number, review.DatabaseID, rememberErr)
				}
				if added && state.eventsSeeded {
					line := "PR #" + strconv.Itoa(number) + " review " + review.State + " by " + watchAuthor(review.Author)
					if body := watchEventBody(review.Body); body != "" {
						line = line + ": " + body
					}
					if _, writeErr := fmt.Fprintln(output, line); writeErr != nil {
						return fmt.Errorf("fmt.Fprintln [output='watch review']: %w", writeErr)
					}
				}
			}
			state.eventsSeeded = true
		}

		// Log only sustained failures and announce recovery once.
		if roundFailed {
			if failedRounds == 0 {
				failureSince = time.Now().UTC()
				firstFailure = watchErrorLine(firstRoundError)
			}
			failedRounds++
			if failedRounds >= watchFailureThreshold && !failureReported {
				if _, err := fmt.Fprintf(output, "watch: GitHub failing since %s: %s\n", failureSince.Format(time.RFC3339), firstFailure); err != nil {
					return fmt.Errorf("fmt.Fprintf [output='watch failure']: %w", err)
				}
				failureReported = true
			}
		} else {
			if failureReported {
				if _, err := fmt.Fprintln(output, "watch: GitHub recovered"); err != nil {
					return fmt.Errorf("fmt.Fprintln [output='watch recovery']: %w", err)
				}
			}
			failedRounds = 0
			failureReported = false
			firstFailure = ""
		}
		// Exit only after a complete poll confirms every PR is closed.
		if !roundFailed && allClosed {
			return nil
		}

		// Wait for the next poll or signal cancellation.
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

func watchCheckResult(checkRuns []pr.CheckRun, headSHA, requiredCheck string) (string, []string) {
	latestByName := make(map[string]pr.CheckRun, len(checkRuns))
	for _, checkRun := range checkRuns {
		if checkRun.HeadSHA != headSHA {
			continue
		}
		if _, exists := latestByName[checkRun.Name]; !exists {
			latestByName[checkRun.Name] = checkRun
		}
	}
	failedNames := make([]string, 0)
	for name, checkRun := range latestByName {
		if checkRun.Status == "completed" && checkRun.Conclusion != "success" {
			failedNames = append(failedNames, name)
		}
	}
	sort.Strings(failedNames)
	checkRun, exists := latestByName[requiredCheck]
	if !exists {
		return "none", failedNames
	}
	if checkRun.Status != "completed" {
		return "pending", failedNames
	}
	if checkRun.Conclusion == "success" {
		return "pass", failedNames
	}
	return "fail", failedNames
}

func rememberWatchEvent(ids map[int64]struct{}, id int64, rememberedEvents *int) (bool, error) {
	if id == 0 {
		return false, nil
	}
	if _, exists := ids[id]; exists {
		return false, nil
	}
	if *rememberedEvents >= maxRememberedWatchEvents {
		return false, ErrWatchEventLimit
	}
	ids[id] = struct{}{}
	*rememberedEvents++
	return true, nil
}

func watchAuthor(author string) string {
	if author == "" {
		return "unknown"
	}
	return "@" + author
}

func watchEventBody(body string) string {
	body = strings.ReplaceAll(body, "\r\n", "\n")
	firstLine := strings.SplitN(body, "\n", 2)[0]
	firstLine = strings.ReplaceAll(firstLine, "\r", " ")
	firstLine = strings.ReplaceAll(firstLine, "\t", " ")
	return strings.TrimSpace(firstLine)
}

func watchErrorLine(err error) string {
	if err == nil {
		return "GitHub API request failed"
	}
	line := strings.SplitN(err.Error(), "\n", 2)[0]
	line = strings.ReplaceAll(line, "\r", " ")
	return strings.ReplaceAll(line, "\t", " ")
}
