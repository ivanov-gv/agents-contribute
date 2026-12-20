package github

import (
	"context"
	"fmt"

	ghrest "github.com/google/go-github/v69/github"

	workflowmodel "github.com/ivanov-gv/contribute/internal/model/workflow"
)

const workflowRunsPerPage = 100

// WorkflowClient lists GitHub Actions workflow runs.
type WorkflowClient struct {
	rest *ghrest.Client
}

// NewWorkflowClient creates a client for GitHub Actions workflow runs.
func NewWorkflowClient(rest *ghrest.Client) *WorkflowClient {
	return &WorkflowClient{rest: rest}
}

// RunsForCommit returns workflow runs for a commit, optionally filtered by workflow name.
func (c *WorkflowClient) RunsForCommit(ctx context.Context, owner, repo, headSHA, workflowName string) ([]workflowmodel.Run, error) {
	runs := make([]workflowmodel.Run, 0)
	options := &ghrest.ListWorkflowRunsOptions{
		HeadSHA:     headSHA,
		ListOptions: ghrest.ListOptions{PerPage: workflowRunsPerPage},
	}
	for {
		workflowRuns, response, err := c.rest.Actions.ListRepositoryWorkflowRuns(ctx, owner, repo, options)
		if err != nil {
			return nil, fmt.Errorf("c.rest.Actions.ListRepositoryWorkflowRuns [owner='%s' repo='%s' headSHA='%s' page=%d]: %w", owner, repo, headSHA, options.Page, err)
		}
		for _, workflowRun := range workflowRuns.WorkflowRuns {
			if workflowRun == nil || workflowName != "" && workflowRun.GetName() != workflowName {
				continue
			}
			createdAt := workflowRun.GetCreatedAt()
			runs = append(runs, workflowmodel.Run{
				Name:       workflowRun.GetName(),
				Status:     workflowRun.GetStatus(),
				Conclusion: workflowRun.GetConclusion(),
				URL:        workflowRun.GetHTMLURL(),
				RunNumber:  workflowRun.GetRunNumber(),
				CreatedAt:  createdAt.Time,
			})
		}
		if response.NextPage == 0 {
			return runs, nil
		}
		options.Page = response.NextPage
	}
}
