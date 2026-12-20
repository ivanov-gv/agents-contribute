package github

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	ghrest "github.com/google/go-github/v69/github"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWorkflowClientRunsForCommit(t *testing.T) {
	t.Run("returns wrapped request errors", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
			writer.WriteHeader(http.StatusInternalServerError)
		}))
		defer server.Close()

		client := workflowTestClient(t, server.URL)
		_, err := client.RunsForCommit(context.Background(), "owner", "repo", "head", "")
		require.Error(t, err)
		assert.ErrorContains(t, err, "ListRepositoryWorkflowRuns")
		assert.ErrorContains(t, err, "page=1")
	})

	t.Run("reads both result pages and exposes newest-run fields", func(t *testing.T) {
		var requestCount atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			requestCount.Add(1)
			if request.URL.Query().Get("page") == "2" {
				_, err := writer.Write([]byte(`{"total_count":2,"workflow_runs":[{"name":"Docs","run_number":7,"status":"completed","conclusion":"success","html_url":"https://example.test/docs","created_at":"2026-01-02T00:00:00Z"}]}`))
				assert.NoError(t, err)
				return
			}
			writer.Header().Set("Link", "<"+serverURLForPageTwo(request)+">; rel=\"next\"")
			_, err := writer.Write([]byte(`{"total_count":2,"workflow_runs":[{"name":"CI","run_number":3,"status":"completed","conclusion":"success","html_url":"https://example.test/ci","created_at":"2026-01-01T00:00:00Z"}]}`))
			assert.NoError(t, err)
		}))
		defer server.Close()

		client := workflowTestClient(t, server.URL)
		runs, err := client.RunsForCommit(context.Background(), "owner", "repo", "head", "")
		require.NoError(t, err)
		require.Len(t, runs, 2)
		assert.Equal(t, 3, runs[0].RunNumber)
		assert.Equal(t, "2026-01-01T00:00:00Z", runs[0].CreatedAt.Format(time.RFC3339))
		assert.Equal(t, 7, runs[1].RunNumber)
		assert.Equal(t, int32(2), requestCount.Load())
	})
}

func TestWorkflowClientRequestTimeout(t *testing.T) {
	var requestCount atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) {
		requestCount.Add(1)
		<-request.Context().Done()
	}))
	defer server.Close()

	httpClient := newGitHubHTTPClient(func() (string, error) { return "", nil })
	httpClient.Timeout = 25 * time.Millisecond
	client := workflowTestClientWithHTTPClient(t, server.URL, httpClient)
	startedAt := time.Now()
	_, err := client.RunsForCommit(context.Background(), "owner", "repo", "head", "")
	require.Error(t, err)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(startedAt), time.Second)
	assert.Equal(t, int32(1), requestCount.Load())
}

func TestNewGitHubHTTPClientHasThirtySecondTimeout(t *testing.T) {
	client := newGitHubHTTPClient(func() (string, error) { return "", nil })
	assert.Equal(t, 30*time.Second, client.Timeout)
}

func workflowTestClient(t *testing.T, serverURL string) *WorkflowClient {
	t.Helper()
	return workflowTestClientWithHTTPClient(t, serverURL, &http.Client{Timeout: time.Second})
}

func workflowTestClientWithHTTPClient(t *testing.T, serverURL string, httpClient *http.Client) *WorkflowClient {
	t.Helper()
	client := ghrest.NewClient(httpClient)
	baseURL, err := url.Parse(serverURL + "/")
	require.NoError(t, err)
	client.BaseURL = baseURL
	return NewWorkflowClient(client)
}

func serverURLForPageTwo(request *http.Request) string {
	pageTwoURL := *request.URL
	pageTwoURL.Scheme = "http"
	pageTwoURL.Host = request.Host
	query := pageTwoURL.Query()
	query.Set("page", "2")
	pageTwoURL.RawQuery = query.Encode()
	return pageTwoURL.String()
}
