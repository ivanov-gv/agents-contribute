//go:build !integration

package integration

import (
	"context"
	"strings"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (s *EdgeCaseSuite) TestWatchCommentQueryUsesSinceWithoutThreads() {
	since := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	s.server.OnGraphQL("comments(first: 100, since: $since)", map[string]interface{}{
		"viewer": map[string]interface{}{"login": "app/test-bot"},
		"repository": map[string]interface{}{
			"pullRequest": map[string]interface{}{
				"comments": map[string]interface{}{
					"nodes": []interface{}{map[string]interface{}{
						"databaseId": 101,
						"author":     map[string]interface{}{"login": "alice"},
						"body":       "recent comment",
						"createdAt":  "2026-03-10T12:01:00Z",
					}},
				},
				"reviews": map[string]interface{}{
					"nodes": []interface{}{map[string]interface{}{
						"databaseId": 201,
						"author":     map[string]interface{}{"login": "alice"},
						"body":       "approved",
						"state":      "APPROVED",
						"createdAt":  "2026-03-10T12:01:00Z",
						"comments":   map[string]interface{}{"totalCount": 2},
					}},
				},
			},
		},
	})

	result, err := s.commentService.ListForWatch(context.Background(), 42, since)
	require.NoError(s.T(), err)
	require.Len(s.T(), result.IssueComments, 1)
	require.Len(s.T(), result.Reviews, 1)
	assert.Equal(s.T(), 2, result.Reviews[0].CommentCount)
	assert.Equal(s.T(), "app/test-bot", result.ViewerLogin)

	requests := s.server.Requests()
	require.Len(s.T(), requests, 1)
	assert.Contains(s.T(), requests[0].Body, "comments(first: 100, since: $since)")
	assert.Contains(s.T(), requests[0].Body, "orderBy: {field: CREATED_AT, direction: DESC}")
	assert.Contains(s.T(), requests[0].Body, `"since":"`+since.Format(time.RFC3339)+`"`)
	assert.NotContains(s.T(), strings.ToLower(requests[0].Body), "reviewthreads")
}
