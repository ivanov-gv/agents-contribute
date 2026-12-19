//go:build !integration

package integration

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/stretchr/testify/require"

	"github.com/ivanov-gv/contribute/internal/service/pr"
	"github.com/ivanov-gv/contribute/test/integration/testserver"
)

const (
	mergeTestHeadSHA     = "abcdef1234567890abcdef1234567890abcdef12"
	mergeTestSHA         = "fedcba0987654321fedcba0987654321fedcba09"
	mergeTestAPIVersion  = "2026-03-10"
	mergeTestPRPath      = "/repos/testowner/testrepo/pulls/42"
	mergeTestReviewsPath = "/repos/testowner/testrepo/pulls/42/reviews"
	mergeTestChecksPath  = "/repos/testowner/testrepo/commits/" + mergeTestHeadSHA + "/check-runs"
	mergeTestMergePath   = "/repos/testowner/testrepo/pulls/42/merge"
	scenarioNumber       = 42
)

type mergeScenario struct {
	state     string
	headSHA   string
	author    string
	base      string
	viewer    string
	reviews   []interface{}
	checkRuns []interface{}
	stack     interface{}
}

func (s *EdgeCaseSuite) TestMerge_DefaultAuthorAndCommentedReview() {
	s.registerMergeScenario(defaultMergeScenario())

	result, err := s.mergeService.Merge(context.Background(), 42, defaultMergeOptions())
	require.NoError(s.T(), err)
	s.Equal(mergeTestSHA, result.MergeSHA)

	mergeRequests := s.requests(http.MethodPut, mergeTestMergePath)
	require.Len(s.T(), mergeRequests, 1)
	var mergeBody struct {
		SHA         string `json:"sha"`
		MergeMethod string `json:"merge_method"`
	}
	require.NoError(s.T(), json.Unmarshal([]byte(mergeRequests[0].Body), &mergeBody))
	s.Equal(mergeTestHeadSHA, mergeBody.SHA)
	s.Equal("squash", mergeBody.MergeMethod)

	stackRequests := s.requests(http.MethodGet, mergeTestPRPath)
	var versionedStackRequest testserver.Request
	for _, request := range stackRequests {
		if request.Header.Get("X-GitHub-Api-Version") == mergeTestAPIVersion {
			versionedStackRequest = request
		}
	}
	s.Equal(mergeTestAPIVersion, versionedStackRequest.Header.Get("X-GitHub-Api-Version"))
}

func (s *EdgeCaseSuite) TestMerge_RefusesClosedPullRequest() {
	scenario := defaultMergeScenario()
	scenario.state = "closed"
	s.registerMergeScenario(scenario)

	_, err := s.mergeService.Merge(context.Background(), 42, defaultMergeOptions())
	require.ErrorIs(s.T(), err, pr.ErrPullRequestNotOpen)
	s.noMergeRequest()
}

func (s *EdgeCaseSuite) TestMerge_RefusesMovedHead() {
	scenario := defaultMergeScenario()
	scenario.headSHA = mergeTestSHA
	s.registerMergeScenario(scenario)

	_, err := s.mergeService.Merge(context.Background(), 42, defaultMergeOptions())
	require.ErrorIs(s.T(), err, pr.ErrHeadMoved)
	s.noMergeRequest()
}

func (s *EdgeCaseSuite) TestMerge_RefusesDifferentAuthor() {
	scenario := defaultMergeScenario()
	scenario.author = "another-app[bot]"
	s.registerMergeScenario(scenario)

	_, err := s.mergeService.Merge(context.Background(), 42, defaultMergeOptions())
	require.ErrorIs(s.T(), err, pr.ErrPullRequestAuthorMismatch)
	s.Empty(s.requests(http.MethodGet, mergeTestReviewsPath))
	s.noMergeRequest()
}

func (s *EdgeCaseSuite) TestMerge_RefusesEmptyAppAuthor() {
	scenario := defaultMergeScenario()
	scenario.viewer = "app/"
	s.registerMergeScenario(scenario)

	_, err := s.mergeService.Merge(context.Background(), 42, defaultMergeOptions())
	require.ErrorIs(s.T(), err, pr.ErrAppAuthorEmpty)
	s.Empty(s.requests(http.MethodGet, mergeTestReviewsPath))
	s.noMergeRequest()
}

func (s *EdgeCaseSuite) TestMerge_AuthorOverrideBotForm() {
	scenario := defaultMergeScenario()
	scenario.author = "x[bot]"
	s.registerMergeScenario(scenario)
	options := defaultMergeOptions()
	options.Author = "app/x"

	_, err := s.mergeService.Merge(context.Background(), 42, options)
	require.NoError(s.T(), err)
	s.Empty(s.requests(http.MethodPost, "/graphql"))
	s.Len(s.requests(http.MethodPut, mergeTestMergePath), 1)
}

func (s *EdgeCaseSuite) TestMerge_AuthorOverrideAppForm() {
	scenario := defaultMergeScenario()
	s.registerMergeScenario(scenario)
	options := defaultMergeOptions()
	options.Author = "x[bot]"

	_, err := s.mergeService.Merge(context.Background(), 42, options)
	require.NoError(s.T(), err)
	s.Empty(s.requests(http.MethodPost, "/graphql"))
	s.Len(s.requests(http.MethodPut, mergeTestMergePath), 1)
}

func (s *EdgeCaseSuite) TestMerge_SkipsCommentedReview() {
	scenario := defaultMergeScenario()
	scenario.reviews = []interface{}{
		mergeReview(testOwner, "APPROVED", mergeTestHeadSHA, "2026-03-10T12:00:00Z"),
		mergeReview(testOwner, "COMMENTED", mergeTestHeadSHA, "2026-03-10T13:00:00Z"),
	}
	s.registerMergeScenario(scenario)

	_, err := s.mergeService.Merge(context.Background(), 42, defaultMergeOptions())
	require.NoError(s.T(), err)
	s.Len(s.requests(http.MethodPut, mergeTestMergePath), 1)
}

func (s *EdgeCaseSuite) TestMerge_RefusesWithoutOwnerApproval() {
	scenario := defaultMergeScenario()
	scenario.reviews = []interface{}{mergeReview("reviewer", "APPROVED", mergeTestHeadSHA, "2026-03-10T12:00:00Z")}
	s.registerMergeScenario(scenario)

	_, err := s.mergeService.Merge(context.Background(), 42, defaultMergeOptions())
	require.ErrorIs(s.T(), err, pr.ErrOwnerHasNotApproved)
	s.Empty(s.requests(http.MethodGet, mergeTestChecksPath))
	s.noMergeRequest()
}

func (s *EdgeCaseSuite) TestMerge_RefusesApprovalOnDifferentHead() {
	scenario := defaultMergeScenario()
	scenario.reviews = []interface{}{mergeReview(testOwner, "APPROVED", mergeTestSHA, "2026-03-10T12:00:00Z")}
	s.registerMergeScenario(scenario)

	_, err := s.mergeService.Merge(context.Background(), 42, defaultMergeOptions())
	require.ErrorIs(s.T(), err, pr.ErrOwnerHasNotApproved)
	s.Empty(s.requests(http.MethodGet, mergeTestChecksPath))
	s.noMergeRequest()
}

func (s *EdgeCaseSuite) TestMerge_RefusesChangesRequestedAfterApproval() {
	scenario := defaultMergeScenario()
	scenario.reviews = []interface{}{
		mergeReview(testOwner, "APPROVED", mergeTestHeadSHA, "2026-03-10T12:00:00Z"),
		mergeReview("reviewer", "CHANGES_REQUESTED", mergeTestHeadSHA, "2026-03-10T13:00:00Z"),
	}
	s.registerMergeScenario(scenario)

	_, err := s.mergeService.Merge(context.Background(), 42, defaultMergeOptions())
	require.ErrorIs(s.T(), err, pr.ErrChangesRequestedAfterApproval)
	s.Empty(s.requests(http.MethodGet, mergeTestChecksPath))
	s.noMergeRequest()
}

func (s *EdgeCaseSuite) TestMerge_RefusesIncompleteCheck() {
	scenario := defaultMergeScenario()
	scenario.checkRuns = []interface{}{mergeCheckRun("CI gate", "queued", "", mergeTestHeadSHA)}
	s.registerMergeScenario(scenario)

	_, err := s.mergeService.Merge(context.Background(), 42, defaultMergeOptions())
	require.ErrorContains(s.T(), err, "required check CI gate is not complete")
	s.noMergeRequest()
}

func (s *EdgeCaseSuite) TestMerge_RefusesFailedCheck() {
	scenario := defaultMergeScenario()
	scenario.checkRuns = []interface{}{mergeCheckRun("CI gate", "completed", "failure", mergeTestHeadSHA)}
	s.registerMergeScenario(scenario)

	_, err := s.mergeService.Merge(context.Background(), 42, defaultMergeOptions())
	require.ErrorContains(s.T(), err, "required check CI gate did not pass")
	s.noMergeRequest()
}

func (s *EdgeCaseSuite) TestMerge_RefusesSameNameFailureInEitherOrder() {
	for _, test := range []struct {
		name      string
		checkRuns []interface{}
	}{
		{
			name: "success before failure",
			checkRuns: []interface{}{
				mergeCheckRun("CI gate", "completed", "success", mergeTestHeadSHA),
				mergeCheckRun("CI gate", "completed", "failure", mergeTestHeadSHA),
			},
		},
		{
			name: "failure before success",
			checkRuns: []interface{}{
				mergeCheckRun("CI gate", "completed", "failure", mergeTestHeadSHA),
				mergeCheckRun("CI gate", "completed", "success", mergeTestHeadSHA),
			},
		},
	} {
		s.Run(test.name, func() {
			s.server.Reset()
			scenario := defaultMergeScenario()
			scenario.checkRuns = test.checkRuns
			s.registerMergeScenario(scenario)

			_, err := s.mergeService.Merge(context.Background(), 42, defaultMergeOptions())

			require.ErrorContains(s.T(), err, "required check CI gate did not pass")
			s.noMergeRequest()
		})
	}
}

func (s *EdgeCaseSuite) TestMerge_RefusesWhenSameNameCheckIsInProgress() {
	scenario := defaultMergeScenario()
	scenario.checkRuns = []interface{}{
		mergeCheckRun("CI gate", "completed", "success", mergeTestHeadSHA),
		mergeCheckRun("CI gate", "in_progress", "", mergeTestHeadSHA),
	}
	s.registerMergeScenario(scenario)

	_, err := s.mergeService.Merge(context.Background(), 42, defaultMergeOptions())

	require.ErrorContains(s.T(), err, "required check CI gate is not complete")
	s.noMergeRequest()
}

func (s *EdgeCaseSuite) TestMerge_ConsidersSameNameChecksFromDifferentApps() {
	scenario := defaultMergeScenario()
	scenario.checkRuns = []interface{}{
		mergeCheckRunFromApp("CI gate", "completed", "success", mergeTestHeadSHA, 1, "first-app"),
		mergeCheckRunFromApp("CI gate", "completed", "failure", mergeTestHeadSHA, 2, "second-app"),
	}
	s.registerMergeScenario(scenario)

	_, err := s.mergeService.Merge(context.Background(), 42, defaultMergeOptions())

	require.ErrorContains(s.T(), err, "required check CI gate did not pass")
	s.noMergeRequest()
}

func (s *EdgeCaseSuite) TestMerge_NoRequiredCheckWarnsAndMerges() {
	scenario := defaultMergeScenario()
	scenario.checkRuns = nil
	s.registerMergeScenario(scenario)
	options := defaultMergeOptions()
	options.Check = ""

	result, err := s.mergeService.Merge(context.Background(), 42, options)
	require.NoError(s.T(), err)
	s.Equal("warning: no required check", result.Warning)
	s.Equal(mergeTestSHA, result.MergeSHA)
	s.Empty(s.requests(http.MethodGet, mergeTestChecksPath))
	s.Len(s.requests(http.MethodPut, mergeTestMergePath), 1)
}

func (s *EdgeCaseSuite) TestMerge_RefusesBasePrefixMismatch() {
	scenario := defaultMergeScenario()
	s.registerMergeScenario(scenario)
	options := defaultMergeOptions()
	options.BasePrefix = "release/"

	_, err := s.mergeService.Merge(context.Background(), 42, options)
	require.ErrorIs(s.T(), err, pr.ErrBasePrefixMismatch)
	s.Len(s.requests(http.MethodGet, mergeTestPRPath), 1)
	s.noMergeRequest()
}

func (s *EdgeCaseSuite) TestMerge_RefusesMissingCheck() {
	scenario := defaultMergeScenario()
	scenario.checkRuns = nil
	s.registerMergeScenario(scenario)

	_, err := s.mergeService.Merge(context.Background(), 42, defaultMergeOptions())
	require.ErrorContains(s.T(), err, "required check CI gate is not complete")
	s.noMergeRequest()
}

func (s *EdgeCaseSuite) TestMerge_RefusesStackedPullRequest() {
	scenario := defaultMergeScenario()
	scenario.stack = map[string]interface{}{"id": 1}
	s.registerMergeScenario(scenario)

	_, err := s.mergeService.Merge(context.Background(), 42, defaultMergeOptions())
	require.ErrorIs(s.T(), err, pr.ErrStackedPullRequest)
	s.noMergeRequest()
}

func (s *EdgeCaseSuite) TestMerge_CheckOnlyPassesStackedPullRequest() {
	scenario := defaultMergeScenario()
	scenario.stack = map[string]interface{}{"id": 1}
	s.registerMergeScenario(scenario)
	options := defaultMergeOptions()
	options.CheckOnly = true

	result, err := s.mergeService.Merge(context.Background(), 42, options)
	require.NoError(s.T(), err)
	s.Equal("note: stacked PR; check-only passed without merging", result.Note)
	s.noMergeRequest()
}

func defaultMergeOptions() pr.MergeOptions {
	return pr.MergeOptions{HeadSHA: mergeTestHeadSHA, Check: "CI gate"}
}

func defaultMergeScenario() mergeScenario {
	return mergeScenario{
		state:   "open",
		headSHA: mergeTestHeadSHA,
		author:  "app/x",
		base:    "main",
		viewer:  "x[bot]",
		reviews: []interface{}{
			mergeReview(testOwner, "APPROVED", mergeTestHeadSHA, "2026-03-10T12:00:00Z"),
			mergeReview(testOwner, "COMMENTED", mergeTestHeadSHA, "2026-03-10T13:00:00Z"),
		},
		checkRuns: []interface{}{mergeCheckRun("CI gate", "completed", "success", mergeTestHeadSHA)},
	}
}

func (s *EdgeCaseSuite) registerMergeScenario(scenario mergeScenario) {
	s.server.OnGraphQL("viewer", map[string]interface{}{
		"viewer": map[string]interface{}{"login": scenario.viewer},
	})
	s.server.OnRESTWithHeader(http.MethodGet, mergeTestPRPath, http.StatusOK,
		map[string]interface{}{"stack": scenario.stack}, "X-GitHub-Api-Version", mergeTestAPIVersion)
	s.server.OnREST(http.MethodGet, mergeTestReviewsPath, http.StatusOK, scenario.reviews)
	s.server.OnREST(http.MethodGet, mergeTestChecksPath, http.StatusOK, map[string]interface{}{
		"total_count": len(scenario.checkRuns),
		"check_runs":  scenario.checkRuns,
	})
	s.server.OnREST(http.MethodPut, mergeTestMergePath, http.StatusOK, map[string]interface{}{
		"sha":     mergeTestSHA,
		"merged":  true,
		"message": "Pull Request successfully merged",
	})
	s.server.OnREST(http.MethodGet, mergeTestPRPath, http.StatusOK, map[string]interface{}{
		"number": scenarioNumber,
		"state":  scenario.state,
		"user":   map[string]interface{}{"login": scenario.author},
		"head":   map[string]interface{}{"sha": scenario.headSHA, "ref": "feature"},
		"base":   map[string]interface{}{"ref": scenario.base},
	})
}

func mergeReview(author, state, commitSHA, submittedAt string) map[string]interface{} {
	return map[string]interface{}{
		"user":         map[string]interface{}{"login": author},
		"state":        state,
		"commit_id":    commitSHA,
		"submitted_at": submittedAt,
	}
}

func mergeCheckRun(name, status, conclusion, headSHA string) map[string]interface{} {
	return map[string]interface{}{
		"name":       name,
		"status":     status,
		"conclusion": conclusion,
		"head_sha":   headSHA,
	}
}

func mergeCheckRunFromApp(name, status, conclusion, headSHA string, appID int64, appSlug string) map[string]interface{} {
	checkRun := mergeCheckRun(name, status, conclusion, headSHA)
	checkRun["app"] = map[string]interface{}{"id": appID, "slug": appSlug}
	return checkRun
}

func (s *EdgeCaseSuite) requests(method, path string) []testserver.Request {
	requests := make([]testserver.Request, 0)
	for _, request := range s.server.Requests() {
		if request.Method == method && request.Path == path {
			requests = append(requests, request)
		}
	}
	return requests
}

func (s *EdgeCaseSuite) noMergeRequest() {
	s.Empty(s.requests(http.MethodPut, mergeTestMergePath))
}
