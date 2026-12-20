package comment

import (
	"context"
	"fmt"
	"time"

	ghrest "github.com/google/go-github/v69/github"
	"github.com/samber/lo"
	"github.com/shurcooL/githubv4"

	graphql_model "github.com/ivanov-gv/contribute/internal/model/graphql"
	"github.com/ivanov-gv/contribute/internal/utils/format"
	"github.com/ivanov-gv/contribute/internal/utils/pagination"
)

const githubRESTPageSize = 100

// graphQLQuerier executes GraphQL queries
type graphQLQuerier interface {
	Query(ctx context.Context, q interface{}, variables map[string]interface{}) error
}

// issueCommenter creates top-level comments on issues/PRs
type issueCommenter interface {
	CreateComment(ctx context.Context, owner, repo string, number int, comment *ghrest.IssueComment) (*ghrest.IssueComment, *ghrest.Response, error)
	ListComments(ctx context.Context, owner, repo string, number int, opts *ghrest.IssueListCommentsOptions) ([]*ghrest.IssueComment, *ghrest.Response, error)
}

// pullRequestCommenter creates and replies to PR review comments and submits reviews
type pullRequestCommenter interface {
	CreateComment(ctx context.Context, owner, repo string, number int, comment *ghrest.PullRequestComment) (*ghrest.PullRequestComment, *ghrest.Response, error)
	CreateCommentInReplyTo(ctx context.Context, owner, repo string, number int, body string, commentID int64) (*ghrest.PullRequestComment, *ghrest.Response, error)
	CreateReview(ctx context.Context, owner, repo string, number int, review *ghrest.PullRequestReviewRequest) (*ghrest.PullRequestReview, *ghrest.Response, error)
	ListReviews(ctx context.Context, owner, repo string, number int, opts *ghrest.ListOptions) ([]*ghrest.PullRequestReview, *ghrest.Response, error)
}

// Service provides comment operations — GraphQL for full reads and REST for watch polling and writes.
type Service struct {
	gql          graphQLQuerier
	issues       issueCommenter
	pullRequests pullRequestCommenter
	owner        string
	repo         string
}

// NewService creates a new comment service
func NewService(gql graphQLQuerier, restClient *ghrest.Client, owner, repo string) *Service {
	return &Service{gql: gql, issues: restClient.Issues, pullRequests: restClient.PullRequests, owner: owner, repo: repo}
}

// IssueComment holds a top-level PR comment
type IssueComment struct {
	DatabaseID      int64
	Author          string
	Body            string
	CreatedAt       string
	IsMinimized     bool
	MinimizedReason string
	Reactions       []format.Reaction
}

// Review holds a PR review summary
type Review struct {
	DatabaseID      int64
	Author          string
	Body            string
	State           string // APPROVED, CHANGES_REQUESTED, COMMENTED, DISMISSED, PENDING
	CommitID        string
	CreatedAt       string
	CommentCount    int
	Reactions       []format.Reaction
	IsMinimized     bool
	MinimizedReason string
	IsHidden        bool   // true when IsMinimized or all associated threads are resolved
	HiddenReason    string // e.g. "Resolved"
}

// CommentsResult holds all comments and reviews for a PR
type CommentsResult struct {
	ViewerLogin   string
	IssueComments []IssueComment
	Reviews       []Review
}

// issueCommentNode is a single top-level comment node
type issueCommentNode struct {
	DatabaseID int64
	Author     struct {
		Login githubv4.String
	}
	Body            githubv4.String
	CreatedAt       githubv4.DateTime
	IsMinimized     githubv4.Boolean
	MinimizedReason githubv4.String
	Reactions       struct {
		Nodes []graphql_model.ReactionNode
	} `graphql:"reactions(first: 100)"`
}

// reviewNode is a single review node
type reviewNode struct {
	DatabaseID int64
	Author     struct {
		Login githubv4.String
	}
	Body            githubv4.String
	State           githubv4.String
	CreatedAt       githubv4.DateTime
	IsMinimized     githubv4.Boolean
	MinimizedReason githubv4.String
	Comments        struct {
		TotalCount githubv4.Int
	}
	Reactions struct {
		Nodes []graphql_model.ReactionNode
	} `graphql:"reactions(first: 100)"`
}

// reviewThreadCommentNode holds minimal comment data for thread-level hidden detection
type reviewThreadCommentNode struct {
	PullRequestReview *struct {
		DatabaseID int64
	}
}

// reviewThreadSummaryNode holds thread-level resolution and associated comments
type reviewThreadSummaryNode struct {
	IsResolved githubv4.Boolean
	Comments   struct {
		Nodes []reviewThreadCommentNode
	} `graphql:"comments(first: 50)"`
}

// commentsQuery defines the GraphQL query shape for listing all comments and reviews on a PR
type commentsQuery struct {
	Viewer struct {
		Login githubv4.String
	}
	Repository struct {
		PullRequest struct {
			Comments struct {
				Nodes    []issueCommentNode
				PageInfo pagination.PageInfo
			} `graphql:"comments(first: 100)"`
			Reviews struct {
				Nodes    []reviewNode
				PageInfo pagination.PageInfo
			} `graphql:"reviews(first: 100)"`
			ReviewThreads struct {
				Nodes    []reviewThreadSummaryNode
				PageInfo pagination.PageInfo
			} `graphql:"reviewThreads(first: 100)"`
		} `graphql:"pullRequest(number: $number)"`
	} `graphql:"repository(owner: $owner, name: $repo)"`
}

// issueCommentsPageQuery fetches additional pages of issue comments for a PR
type issueCommentsPageQuery struct {
	Repository struct {
		PullRequest struct {
			Comments struct {
				Nodes    []issueCommentNode
				PageInfo pagination.PageInfo
			} `graphql:"comments(first: 100, after: $cursor)"`
		} `graphql:"pullRequest(number: $number)"`
	} `graphql:"repository(owner: $owner, name: $repo)"`
}

// reviewsPageQuery fetches additional pages of reviews for a PR
type reviewsPageQuery struct {
	Repository struct {
		PullRequest struct {
			Reviews struct {
				Nodes    []reviewNode
				PageInfo pagination.PageInfo
			} `graphql:"reviews(first: 100, after: $cursor)"`
		} `graphql:"pullRequest(number: $number)"`
	} `graphql:"repository(owner: $owner, name: $repo)"`
}

// reviewThreadsPageQuery fetches additional pages of review threads for a PR
type reviewThreadsPageQuery struct {
	Repository struct {
		PullRequest struct {
			ReviewThreads struct {
				Nodes    []reviewThreadSummaryNode
				PageInfo pagination.PageInfo
			} `graphql:"reviewThreads(first: 100, after: $cursor)"`
		} `graphql:"pullRequest(number: $number)"`
	} `graphql:"repository(owner: $owner, name: $repo)"`
}

// List fetches all issue comments and reviews for a PR
func (s *Service) List(ctx context.Context, prNumber int) (*CommentsResult, error) {
	baseVars := map[string]interface{}{
		"owner":  githubv4.String(s.owner),
		"repo":   githubv4.String(s.repo),
		"number": githubv4.Int(prNumber), //nolint:gosec // PR numbers fit in int32
	}

	var query commentsQuery
	if err := s.gql.Query(ctx, &query, baseVars); err != nil {
		return nil, fmt.Errorf("gql.Query [pr=%d]: %w", prNumber, err)
	}

	pr := query.Repository.PullRequest
	allCommentNodes := pr.Comments.Nodes
	allReviewNodes := pr.Reviews.Nodes
	allThreadNodes := pr.ReviewThreads.Nodes

	// paginate issue comments
	for pi := pr.Comments.PageInfo; pi.HasMore(); {
		vars := map[string]interface{}{
			"owner":  githubv4.String(s.owner),
			"repo":   githubv4.String(s.repo),
			"number": githubv4.Int(prNumber), //nolint:gosec
			"cursor": pi.Cursor(),
		}
		var page issueCommentsPageQuery
		if err := s.gql.Query(ctx, &page, vars); err != nil {
			return nil, fmt.Errorf("gql.Query comments page [pr=%d]: %w", prNumber, err)
		}
		allCommentNodes = append(allCommentNodes, page.Repository.PullRequest.Comments.Nodes...)
		pi = page.Repository.PullRequest.Comments.PageInfo
	}

	// paginate reviews
	for pi := pr.Reviews.PageInfo; pi.HasMore(); {
		vars := map[string]interface{}{
			"owner":  githubv4.String(s.owner),
			"repo":   githubv4.String(s.repo),
			"number": githubv4.Int(prNumber), //nolint:gosec
			"cursor": pi.Cursor(),
		}
		var page reviewsPageQuery
		if err := s.gql.Query(ctx, &page, vars); err != nil {
			return nil, fmt.Errorf("gql.Query reviews page [pr=%d]: %w", prNumber, err)
		}
		allReviewNodes = append(allReviewNodes, page.Repository.PullRequest.Reviews.Nodes...)
		pi = page.Repository.PullRequest.Reviews.PageInfo
	}

	// paginate review threads
	for pi := pr.ReviewThreads.PageInfo; pi.HasMore(); {
		vars := map[string]interface{}{
			"owner":  githubv4.String(s.owner),
			"repo":   githubv4.String(s.repo),
			"number": githubv4.Int(prNumber), //nolint:gosec
			"cursor": pi.Cursor(),
		}
		var page reviewThreadsPageQuery
		if err := s.gql.Query(ctx, &page, vars); err != nil {
			return nil, fmt.Errorf("gql.Query review threads page [pr=%d]: %w", prNumber, err)
		}
		allThreadNodes = append(allThreadNodes, page.Repository.PullRequest.ReviewThreads.Nodes...)
		pi = page.Repository.PullRequest.ReviewThreads.PageInfo
	}

	issueComments := lo.Map(allCommentNodes, func(n issueCommentNode, _ int) IssueComment {
		return IssueComment{
			DatabaseID:      n.DatabaseID,
			Author:          string(n.Author.Login),
			Body:            string(n.Body),
			CreatedAt:       n.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
			IsMinimized:     bool(n.IsMinimized),
			MinimizedReason: string(n.MinimizedReason),
			Reactions:       graphql_model.MapReactions(n.Reactions.Nodes),
		}
	})

	// build map of review ID → whether all associated threads are resolved
	allThreadsResolved := computeAllThreadsResolved(allThreadNodes)

	var reviews []Review
	for _, n := range allReviewNodes {
		r := Review{
			DatabaseID:      n.DatabaseID,
			Author:          string(n.Author.Login),
			Body:            string(n.Body),
			State:           string(n.State),
			CreatedAt:       n.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
			CommentCount:    int(n.Comments.TotalCount),
			Reactions:       graphql_model.MapReactions(n.Reactions.Nodes),
			IsMinimized:     bool(n.IsMinimized),
			MinimizedReason: string(n.MinimizedReason),
		}
		// hidden detection: minimized by user OR all associated threads resolved
		if r.IsMinimized {
			r.IsHidden = true
			r.HiddenReason = format.EnumLabel(r.MinimizedReason)
			if r.HiddenReason == "" {
				r.HiddenReason = "hidden"
			}
		} else if resolved, ok := allThreadsResolved[n.DatabaseID]; ok && resolved {
			r.IsHidden = true
			r.HiddenReason = "Resolved"
		}
		reviews = append(reviews, r)
	}

	return &CommentsResult{
		ViewerLogin:   string(query.Viewer.Login),
		IssueComments: issueComments,
		Reviews:       reviews,
	}, nil
}

// ViewerLogin fetches the authenticated user's login for suppressing the watcher's own comments.
func (s *Service) ViewerLogin(ctx context.Context) (string, error) {
	var viewerQuery struct {
		Viewer struct {
			Login githubv4.String
		}
	}
	if err := s.gql.Query(ctx, &viewerQuery, nil); err != nil {
		return "", fmt.Errorf("s.gql.Query [query='viewer { login }']: %w", err)
	}
	return string(viewerQuery.Viewer.Login), nil
}

// ListForWatch fetches recent comments and the newest page of reviews for a watch round.
func (s *Service) ListForWatch(ctx context.Context, prNumber int, since time.Time, viewerLogin string) (*CommentsResult, error) {
	listOptions := &ghrest.IssueListCommentsOptions{
		Since: &since,
		ListOptions: ghrest.ListOptions{
			Page:    1,
			PerPage: githubRESTPageSize,
		},
	}
	var restIssueComments []*ghrest.IssueComment
	for {
		pageComments, response, err := s.issues.ListComments(ctx, s.owner, s.repo, prNumber, listOptions)
		if err != nil {
			return nil, fmt.Errorf("s.issues.ListComments [owner=%q repo=%q pr=%d page=%d since=%q]: %w",
				s.owner, s.repo, prNumber, listOptions.Page, since.UTC().Format(time.RFC3339), err)
		}
		restIssueComments = append(restIssueComments, pageComments...)
		if response == nil || response.NextPage == 0 {
			break
		}
		listOptions.Page = response.NextPage
	}

	restReviews, response, err := s.pullRequests.ListReviews(ctx, s.owner, s.repo, prNumber, &ghrest.ListOptions{
		Page:    1,
		PerPage: githubRESTPageSize,
	})
	if err != nil {
		return nil, fmt.Errorf("s.pullRequests.ListReviews [owner=%q repo=%q pr=%d page=1]: %w", s.owner, s.repo, prNumber, err)
	}
	if response != nil && response.LastPage > 1 {
		lastPage := response.LastPage
		restReviews, _, err = s.pullRequests.ListReviews(ctx, s.owner, s.repo, prNumber, &ghrest.ListOptions{
			Page:    lastPage,
			PerPage: githubRESTPageSize,
		})
		if err != nil {
			return nil, fmt.Errorf("s.pullRequests.ListReviews [owner=%q repo=%q pr=%d page=%d]: %w",
				s.owner, s.repo, prNumber, lastPage, err)
		}
	}

	issueComments := lo.FilterMap(restIssueComments, func(node *ghrest.IssueComment, _ int) (IssueComment, bool) {
		if node == nil {
			return IssueComment{}, false
		}
		return IssueComment{
			DatabaseID: node.GetID(),
			Author:     node.GetUser().GetLogin(),
			Body:       node.GetBody(),
			CreatedAt:  node.GetCreatedAt().UTC().Format("2006-01-02T15:04:05Z"),
		}, true
	})
	reviews := lo.FilterMap(restReviews, func(node *ghrest.PullRequestReview, _ int) (Review, bool) {
		if node == nil {
			return Review{}, false
		}
		return Review{
			DatabaseID: node.GetID(),
			Author:     node.GetUser().GetLogin(),
			Body:       node.GetBody(),
			State:      node.GetState(),
			CommitID:   node.GetCommitID(),
			CreatedAt:  node.GetSubmittedAt().UTC().Format("2006-01-02T15:04:05Z"),
		}, true
	})
	return &CommentsResult{
		ViewerLogin:   viewerLogin,
		IssueComments: issueComments,
		Reviews:       reviews,
	}, nil
}

// Post creates a new top-level comment on a PR via REST API
func (s *Service) Post(prNumber int, body string) (*IssueComment, error) {
	comment, _, err := s.issues.CreateComment(
		context.Background(), s.owner, s.repo, prNumber,
		&ghrest.IssueComment{Body: ghrest.Ptr(body)},
	)
	if err != nil {
		return nil, fmt.Errorf("Issues.CreateComment [pr=%d]: %w", prNumber, err)
	}
	return &IssueComment{
		DatabaseID: comment.GetID(),
		Author:     comment.GetUser().GetLogin(),
		Body:       comment.GetBody(),
		CreatedAt:  comment.GetCreatedAt().Format("2006-01-02T15:04:05Z"),
	}, nil
}

// PostInlineComment creates a new inline review comment on a specific file and line
func (s *Service) PostInlineComment(prNumber int, commitSHA, path, body string, line int, side string) (*IssueComment, error) {
	comment := &ghrest.PullRequestComment{
		Body:     ghrest.Ptr(body),
		CommitID: ghrest.Ptr(commitSHA),
		Path:     ghrest.Ptr(path),
		Line:     ghrest.Ptr(line),
	}
	if side != "" {
		comment.Side = ghrest.Ptr(side)
	}
	created, _, err := s.pullRequests.CreateComment(context.Background(), s.owner, s.repo, prNumber, comment)
	if err != nil {
		return nil, fmt.Errorf("PullRequests.CreateComment [pr=%d, path='%s', line=%d]: %w", prNumber, path, line, err)
	}
	return &IssueComment{
		DatabaseID: created.GetID(),
		Author:     created.GetUser().GetLogin(),
		Body:       created.GetBody(),
		CreatedAt:  created.GetCreatedAt().Format("2006-01-02T15:04:05Z"),
	}, nil
}

// ReplyToReviewComment posts a reply to an existing review comment in-thread via REST API
func (s *Service) ReplyToReviewComment(prNumber int, commentID int64, body string) (*IssueComment, error) {
	comment, _, err := s.pullRequests.CreateCommentInReplyTo(
		context.Background(), s.owner, s.repo, prNumber, body, commentID,
	)
	if err != nil {
		return nil, fmt.Errorf("PullRequests.CreateCommentInReplyTo [pr=%d, comment=%d]: %w", prNumber, commentID, err)
	}
	return &IssueComment{
		DatabaseID: comment.GetID(),
		Author:     comment.GetUser().GetLogin(),
		Body:       comment.GetBody(),
		CreatedAt:  comment.GetCreatedAt().Format("2006-01-02T15:04:05Z"),
	}, nil
}

// SubmitReview creates a new review on a PR with the given event and optional body.
// Valid events: APPROVE, REQUEST_CHANGES, COMMENT.
func (s *Service) SubmitReview(prNumber int, event, body string) (int64, error) {
	review := &ghrest.PullRequestReviewRequest{
		Event: ghrest.Ptr(event),
	}
	if body != "" {
		review.Body = ghrest.Ptr(body)
	}
	created, _, err := s.pullRequests.CreateReview(context.Background(), s.owner, s.repo, prNumber, review)
	if err != nil {
		return 0, fmt.Errorf("PullRequests.CreateReview [pr=%d, event='%s']: %w", prNumber, event, err)
	}
	return created.GetID(), nil
}

// FilterByID returns a CommentsResult containing only the comment or review with the given database ID
func (r *CommentsResult) FilterByID(id int64) *CommentsResult {
	for _, c := range r.IssueComments {
		if c.DatabaseID == id {
			return &CommentsResult{
				ViewerLogin:   r.ViewerLogin,
				IssueComments: []IssueComment{c},
			}
		}
	}
	for _, rev := range r.Reviews {
		if rev.DatabaseID == id {
			return &CommentsResult{
				ViewerLogin: r.ViewerLogin,
				Reviews:     []Review{rev},
			}
		}
	}
	return nil
}

// computeAllThreadsResolved returns a map from review database ID to whether ALL
// threads where that review has the ROOT comment are resolved.
// Only considers threads where the first comment belongs to the review.
// A review with no root threads is not included in the map.
func computeAllThreadsResolved(threads []reviewThreadSummaryNode) map[int64]bool {
	type status struct {
		hasRootThreads bool
		allResolved    bool
	}
	reviewStatus := make(map[int64]*status)

	for _, t := range threads {
		if len(t.Comments.Nodes) == 0 {
			continue
		}
		// only the review that owns the root comment (first in thread) counts
		root := t.Comments.Nodes[0]
		if root.PullRequestReview == nil {
			continue
		}
		reviewID := root.PullRequestReview.DatabaseID
		s, ok := reviewStatus[reviewID]
		if !ok {
			s = &status{allResolved: true}
			reviewStatus[reviewID] = s
		}
		s.hasRootThreads = true
		if !bool(t.IsResolved) {
			s.allResolved = false
		}
	}

	result := make(map[int64]bool)
	for id, s := range reviewStatus {
		if s.hasRootThreads {
			result[id] = s.allResolved
		}
	}
	return result
}
