package github

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"

	ghrest "github.com/google/go-github/v69/github"
	"github.com/shurcooL/githubv4"
)

const milestonesPerPage = 100

// IssueClient makes GitHub API calls used to create issues and update their metadata.
type IssueClient struct {
	graphql *githubv4.Client
	rest    *ghrest.Client
}

// NewIssueClient creates a client for the GraphQL and REST issue APIs.
func NewIssueClient(graphql *githubv4.Client, rest *ghrest.Client) *IssueClient {
	return &IssueClient{graphql: graphql, rest: rest}
}

// CreateIssue creates an issue and returns its number and URL.
func (c *IssueClient) CreateIssue(ctx context.Context, owner, repo, title, body string, labels []string, milestone string) (int, string, error) {
	var milestoneNumber *int
	if milestone != "" {
		resolvedNumber, err := c.findMilestoneNumber(ctx, owner, repo, milestone)
		if err != nil {
			return 0, "", fmt.Errorf("c.findMilestoneNumber [milestone=%q]: %w", milestone, err)
		}
		milestoneNumber = &resolvedNumber
	}

	request := &ghrest.IssueRequest{Title: &title, Body: &body}
	if len(labels) > 0 {
		request.Labels = &labels
	}
	if milestoneNumber != nil {
		request.Milestone = milestoneNumber
	}

	createdIssue, _, err := c.rest.Issues.Create(ctx, owner, repo, request)
	if err != nil {
		return 0, "", fmt.Errorf("c.rest.Issues.Create [owner=%q repo=%q title=%q]: %w", owner, repo, title, err)
	}
	if createdIssue == nil {
		return 0, "", fmt.Errorf("%w [owner=%q repo=%q response=nil]", ErrCreatedIssueResponseEmpty, owner, repo)
	}
	createdNumber := createdIssue.GetNumber()
	createdURL := createdIssue.GetHTMLURL()
	if createdNumber <= 0 || createdURL == "" {
		return 0, "", fmt.Errorf("%w [owner=%q repo=%q number=%d url=%q]", ErrCreatedIssueResponseEmpty, owner, repo, createdNumber, createdURL)
	}
	return createdNumber, createdURL, nil
}

type issueParentQuery struct {
	Repository struct {
		Parent struct {
			DatabaseID int64
		} `graphql:"parent: issue(number: $parentNumber)"`
		Child struct {
			DatabaseID int64
			Parent     struct {
				Number githubv4.Int
			}
		} `graphql:"child: issue(number: $childNumber)"`
	} `graphql:"repository(owner: $owner, name: $repo)"`
}

func issueNumberToGraphQLInt(number int) (githubv4.Int, error) {
	if number < math.MinInt32 || number > math.MaxInt32 {
		return 0, fmt.Errorf("%w [value=%d]", ErrIssueNumberOutOfRange, number)
	}
	return githubv4.Int(number), nil
}

// SetIssueParent assigns a parent issue, replacing a different existing parent.
func (c *IssueClient) SetIssueParent(ctx context.Context, owner, repo string, childNumber, parentNumber int) error {
	childGraphQLNumber, err := issueNumberToGraphQLInt(childNumber)
	if err != nil {
		return fmt.Errorf("issueNumberToGraphQLInt [number=%d]: %w", childNumber, err)
	}
	parentGraphQLNumber, err := issueNumberToGraphQLInt(parentNumber)
	if err != nil {
		return fmt.Errorf("issueNumberToGraphQLInt [number=%d]: %w", parentNumber, err)
	}
	if childNumber == parentNumber {
		return fmt.Errorf("%w [issue-number=%d]", ErrIssueCannotParentItself, childNumber)
	}

	variables := map[string]interface{}{
		"owner":        githubv4.String(owner),
		"repo":         githubv4.String(repo),
		"childNumber":  childGraphQLNumber,
		"parentNumber": parentGraphQLNumber,
	}
	var query issueParentQuery
	if err := c.graphql.Query(ctx, &query, variables); err != nil {
		if isIssueNotFoundGraphQLError(err) {
			err = fmt.Errorf("%w [child-issue-number=%d parent-issue-number=%d]: %w", ErrIssueNotFound, childNumber, parentNumber, err)
		}
		return fmt.Errorf("c.graphql.Query [child=%d parent=%d]: %w", childNumber, parentNumber, err)
	}

	currentParentNumber := int(query.Repository.Child.Parent.Number)
	if currentParentNumber == parentNumber {
		return nil
	}

	path := fmt.Sprintf("repos/%s/%s/issues/%d/sub_issues", owner, repo, parentNumber)
	requestBody := struct {
		SubIssueID    int64 `json:"sub_issue_id"`
		ReplaceParent bool  `json:"replace_parent,omitempty"`
	}{
		SubIssueID:    query.Repository.Child.DatabaseID,
		ReplaceParent: currentParentNumber != 0,
	}
	request, err := c.rest.NewRequest(http.MethodPost, path, requestBody)
	if err != nil {
		return fmt.Errorf("c.rest.NewRequest [method=%q path=%q]: %w", http.MethodPost, path, err)
	}
	if _, err := c.rest.Do(ctx, request, nil); err != nil {
		return fmt.Errorf("c.rest.Do [method=%q path=%q child=%d]: %w", http.MethodPost, path, childNumber, err)
	}
	return nil
}

type issueTypeNode struct {
	ID   githubv4.ID
	Name githubv4.String
}

type issueTypesQuery struct {
	Repository struct {
		Issue struct {
			ID githubv4.ID
		} `graphql:"issue(number: $number)"`
		IssueTypes struct {
			Nodes []issueTypeNode
		} `graphql:"issueTypes(first: 100)"`
	} `graphql:"repository(owner: $owner, name: $repo)"`
}

// githubv4 discards GraphQL error types and paths, so identify GitHub's canonical Issue NOT_FOUND message.
func isIssueNotFoundGraphQLError(err error) bool {
	return strings.Contains(err.Error(), "Could not resolve to an Issue with the number of")
}

// UpdateIssueIssueTypeInput is the input for the updateIssueIssueType mutation.
type UpdateIssueIssueTypeInput struct {
	IssueID     githubv4.ID `json:"issueId"`
	IssueTypeID githubv4.ID `json:"issueTypeId"`
}

type updateIssueIssueTypeMutation struct {
	UpdateIssueIssueType struct {
		Issue struct {
			Number githubv4.Int
		}
	} `graphql:"updateIssueIssueType(input: $input)"`
}

// SetIssueType assigns an issue type by name, ignoring case.
func (c *IssueClient) SetIssueType(ctx context.Context, owner, repo string, number int, typeName string) error {
	graphqlNumber, err := issueNumberToGraphQLInt(number)
	if err != nil {
		return fmt.Errorf("issueNumberToGraphQLInt [number=%d]: %w", number, err)
	}
	variables := map[string]interface{}{
		"owner":  githubv4.String(owner),
		"repo":   githubv4.String(repo),
		"number": graphqlNumber,
	}
	var query issueTypesQuery
	if err := c.graphql.Query(ctx, &query, variables); err != nil {
		if isIssueNotFoundGraphQLError(err) {
			err = fmt.Errorf("%w [issue-number=%d]: %w", ErrIssueNotFound, number, err)
		}
		return fmt.Errorf("c.graphql.Query [issue=%d]: %w", number, err)
	}

	issueTypes := query.Repository.IssueTypes.Nodes
	var issueTypeID githubv4.ID
	availableTypes := make([]string, 0, len(issueTypes))
	for _, issueType := range issueTypes {
		issueTypeName := string(issueType.Name)
		availableTypes = append(availableTypes, issueTypeName)
		if strings.EqualFold(issueTypeName, typeName) {
			issueTypeID = issueType.ID
		}
	}
	if issueTypeID == nil || issueTypeID == "" {
		return fmt.Errorf("%w [name=%q available=%q]", ErrIssueTypeNotFound, typeName, availableTypes)
	}

	var mutation updateIssueIssueTypeMutation
	input := UpdateIssueIssueTypeInput{IssueID: query.Repository.Issue.ID, IssueTypeID: issueTypeID}
	if err := c.graphql.Mutate(ctx, &mutation, input, nil); err != nil {
		return fmt.Errorf("c.graphql.Mutate [issue=%d type=%q]: %w", number, typeName, err)
	}
	return nil
}

// findMilestoneNumber resolves an open milestone by number first, then by exact title.
func (c *IssueClient) findMilestoneNumber(ctx context.Context, owner, repo, milestone string) (int, error) {
	milestones, err := c.listOpenMilestones(ctx, owner, repo)
	if err != nil {
		return 0, fmt.Errorf("c.listOpenMilestones [owner=%q repo=%q]: %w", owner, repo, err)
	}

	milestoneNumber, parseErr := strconv.Atoi(milestone)
	useNumber := parseErr == nil && milestoneNumber > 0
	openMilestones := make([]string, 0, len(milestones))
	var matchingNumber int
	var matchingTitleNumber int
	for _, candidate := range milestones {
		if candidate == nil {
			continue
		}
		candidateTitle := candidate.GetTitle()
		candidateNumber := candidate.GetNumber()
		openMilestones = append(openMilestones, candidateTitle)
		if useNumber && candidateNumber == milestoneNumber {
			matchingNumber = candidateNumber
		}
		if matchingTitleNumber == 0 && candidateTitle == milestone {
			matchingTitleNumber = candidateNumber
		}
	}
	if matchingNumber != 0 {
		return matchingNumber, nil
	}
	if matchingTitleNumber != 0 {
		return matchingTitleNumber, nil
	}
	return 0, fmt.Errorf("%w [value=%q open=%q]", ErrMilestoneNotFound, milestone, openMilestones)
}

func (c *IssueClient) listOpenMilestones(ctx context.Context, owner, repo string) ([]*ghrest.Milestone, error) {
	milestones := make([]*ghrest.Milestone, 0)
	options := &ghrest.MilestoneListOptions{State: "open", ListOptions: ghrest.ListOptions{PerPage: milestonesPerPage}}
	for {
		pageMilestones, response, err := c.rest.Issues.ListMilestones(ctx, owner, repo, options)
		if err != nil {
			return nil, fmt.Errorf("c.rest.Issues.ListMilestones [owner=%q repo=%q page=%d]: %w", owner, repo, options.Page, err)
		}
		milestones = append(milestones, pageMilestones...)
		if response.NextPage == 0 {
			return milestones, nil
		}
		options.Page = response.NextPage
	}
}
