//go:build !integration

package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/shurcooL/githubv4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	ghclient "github.com/ivanov-gv/contribute/internal/client/github"
	"github.com/ivanov-gv/contribute/internal/service/issue"
)

func (s *EdgeCaseSuite) TestGetIssue_Success() {
	s.server.OnGraphQL(issueGetPattern, issueData(10, "Test Issue", "OPEN"))

	info, err := s.issueService.Get(10)
	require.NoError(s.T(), err)
	assert.Equal(s.T(), 10, info.Number)
	assert.Equal(s.T(), "Test Issue", info.Title)
	assert.Equal(s.T(), "OPEN", info.State)
	assert.Equal(s.T(), "issueauthor", info.Author)
	assert.Equal(s.T(), "Issue body", info.Body)
}

func (s *EdgeCaseSuite) TestGetIssue_WithLabelsAndAssignees() {
	s.server.OnGraphQL(issueGetPattern, map[string]interface{}{
		"repository": map[string]interface{}{
			"issue": map[string]interface{}{
				"number": 5,
				"title":  "Labeled Issue",
				"state":  "OPEN",
				"body":   "",
				"url":    "https://github.com/testowner/testrepo/issues/5",
				"author": map[string]interface{}{"login": "author1"},
				"labels": map[string]interface{}{
					"nodes": []interface{}{
						map[string]interface{}{"name": "bug"},
						map[string]interface{}{"name": "help wanted"},
					},
				},
				"assignees": map[string]interface{}{
					"nodes": []interface{}{
						map[string]interface{}{"login": "dev1"},
					},
				},
				"comments": map[string]interface{}{
					"totalCount": 1,
					"nodes": []interface{}{
						map[string]interface{}{
							"databaseId": 100,
							"author":     map[string]interface{}{"login": "commenter"},
							"body":       "Comment text",
							"createdAt":  "2024-01-15T10:00:00Z",
						},
					},
				},
				// CrossReferencedEvent inline fragment: fields appear at node level (no wrapper).
				// PullRequest inline fragment within source: fields appear at source level.
				"timelineItems": map[string]interface{}{
					"nodes": []interface{}{
						map[string]interface{}{
							"source": map[string]interface{}{
								"number": 42,
								"title":  "Fix issue",
								"state":  "OPEN",
							},
						},
					},
				},
			},
		},
	})

	info, err := s.issueService.Get(5)
	require.NoError(s.T(), err)
	assert.Equal(s.T(), []string{"bug", "help wanted"}, info.Labels)
	assert.Equal(s.T(), []string{"@dev1"}, info.Assignees)
	require.Len(s.T(), info.Comments, 1)
	assert.Equal(s.T(), "commenter", info.Comments[0].Author)
	require.Len(s.T(), info.LinkedPRs, 1)
	assert.Equal(s.T(), 42, info.LinkedPRs[0].Number)
}

func (s *EdgeCaseSuite) TestListIssues_Success() {
	s.server.OnGraphQL(issueListPattern, map[string]interface{}{
		"repository": map[string]interface{}{
			"issues": map[string]interface{}{
				"nodes": []interface{}{
					map[string]interface{}{
						"number": 3,
						"title":  "Issue 3",
						"state":  "OPEN",
						"author": map[string]interface{}{"login": "author1"},
						"labels": map[string]interface{}{
							"nodes": []interface{}{
								map[string]interface{}{"name": "bug"},
							},
						},
						"comments": map[string]interface{}{"totalCount": 2},
					},
					map[string]interface{}{
						"number":   1,
						"title":    "Issue 1",
						"state":    "OPEN",
						"author":   map[string]interface{}{"login": "author2"},
						"labels":   map[string]interface{}{"nodes": []interface{}{}},
						"comments": map[string]interface{}{"totalCount": 0},
					},
				},
			},
		},
	})

	items, err := s.issueService.List(10, nil)
	require.NoError(s.T(), err)
	require.Len(s.T(), items, 2)
	assert.Equal(s.T(), 3, items[0].Number)
	assert.Equal(s.T(), []string{"bug"}, items[0].Labels)
	assert.Equal(s.T(), 2, items[0].Comments)
	assert.Equal(s.T(), 1, items[1].Number)
}

func (s *EdgeCaseSuite) TestListIssues_Empty() {
	s.server.OnGraphQL(issueListPattern, map[string]interface{}{
		"repository": map[string]interface{}{
			"issues": map[string]interface{}{
				"nodes": []interface{}{},
			},
		},
	})

	items, err := s.issueService.List(10, nil)
	require.NoError(s.T(), err)
	assert.NotNil(s.T(), items)
	assert.Len(s.T(), items, 0)
}

func (s *EdgeCaseSuite) TestCreateIssue_WithOptionsAndMilestoneTitle() {
	s.server.OnREST(http.MethodGet, "/repos/testowner/testrepo/milestones", http.StatusOK, []map[string]interface{}{
		{"id": 700, "number": 7, "title": "Sprint 7"},
	})
	s.server.OnREST(http.MethodPost, "/repos/testowner/testrepo/issues", http.StatusCreated, map[string]interface{}{
		"number":   42,
		"html_url": "https://github.com/testowner/testrepo/issues/42",
	})

	created, err := s.issueService.Create(issue.CreateOptions{
		Title:     "Add feature",
		Body:      "Issue body",
		Labels:    []string{"enhancement", "needs triage"},
		Milestone: "Sprint 7",
	})
	require.NoError(s.T(), err)
	assert.Equal(s.T(), issue.CreatedIssue{Number: 42, URL: "https://github.com/testowner/testrepo/issues/42"}, created)

	requests := s.server.Requests()
	require.Len(s.T(), requests, 2)
	assert.Equal(s.T(), http.MethodGet, requests[0].Method)
	var createRequest struct {
		Title     string   `json:"title"`
		Body      string   `json:"body"`
		Labels    []string `json:"labels"`
		Milestone int      `json:"milestone"`
	}
	require.NoError(s.T(), json.Unmarshal([]byte(requests[1].Body), &createRequest))
	assert.Equal(s.T(), "Add feature", createRequest.Title)
	assert.Equal(s.T(), "Issue body", createRequest.Body)
	assert.Equal(s.T(), []string{"enhancement", "needs triage"}, createRequest.Labels)
	assert.Equal(s.T(), 7, createRequest.Milestone)
}

func (s *EdgeCaseSuite) TestCreateIssue_UnknownMilestoneListsOpenMilestones() {
	s.server.OnREST(http.MethodGet, "/repos/testowner/testrepo/milestones", http.StatusOK, []map[string]interface{}{
		{"id": 700, "number": 7, "title": "Sprint 7"},
		{"id": 800, "number": 8, "title": "Sprint 8"},
	})

	_, err := s.issueService.Create(issue.CreateOptions{Title: "Add feature", Body: "Issue body", Milestone: "missing"})
	require.Error(s.T(), err)
	assert.ErrorIs(s.T(), err, ghclient.ErrMilestoneNotFound)
	assert.Contains(s.T(), err.Error(), "Sprint 7")
	assert.Contains(s.T(), err.Error(), "Sprint 8")
	assert.NotContains(s.T(), err.Error(), "\n")
	assert.Len(s.T(), s.server.Requests(), 1)
}

func (s *EdgeCaseSuite) TestCreateIssue_MilestoneByNumber() {
	s.server.OnREST(http.MethodGet, "/repos/testowner/testrepo/milestones", http.StatusOK, []map[string]interface{}{
		{"id": 800, "number": 8, "title": "7"},
		{"id": 700, "number": 7, "title": "Sprint 7"},
	})
	s.server.OnREST(http.MethodPost, "/repos/testowner/testrepo/issues", http.StatusCreated, map[string]interface{}{
		"number":   42,
		"html_url": "https://github.com/testowner/testrepo/issues/42",
	})

	_, err := s.issueService.Create(issue.CreateOptions{Title: "Add feature", Body: "Issue body", Milestone: "7"})
	require.NoError(s.T(), err)
	requests := s.server.Requests()
	require.Len(s.T(), requests, 2)
	var createRequest struct {
		Milestone int `json:"milestone"`
	}
	require.NoError(s.T(), json.Unmarshal([]byte(requests[1].Body), &createRequest))
	assert.Equal(s.T(), 7, createRequest.Milestone)
}

func (s *EdgeCaseSuite) TestCreateIssue_NumericMilestoneFallsBackToExactTitle() {
	s.server.OnREST(http.MethodGet, "/repos/testowner/testrepo/milestones", http.StatusOK, []map[string]interface{}{
		{"id": 800, "number": 8, "title": "7"},
	})
	s.server.OnREST(http.MethodPost, "/repos/testowner/testrepo/issues", http.StatusCreated, map[string]interface{}{
		"number":   42,
		"html_url": "https://github.com/testowner/testrepo/issues/42",
	})

	_, err := s.issueService.Create(issue.CreateOptions{Title: "Add feature", Body: "Issue body", Milestone: "7"})
	require.NoError(s.T(), err)
	requests := s.server.Requests()
	require.Len(s.T(), requests, 2)
	var createRequest struct {
		Milestone int `json:"milestone"`
	}
	require.NoError(s.T(), json.Unmarshal([]byte(requests[1].Body), &createRequest))
	assert.Equal(s.T(), 8, createRequest.Milestone)
}

func (s *EdgeCaseSuite) TestSetIssueParent_SendsChildIDAndReplaceParent() {
	s.server.OnGraphQL("parent: issue(number: $parentNumber)", map[string]interface{}{
		"repository": map[string]interface{}{
			"parent": map[string]interface{}{"databaseId": 700},
			"child": map[string]interface{}{
				"databaseId": 900,
				"parent":     map[string]interface{}{"number": 55},
			},
		},
	})
	s.server.OnREST(http.MethodPost, "/repos/testowner/testrepo/issues/77/sub_issues", http.StatusCreated, map[string]interface{}{})

	require.NoError(s.T(), s.issueService.SetParent(42, 77))
	requests := s.server.Requests()
	require.Len(s.T(), requests, 2)
	assert.Equal(s.T(), "/repos/testowner/testrepo/issues/77/sub_issues", requests[1].Path)
	var parentRequest struct {
		SubIssueID    int64 `json:"sub_issue_id"`
		ReplaceParent bool  `json:"replace_parent"`
	}
	require.NoError(s.T(), json.Unmarshal([]byte(requests[1].Body), &parentRequest))
	assert.Equal(s.T(), int64(900), parentRequest.SubIssueID)
	assert.True(s.T(), parentRequest.ReplaceParent)
}

func (s *EdgeCaseSuite) TestSetIssueParent_AlreadyHasParentDoesNotCallREST() {
	s.server.OnGraphQL("parent: issue(number: $parentNumber)", map[string]interface{}{
		"repository": map[string]interface{}{
			"parent": map[string]interface{}{"databaseId": 700},
			"child": map[string]interface{}{
				"databaseId": 900,
				"parent":     map[string]interface{}{"number": 77},
			},
		},
	})

	issueClient := ghclient.NewIssueClient(
		githubv4.NewEnterpriseClient(s.server.GraphQLURL(), &http.Client{}),
		newRESTClient(s.server.URL),
	)
	require.NoError(s.T(), issueClient.SetIssueParent(context.Background(), testOwner, testRepo, 42, 77))
	requests := s.server.Requests()
	require.Len(s.T(), requests, 1)
	assert.Equal(s.T(), "/graphql", requests[0].Path)
}

func (s *EdgeCaseSuite) TestSetIssueParent_NotFoundGraphQLError() {
	s.server.OnGraphQLRaw("parent: issue(number: $parentNumber)", http.StatusOK,
		`{"errors":[{"type":"NOT_FOUND","path":["repository","child"],"message":"Could not resolve to an Issue with the number of 999."}]}`)

	err := s.issueService.SetParent(999, 77)
	require.ErrorIs(s.T(), err, ghclient.ErrIssueNotFound)
}

func (s *EdgeCaseSuite) TestSetIssueType_CaseInsensitiveRepositoryLookup() {
	s.server.OnGraphQL("issueTypes(first: 100)", map[string]interface{}{
		"repository": map[string]interface{}{
			"issue":      map[string]interface{}{"id": "ISSUE_NODE"},
			"issueTypes": map[string]interface{}{"nodes": []interface{}{map[string]interface{}{"id": "REPO_BUG", "name": "Bug"}}},
		},
	})
	s.server.OnGraphQL("updateIssueIssueType", map[string]interface{}{
		"updateIssueIssueType": map[string]interface{}{"issue": map[string]interface{}{"number": 42}},
	})

	require.NoError(s.T(), s.issueService.SetType(42, "bUg"))
	requests := s.server.Requests()
	require.Len(s.T(), requests, 2)
	var queryRequest struct {
		Query string `json:"query"`
	}
	require.NoError(s.T(), json.Unmarshal([]byte(requests[0].Body), &queryRequest))
	assert.NotContains(s.T(), queryRequest.Query, "organization(")
	var mutationRequest struct {
		Variables struct {
			Input struct {
				IssueID     string `json:"issueId"`
				IssueTypeID string `json:"issueTypeId"`
			} `json:"input"`
		} `json:"variables"`
	}
	require.NoError(s.T(), json.Unmarshal([]byte(requests[1].Body), &mutationRequest))
	assert.Equal(s.T(), "ISSUE_NODE", mutationRequest.Variables.Input.IssueID)
	assert.Equal(s.T(), "REPO_BUG", mutationRequest.Variables.Input.IssueTypeID)
}

func (s *EdgeCaseSuite) TestSetIssueType_NotFoundGraphQLError() {
	s.server.OnGraphQLRaw("issueTypes(first: 100)", http.StatusOK,
		`{"errors":[{"type":"NOT_FOUND","path":["repository","issue"],"message":"Could not resolve to an Issue with the number of 999."}]}`)

	err := s.issueService.SetType(999, "Bug")
	require.ErrorIs(s.T(), err, ghclient.ErrIssueNotFound)
}

func (s *EdgeCaseSuite) TestSetIssueType_UnknownTypeListsAvailableTypes() {
	s.server.OnGraphQL("issueTypes(first: 100)", map[string]interface{}{
		"repository": map[string]interface{}{
			"issue": map[string]interface{}{"id": "ISSUE_NODE"},
			"issueTypes": map[string]interface{}{"nodes": []interface{}{
				map[string]interface{}{"id": "BUG_TYPE", "name": "Bug"},
				map[string]interface{}{"id": "FEATURE_TYPE", "name": "Feature"},
			}},
		},
	})

	err := s.issueService.SetType(42, "unknown")
	require.Error(s.T(), err)
	assert.ErrorIs(s.T(), err, ghclient.ErrIssueTypeNotFound)
	assert.True(s.T(), strings.Contains(err.Error(), "Bug") && strings.Contains(err.Error(), "Feature"))
	assert.NotContains(s.T(), err.Error(), "\n")
	assert.Len(s.T(), s.server.Requests(), 1)
}
