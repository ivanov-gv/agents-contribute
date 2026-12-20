//go:build !integration

package integration

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (s *EdgeCaseSuite) TestWatchCommentsUseRESTSinceAndPageSize() {
	since := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	s.server.OnGraphQL("viewer", map[string]interface{}{
		"viewer": map[string]interface{}{"login": "app/test-bot"},
	})
	require.NoError(s.T(), s.server.OnRESTWithQuery(http.MethodGet, "/repos/testowner/testrepo/issues/42/comments", "page", "2", http.StatusOK, []interface{}{
		map[string]interface{}{
			"id":         102,
			"user":       map[string]interface{}{"login": "bob"},
			"body":       "next page comment",
			"created_at": "2026-03-10T12:02:00Z",
		},
	}))
	require.NoError(s.T(), s.server.OnRESTWithResponseHeader(http.MethodGet, "/repos/testowner/testrepo/issues/42/comments", http.StatusOK, []interface{}{
		map[string]interface{}{
			"id":         101,
			"user":       map[string]interface{}{"login": "alice"},
			"body":       "recent comment",
			"created_at": "2026-03-10T12:01:00Z",
		},
	}, http.Header{"Link": []string{`<https://api.github.com/repos/testowner/testrepo/issues/42/comments?page=2>; rel="next"`}}))
	require.NoError(s.T(), s.server.OnRESTWithResponseHeader(http.MethodGet, "/repos/testowner/testrepo/pulls/42/reviews", http.StatusOK, []interface{}{
		map[string]interface{}{
			"id":           201,
			"user":         map[string]interface{}{"login": "alice"},
			"body":         "approved",
			"state":        "APPROVED",
			"commit_id":    "902f9b6800000000000000000000000000000000",
			"submitted_at": "2026-03-10T12:01:00Z",
		},
	}, http.Header{"Link": []string{`<https://api.github.com/repos/testowner/testrepo/pulls/42/reviews?page=3>; rel="last"`}}))

	viewerLogin, err := s.commentService.ViewerLogin(context.Background())
	require.NoError(s.T(), err)
	result, err := s.commentService.ListForWatch(context.Background(), 42, since, viewerLogin)
	require.NoError(s.T(), err)
	require.Len(s.T(), result.IssueComments, 2)
	assert.Equal(s.T(), "recent comment", result.IssueComments[0].Body)
	assert.Equal(s.T(), "next page comment", result.IssueComments[1].Body)
	require.Len(s.T(), result.Reviews, 1)
	assert.Equal(s.T(), "APPROVED", result.Reviews[0].State)
	assert.Equal(s.T(), "902f9b6800000000000000000000000000000000", result.Reviews[0].CommitID)
	assert.Equal(s.T(), "app/test-bot", result.ViewerLogin)

	requests := s.server.Requests()
	require.Len(s.T(), requests, 5)
	assert.Equal(s.T(), "/graphql", requests[0].Path)
	assert.Equal(s.T(), "/repos/testowner/testrepo/issues/42/comments", requests[1].Path)
	assert.Equal(s.T(), "/repos/testowner/testrepo/issues/42/comments", requests[2].Path)
	assert.Equal(s.T(), "/repos/testowner/testrepo/pulls/42/reviews", requests[3].Path)
	assert.Equal(s.T(), "/repos/testowner/testrepo/pulls/42/reviews", requests[4].Path)
	reviewRequestCount := 0
	issueCommentRequestCount := 0
	for _, request := range requests[1:] {
		query, parseErr := url.ParseQuery(request.Query)
		require.NoError(s.T(), parseErr)
		assert.Equal(s.T(), "100", query.Get("per_page"))
		if request.Path == "/repos/testowner/testrepo/issues/42/comments" {
			assert.Equal(s.T(), since.Format(time.RFC3339), query.Get("since"))
			issueCommentRequestCount++
			if issueCommentRequestCount == 2 {
				assert.Equal(s.T(), "2", query.Get("page"))
			}
		} else {
			assert.Equal(s.T(), []string{"1", "3"}[reviewRequestCount], query.Get("page"))
			reviewRequestCount++
		}
	}
	assert.Equal(s.T(), 2, issueCommentRequestCount)
	assert.Equal(s.T(), 2, reviewRequestCount)
}
