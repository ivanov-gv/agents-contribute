//go:build !integration

package integration

import (
	"context"
	"net/http"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (s *EdgeCaseSuite) TestPRStatusClient() {
	s.server.OnGraphQL(prQueryPattern, prData(42, "Feature", "OPEN"))
	info, err := s.prService.Get(context.Background(), 42)
	require.NoError(s.T(), err)
	assert.Equal(s.T(), "APPROVED", info.ReviewDecision)
	assert.Equal(s.T(), "CLEAN", info.MergeState)
}

func (s *EdgeCaseSuite) TestWorkflowRunClient() {
	s.server.OnREST(http.MethodGet, "/repos/testowner/testrepo/actions/runs", http.StatusOK, map[string]interface{}{
		"total_count": 2,
		"workflow_runs": []interface{}{
			map[string]interface{}{"name": "CI gate", "status": "completed", "conclusion": "success", "html_url": "https://example.test/ci"},
			map[string]interface{}{"name": "Docs", "status": "in_progress", "html_url": "https://example.test/docs"},
		},
	})
	runs, err := s.workflowClient.RunsForCommit(context.Background(), testOwner, testRepo, "abc123", "CI gate")
	require.NoError(s.T(), err)
	require.Len(s.T(), runs, 1)
	assert.Equal(s.T(), "CI gate", runs[0].Name)
	assert.Equal(s.T(), "success", runs[0].Conclusion)
	assert.Equal(s.T(), "https://example.test/ci", runs[0].URL)
}

func (s *EdgeCaseSuite) TestCheckRunClient() {
	s.server.OnREST(http.MethodGet, "/repos/testowner/testrepo/commits/abc123/check-runs", http.StatusOK, map[string]interface{}{
		"total_count": 1,
		"check_runs": []interface{}{
			map[string]interface{}{"name": "CI gate", "head_sha": "abc123", "status": "completed", "conclusion": "success"},
		},
	})
	checkRuns, err := s.checkRunClient.CheckRuns(context.Background(), testOwner, testRepo, "abc123")
	require.NoError(s.T(), err)
	require.Len(s.T(), checkRuns, 1)
	assert.Equal(s.T(), "CI gate", checkRuns[0].Name)
	assert.Equal(s.T(), "success", checkRuns[0].Conclusion)
}
