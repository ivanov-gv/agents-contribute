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
	watchCommentSinceOverlap = 5 * time.Second
	maxWatchPullRequests     = 30
	watchHeadSHAPrefixLength = 8
	watchFirstLineParts      = 2
)

func (a *app) newWatchCmd() *cobra.Command {
	var prNumber int
	var intervalStr string
	var checkName string

	cmd := &cobra.Command{
		Use:   "watch [<pr>...]",
		Short: "Poll one or more PRs for status and activity changes",
		Long:  "Polls PR state, checks, comments, and reviews at a regular interval. With one --pr and no other options, the legacy activity-only watch is retained.",
		Args:  cobra.MaximumNArgs(maxWatchPullRequests),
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
				if err := a.watchLoop(ctx, number, interval); err != nil {
					return fmt.Errorf("a.watchLoop [pr=%d interval=%s]: %w", number, interval, err)
				}
				return nil
			}

			pullRequestNumbers, err := parseWatchPRNumbers(args, prNumber)
			if err != nil {
				return fmt.Errorf("parseWatchPRNumbers [arguments=%q flagPR=%d]: %w", args, prNumber, err)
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
			err = runWatch(ctx, watchOptions{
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
			if err != nil {
				return fmt.Errorf("runWatch [prs=%v]: %w", pullRequestNumbers, err)
			}
			return nil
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
	lastCommentFetchAt := time.Now()
	viewerLogin, err := a.commentService.ViewerLogin(ctx)
	if err != nil {
		return fmt.Errorf("commentService.ViewerLogin: %w", err)
	}
	known, err := a.commentService.ListForWatch(ctx, prNumber, lastCommentFetchAt.Add(-watchCommentSinceOverlap), viewerLogin)
	if err != nil {
		return fmt.Errorf("commentService.ListForWatch [pr=%d]: %w", prNumber, err)
	}

	// build set of known comment/review IDs (capped ring-buffer style)
	knownIDs := make(map[int64]bool)
	knownIDOrder := make([]int64, 0, watchMaxKnownIDs)
	knownIDOrderHead := 0
	for _, c := range known.IssueComments {
		addKnownID(knownIDs, c.DatabaseID, &knownIDOrder, &knownIDOrderHead)
	}
	for _, r := range known.Reviews {
		addKnownID(knownIDs, r.DatabaseID, &knownIDOrder, &knownIDOrderHead)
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

		commentFetchStartedAt := time.Now()
		current, err := a.commentService.ListForWatch(ctx, prNumber, lastCommentFetchAt.Add(-watchCommentSinceOverlap), viewerLogin)
		if err != nil {
			consecErrors++
			fmt.Printf("error polling (attempt %d/%d): %v\n", consecErrors, watchMaxConsecErrors, err)
			if consecErrors >= watchMaxConsecErrors {
				return fmt.Errorf("commentService.ListForWatch [pr=%d]: %d consecutive errors, last: %w",
					prNumber, consecErrors, err)
			}
			backoff = watchErrorBackoffBase * time.Duration(consecErrors)
			continue
		}
		lastCommentFetchAt = commentFetchStartedAt

		// reset on success
		consecErrors = 0
		backoff = interval

		// detect new issue comments
		for _, c := range current.IssueComments {
			if current.ViewerLogin != "" && sameWatchAuthor(c.Author, current.ViewerLogin) {
				continue
			}
			if addKnownID(knownIDs, c.DatabaseID, &knownIDOrder, &knownIDOrderHead) {
				fmt.Printf("\n--- new comment #%d by @%s at %s ---\n%s\n",
					c.DatabaseID, c.Author, c.CreatedAt, c.Body)
			}
		}

		// detect new reviews
		for _, r := range current.Reviews {
			if current.ViewerLogin != "" && sameWatchAuthor(r.Author, current.ViewerLogin) {
				continue
			}
			if addKnownID(knownIDs, r.DatabaseID, &knownIDOrder, &knownIDOrderHead) {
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

// addKnownID adds an unseen ID and evicts the oldest entry when the cap is reached.
func addKnownID(ids map[int64]bool, id int64, order *[]int64, orderHead *int) bool {
	if ids[id] {
		return false
	}
	if len(ids) >= watchMaxKnownIDs {
		oldestID := (*order)[*orderHead]
		delete(ids, oldestID)
		*orderHead++
	}
	ids[id] = true
	*order = append(*order, id)
	if *orderHead >= watchMaxKnownIDs/2 && *orderHead*2 >= len(*order) {
		*order = append([]int64(nil), (*order)[*orderHead:]...)
		*orderHead = 0
	}
	return true
}

type watchPullRequestReader interface {
	Get(ctx context.Context, number int) (*prservice.Info, error)
}

type watchCommentReader interface {
	ViewerLogin(ctx context.Context) (string, error)
	ListForWatch(ctx context.Context, prNumber int, since time.Time, viewerLogin string) (*comment.CommentsResult, error)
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
	lastSummary        string
	lastCommentFetchAt time.Time
	eventIDs           map[int64]struct{}
	eventsSeeded       bool
}

type watchEventReference struct {
	pullRequestNumber int
	id                int64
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
		if err != nil {
			return nil, fmt.Errorf("%w [pr='%s']: strconv.Atoi [s='%s']: %w", ErrInvalidPRNumber, argument, argument, err)
		}
		if number <= 0 || strconv.Itoa(number) != argument {
			return nil, fmt.Errorf("%w [pr='%s']", ErrInvalidPRNumber, argument)
		}
		if _, ok := seen[number]; ok {
			return nil, fmt.Errorf("%w [pr='%s']", ErrDuplicateWatchPR, argument)
		}
		seen[number] = struct{}{}
		pullRequestNumbers = append(pullRequestNumbers, number)
	}
	if len(pullRequestNumbers) > maxWatchPullRequests {
		return nil, fmt.Errorf("%w [count=%d]", ErrTooManyWatchPRs, len(pullRequestNumbers))
	}
	return pullRequestNumbers, nil
}

func runWatch(ctx context.Context, options watchOptions, services watchServices, output io.Writer) error {
	viewerLogin, err := services.comments.ViewerLogin(ctx)
	if err != nil {
		return fmt.Errorf("services.comments.ViewerLogin: %w", err)
	}
	watchStartedAt := time.Now()
	// Keep one bounded event cache and last summary for each PR.
	states := make(map[int]*watchPRState, len(options.pullRequestNumbers))
	for _, number := range options.pullRequestNumbers {
		states[number] = &watchPRState{
			lastCommentFetchAt: watchStartedAt,
			eventIDs:           make(map[int64]struct{}),
		}
	}
	ticker := time.NewTicker(options.interval)
	defer ticker.Stop()

	eventOrder := make([]watchEventReference, 0, maxRememberedWatchEvents)
	eventOrderHead := 0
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
			since := state.lastCommentFetchAt.Add(-watchCommentSinceOverlap)
			info, err := services.pullRequests.Get(ctx, number)
			checkResult := watchCheckNone
			failedChecks := []string(nil)
			checkRunsSucceeded := true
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
				if info.HeadCommitSHA != "" {
					checkRuns, checkErr := services.checkRuns.CheckRuns(ctx, services.owner, services.repo, info.HeadCommitSHA)
					if checkErr != nil {
						checkRunsSucceeded = false
						roundFailed = true
						if firstRoundError == nil {
							firstRoundError = fmt.Errorf("checkRunService.CheckRuns [pr=%d headSHA='%s']: %w", number, info.HeadCommitSHA, checkErr)
						}
					} else {
						checkResult, failedChecks = watchCheckResult(checkRuns, info.HeadCommitSHA, options.checkName)
					}
				}
			}

			// Seed the first successful event list, then emit each new event once.
			// Each PR round uses one GraphQL request and up to four REST requests when comments fit on one page; extra comment pages add requests.
			commentFetchStartedAt := time.Now()
			comments, err := services.comments.ListForWatch(ctx, number, since, viewerLogin)
			commentsLoaded := err == nil
			if err != nil {
				roundFailed = true
				if firstRoundError == nil {
					firstRoundError = fmt.Errorf("commentService.ListForWatch [pr=%d since='%s']: %w", number, since.UTC().Format(time.RFC3339), err)
				}
			} else if comments == nil {
				comments = &comment.CommentsResult{}
			}
			if commentsLoaded {
				state.lastCommentFetchAt = commentFetchStartedAt
			}
			if info != nil && info.State != "" && checkRunsSucceeded && (info.ReviewDecision != "" || commentsLoaded) {
				stateName := strings.ToUpper(info.State)
				headSHA := info.HeadCommitSHA
				if headSHA == "" {
					headSHA = "none"
				} else if len(headSHA) > watchHeadSHAPrefixLength {
					headSHA = headSHA[:watchHeadSHAPrefixLength]
				}
				reviewDecision := info.ReviewDecision
				if commentsLoaded {
					reviewDecision = watchReviewDisplay(info.ReviewDecision, comments.Reviews, info.HeadCommitSHA)
				} else if reviewDecision == "" {
					reviewDecision = watchReviewDecision(comments.Reviews)
				}
				mergeState := info.MergeState
				if mergeState == "" {
					mergeState = "none"
				}
				summary := "PR #" + strconv.Itoa(number) + " " + stateName + " head=" + headSHA + " review=" + reviewDecision + " merge=" + mergeState + " check=" + string(checkResult)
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
			if err != nil {
				continue
			}
			for _, issueComment := range comments.IssueComments {
				if comments.ViewerLogin != "" && sameWatchAuthor(issueComment.Author, comments.ViewerLogin) {
					continue
				}
				added := rememberWatchEvent(states, number, issueComment.DatabaseID, &eventOrder, &eventOrderHead)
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
				if comments.ViewerLogin != "" && sameWatchAuthor(review.Author, comments.ViewerLogin) {
					continue
				}
				added := rememberWatchEvent(states, number, review.DatabaseID, &eventOrder, &eventOrderHead)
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

type watchCheckStatus string

const (
	watchCheckNone    watchCheckStatus = "none"
	watchCheckPending watchCheckStatus = "pending"
	watchCheckPass    watchCheckStatus = "pass"
	watchCheckFail    watchCheckStatus = "fail"
)

func watchCheckResult(checkRuns []pr.CheckRun, headSHA, requiredCheck string) (watchCheckStatus, []string) {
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
		if strings.EqualFold(checkRun.Status, "completed") && !passingCheckConclusion(checkRun.Conclusion) {
			failedNames = append(failedNames, name)
		}
	}
	sort.Strings(failedNames)
	checkRun, exists := latestByName[requiredCheck]
	if !exists {
		return watchCheckNone, failedNames
	}
	if !strings.EqualFold(checkRun.Status, "completed") {
		return watchCheckPending, failedNames
	}
	if passingCheckConclusion(checkRun.Conclusion) {
		return watchCheckPass, failedNames
	}
	return watchCheckFail, failedNames
}

func passingCheckConclusion(conclusion string) bool {
	switch strings.ToLower(conclusion) {
	case "success", "skipped", "neutral":
		return true
	default:
		return false
	}
}

func rememberWatchEvent(states map[int]*watchPRState, pullRequestNumber int, id int64, eventOrder *[]watchEventReference, eventOrderHead *int) bool {
	state := states[pullRequestNumber]
	if _, exists := state.eventIDs[id]; exists {
		return false
	}
	if len(*eventOrder)-*eventOrderHead >= maxRememberedWatchEvents {
		oldest := (*eventOrder)[*eventOrderHead]
		delete(states[oldest.pullRequestNumber].eventIDs, oldest.id)
		*eventOrderHead++
	}
	state.eventIDs[id] = struct{}{}
	*eventOrder = append(*eventOrder, watchEventReference{pullRequestNumber: pullRequestNumber, id: id})
	if *eventOrderHead >= 1024 && *eventOrderHead*2 >= len(*eventOrder) {
		*eventOrder = append([]watchEventReference(nil), (*eventOrder)[*eventOrderHead:]...)
		*eventOrderHead = 0
	}
	return true
}

const shortCommitSHALength = 7

func watchReviewDecision(reviews []comment.Review) string {
	return watchReviewDecisionFromLatestReviews(latestWatchReviewsByReviewer(reviews), "")
}

// watchReviewDisplay replaces GitHub's decision with a commit-qualified decision when the review state applies to an older commit.
func watchReviewDisplay(gitHubDecision string, reviews []comment.Review, headSHA string) string {
	isApprovedDecision := strings.EqualFold(gitHubDecision, "APPROVED")
	isChangesRequestedDecision := strings.EqualFold(gitHubDecision, "CHANGES_REQUESTED")
	if gitHubDecision != "" && !isApprovedDecision && !isChangesRequestedDecision {
		return gitHubDecision
	}
	if isApprovedDecision && headSHA == "" {
		return gitHubDecision
	}
	latestByReviewer := latestWatchReviewsByReviewer(reviews)
	_, hasChangesRequested := latestWatchReviewWithState(latestByReviewer, "CHANGES_REQUESTED")
	if isChangesRequestedDecision && !hasChangesRequested {
		return gitHubDecision
	}
	if gitHubDecision == "" || isChangesRequestedDecision || hasChangesRequested {
		return watchReviewDecisionFromLatestReviews(latestByReviewer, headSHA)
	}
	hasApprovalOnHead, latestApprovalCommitID := latestWatchApprovalCommit(latestByReviewer, headSHA)
	if hasApprovalOnHead || latestApprovalCommitID == "" {
		return gitHubDecision
	}
	return "APPROVED@" + shortCommitSHA(latestApprovalCommitID)
}

func watchReviewDecisionFromLatestReviews(latestByReviewer map[string]comment.Review, headSHA string) string {
	changesRequestedReview, hasChangesRequested := latestWatchReviewWithState(latestByReviewer, "CHANGES_REQUESTED")
	if hasChangesRequested {
		if headSHA != "" && changesRequestedReview.CommitID != "" && !sameWatchCommit(changesRequestedReview.CommitID, headSHA) {
			return "CHANGES_REQUESTED@" + shortCommitSHA(changesRequestedReview.CommitID)
		}
		return "CHANGES_REQUESTED"
	}
	_, hasApproval := latestWatchReviewWithState(latestByReviewer, "APPROVED")
	if !hasApproval {
		return "none"
	}
	if headSHA == "" {
		return "APPROVED"
	}
	hasApprovalOnHead, latestApprovalCommitID := latestWatchApprovalCommit(latestByReviewer, headSHA)
	if hasApprovalOnHead {
		return "APPROVED"
	}
	if latestApprovalCommitID == "" {
		return "APPROVED"
	}
	return "APPROVED@" + shortCommitSHA(latestApprovalCommitID)
}

func latestWatchReviewsByReviewer(reviews []comment.Review) map[string]comment.Review {
	latestByReviewer := make(map[string]comment.Review, len(reviews))
	for _, review := range reviews {
		if strings.EqualFold(review.State, "PENDING") || strings.EqualFold(review.State, "COMMENTED") {
			continue
		}
		reviewerLogin := strings.ToLower(review.Author)
		if reviewerLogin == "" {
			reviewerLogin = strconv.FormatInt(review.DatabaseID, 10)
		}
		latestReview, exists := latestByReviewer[reviewerLogin]
		if !exists || review.CreatedAt > latestReview.CreatedAt || review.CreatedAt == latestReview.CreatedAt && review.DatabaseID > latestReview.DatabaseID {
			latestByReviewer[reviewerLogin] = review
		}
	}
	return latestByReviewer
}

func latestWatchReviewWithState(latestByReviewer map[string]comment.Review, state string) (comment.Review, bool) {
	found := false
	latestReview := comment.Review{}
	for _, review := range latestByReviewer {
		if !strings.EqualFold(review.State, state) {
			continue
		}
		if !found || review.CreatedAt > latestReview.CreatedAt || review.CreatedAt == latestReview.CreatedAt && review.DatabaseID > latestReview.DatabaseID {
			latestReview = review
			found = true
		}
	}
	return latestReview, found
}

// latestWatchApprovalCommit reports whether the head has an approval that is still its
// reviewer's latest state and returns the commit of the latest such approval.
// Older approvals stay visible only when no current approval is on the head.
func latestWatchApprovalCommit(latestByReviewer map[string]comment.Review, headSHA string) (bool, string) {
	hasApprovalOnHead := false
	hasLatestApproval := false
	latestApprovalCommitID := ""
	latestApprovalCreatedAt := ""
	latestApprovalDatabaseID := int64(0)
	for _, review := range latestByReviewer {
		if !strings.EqualFold(review.State, "APPROVED") {
			continue
		}
		if sameWatchCommit(review.CommitID, headSHA) {
			hasApprovalOnHead = true
		}
		if !hasLatestApproval || review.CreatedAt > latestApprovalCreatedAt || review.CreatedAt == latestApprovalCreatedAt && review.DatabaseID > latestApprovalDatabaseID {
			latestApprovalCommitID = review.CommitID
			latestApprovalCreatedAt = review.CreatedAt
			latestApprovalDatabaseID = review.DatabaseID
			hasLatestApproval = true
		}
	}
	return hasApprovalOnHead, latestApprovalCommitID
}

func sameWatchCommit(commitID, headSHA string) bool {
	if commitID == "" || headSHA == "" {
		return false
	}
	return strings.EqualFold(commitID, headSHA)
}

func shortCommitSHA(commitSHA string) string {
	if len(commitSHA) > shortCommitSHALength {
		return commitSHA[:shortCommitSHALength]
	}
	return commitSHA
}

func sameWatchAuthor(author, viewerLogin string) bool {
	authorSlug := strings.TrimSuffix(strings.TrimPrefix(strings.ToLower(author), "app/"), "[bot]")
	viewerSlug := strings.TrimSuffix(strings.TrimPrefix(strings.ToLower(viewerLogin), "app/"), "[bot]")
	return authorSlug == viewerSlug
}

func watchAuthor(author string) string {
	if author == "" {
		return "unknown"
	}
	return "@" + author
}

func watchEventBody(body string) string {
	body = strings.ReplaceAll(body, "\r\n", "\n")
	firstLine := strings.SplitN(body, "\n", watchFirstLineParts)[0]
	firstLine = strings.ReplaceAll(firstLine, "\r", " ")
	firstLine = strings.ReplaceAll(firstLine, "\t", " ")
	return strings.TrimSpace(firstLine)
}

func watchErrorLine(err error) string {
	if err == nil {
		return "GitHub API request failed"
	}
	line := strings.SplitN(err.Error(), "\n", watchFirstLineParts)[0]
	line = strings.ReplaceAll(line, "\r", " ")
	return strings.ReplaceAll(line, "\t", " ")
}
