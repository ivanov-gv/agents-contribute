package github

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	ghrest "github.com/google/go-github/v69/github"
	"github.com/shurcooL/githubv4"

	prmodel "github.com/ivanov-gv/contribute/internal/model/pr"
)

const (
	githubAPIVersionHeader = "X-GitHub-Api-Version"
	githubPerPage          = 100
)

// MergeClient makes GitHub API calls used to validate and merge pull requests.
type MergeClient struct {
	graphql *githubv4.Client
	rest    *ghrest.Client
}

// NewMergeClient creates a client for the GraphQL and REST merge APIs.
func NewMergeClient(graphql *githubv4.Client, rest *ghrest.Client) *MergeClient {
	return &MergeClient{graphql: graphql, rest: rest}
}

// ViewerLogin returns the authenticated user's login from GraphQL.
func (c *MergeClient) ViewerLogin(ctx context.Context) (string, error) {
	var query struct {
		Viewer struct {
			Login githubv4.String
		}
	}
	if err := c.graphql.Query(ctx, &query, nil); err != nil {
		return "", fmt.Errorf("graphql.Query [query='viewer { login }']: %w", err)
	}
	return string(query.Viewer.Login), nil
}

// PullRequest returns the REST pull request fields needed for merge validation.
func (c *MergeClient) PullRequest(ctx context.Context, owner, repo string, number int) (prmodel.PullRequest, error) {
	response, _, err := c.rest.PullRequests.Get(ctx, owner, repo, number)
	if err != nil {
		return prmodel.PullRequest{}, fmt.Errorf("c.rest.PullRequests.Get [owner='%s' repo='%s' number=%d]: %w", owner, repo, number, err)
	}

	pullRequest := prmodel.PullRequest{State: response.GetState()}
	if head := response.GetHead(); head != nil {
		pullRequest.HeadSHA = head.GetSHA()
	}
	if base := response.GetBase(); base != nil {
		pullRequest.BaseBranch = base.GetRef()
	}
	if author := response.GetUser(); author != nil {
		pullRequest.Author = author.GetLogin()
	}
	return pullRequest, nil
}

// Reviews returns all submitted reviews for a pull request.
func (c *MergeClient) Reviews(ctx context.Context, owner, repo string, number int) ([]prmodel.Review, error) {
	reviews := make([]prmodel.Review, 0)
	options := &ghrest.ListOptions{PerPage: githubPerPage}
	for {
		responseReviews, response, err := c.rest.PullRequests.ListReviews(ctx, owner, repo, number, options)
		if err != nil {
			return nil, fmt.Errorf("c.rest.PullRequests.ListReviews [owner='%s' repo='%s' number=%d page=%d]: %w", owner, repo, number, options.Page, err)
		}
		for _, review := range responseReviews {
			if review == nil {
				continue
			}
			author := ""
			if user := review.GetUser(); user != nil {
				author = user.GetLogin()
			}
			reviews = append(reviews, prmodel.Review{
				Author:      author,
				State:       review.GetState(),
				CommitSHA:   review.GetCommitID(),
				SubmittedAt: review.GetSubmittedAt().Time,
			})
		}
		if response.NextPage == 0 {
			return reviews, nil
		}
		options.Page = response.NextPage
	}
}

// CheckRuns returns all check runs associated with a Git reference.
func (c *MergeClient) CheckRuns(ctx context.Context, owner, repo, ref string) ([]prmodel.CheckRun, error) {
	checkRuns := make([]prmodel.CheckRun, 0)
	options := &ghrest.ListCheckRunsOptions{ListOptions: ghrest.ListOptions{PerPage: githubPerPage}}
	for {
		checkRunResults, response, err := c.rest.Checks.ListCheckRunsForRef(ctx, owner, repo, ref, options)
		if err != nil {
			return nil, fmt.Errorf("c.rest.Checks.ListCheckRunsForRef [owner='%s' repo='%s' ref='%s' page=%d]: %w", owner, repo, ref, options.Page, err)
		}
		for _, checkRun := range checkRunResults.CheckRuns {
			if checkRun == nil {
				continue
			}
			appID := prmodel.AppID(0)
			appSlug := ""
			if app := checkRun.GetApp(); app != nil {
				appID = prmodel.AppID(app.GetID())
				appSlug = app.GetSlug()
			}
			checkRuns = append(checkRuns, prmodel.CheckRun{
				Name:       checkRun.GetName(),
				HeadSHA:    checkRun.GetHeadSHA(),
				Status:     checkRun.GetStatus(),
				Conclusion: checkRun.GetConclusion(),
				AppID:      appID,
				AppSlug:    appSlug,
			})
		}
		if response.NextPage == 0 {
			return checkRuns, nil
		}
		options.Page = response.NextPage
	}
}

// HasStack reports whether the pull request has a non-null stack field.
func (c *MergeClient) HasStack(ctx context.Context, owner, repo string, number int) (bool, error) {
	path := fmt.Sprintf("repos/%s/%s/pulls/%d", owner, repo, number)
	request, err := c.rest.NewRequest(http.MethodGet, path, nil)
	if err != nil {
		return false, fmt.Errorf("c.rest.NewRequest [method='%s' url='%s']: %w", http.MethodGet, path, err)
	}
	request.Header.Set(githubAPIVersionHeader, "2026-03-10")

	var response struct {
		Stack json.RawMessage `json:"stack"`
	}
	if _, err := c.rest.Do(ctx, request, &response); err != nil {
		return false, fmt.Errorf("c.rest.Do [method='%s' url='%s']: %w", http.MethodGet, path, err)
	}
	return len(response.Stack) > 0 && !bytes.Equal(bytes.TrimSpace(response.Stack), []byte("null")), nil
}

// Merge squashes a pull request only if its head still matches the expected SHA.
func (c *MergeClient) Merge(ctx context.Context, owner, repo string, number int, headSHA string) (string, error) {
	response, _, err := c.rest.PullRequests.Merge(ctx, owner, repo, number, "", &ghrest.PullRequestOptions{
		SHA:         headSHA,
		MergeMethod: "squash",
	})
	if err != nil {
		return "", fmt.Errorf("c.rest.PullRequests.Merge [owner='%s' repo='%s' number=%d sha='%s']: %w", owner, repo, number, headSHA, err)
	}
	if !response.GetMerged() {
		return "", fmt.Errorf("%w [owner='%s' repo='%s' number=%d]", ErrMergeNotConfirmed, owner, repo, number)
	}
	return response.GetSHA(), nil
}
