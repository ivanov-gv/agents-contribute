package github

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	ghrest "github.com/google/go-github/v69/github"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	prmodel "github.com/ivanov-gv/contribute/internal/model/pr"
)

func TestMergeClient_PaginatesReviewsAndCheckRuns(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		page := request.URL.Query().Get("page")
		if page == "" || page == "0" {
			writer.Header().Set("Link", fmt.Sprintf("<http://%s%s?page=2>; rel=\"next\"", request.Host, request.URL.Path))
		}
		writer.Header().Set("Content-Type", "application/json")
		switch request.URL.Path {
		case "/repos/owner/repo/pulls/42/reviews":
			if page == "2" {
				_, _ = writer.Write([]byte(`[{"user":{"login":"second-reviewer"},"state":"APPROVED","commit_id":"second-sha","submitted_at":"2026-03-10T13:00:00Z"}]`))
				return
			}
			_, _ = writer.Write([]byte(`[{"user":{"login":"first-reviewer"},"state":"COMMENTED","commit_id":"first-sha","submitted_at":"2026-03-10T12:00:00Z"}]`))
		case "/repos/owner/repo/commits/head-sha/check-runs":
			if page == "2" {
				_, _ = writer.Write([]byte(`{"total_count":2,"check_runs":[{"name":"second-check","head_sha":"head-sha","status":"completed","conclusion":"success","app":{"id":22,"slug":"second-app"}}]}`))
				return
			}
			_, _ = writer.Write([]byte(`{"total_count":2,"check_runs":[{"name":"first-check","head_sha":"head-sha","status":"completed","conclusion":"success","app":{"id":11,"slug":"first-app"}}]}`))
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()

	baseURL, err := url.Parse(server.URL + "/")
	require.NoError(t, err)
	restClient := ghrest.NewClient(http.DefaultClient)
	restClient.BaseURL = baseURL
	client := NewMergeClient(nil, restClient)

	reviews, err := client.Reviews(t.Context(), "owner", "repo", 42)
	require.NoError(t, err)
	require.Len(t, reviews, 2)
	assert.Equal(t, "first-reviewer", reviews[0].Author)
	assert.Equal(t, "second-reviewer", reviews[1].Author)

	checkRuns, err := client.CheckRuns(t.Context(), "owner", "repo", "head-sha")
	require.NoError(t, err)
	require.Len(t, checkRuns, 2)
	assert.Equal(t, "first-check", checkRuns[0].Name)
	assert.Equal(t, "second-check", checkRuns[1].Name)
	assert.Equal(t, prmodel.AppID(11), checkRuns[0].AppID)
	assert.Equal(t, "first-app", checkRuns[0].AppSlug)
	assert.Equal(t, prmodel.AppID(22), checkRuns[1].AppID)
	assert.Equal(t, "second-app", checkRuns[1].AppSlug)
}

func TestMergeClient_MergeAllowsMissingSHA(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		assert.Equal(t, http.MethodPut, request.Method)
		_, _ = writer.Write([]byte(`{"merged":true,"message":"Pull Request successfully merged"}`))
	}))
	defer server.Close()

	baseURL, err := url.Parse(server.URL + "/")
	require.NoError(t, err)
	restClient := ghrest.NewClient(http.DefaultClient)
	restClient.BaseURL = baseURL
	client := NewMergeClient(nil, restClient)

	mergeSHA, err := client.Merge(t.Context(), "owner", "repo", 42, "expected-head")

	require.NoError(t, err)
	assert.Empty(t, mergeSHA)
}

func TestMergeClient_MergeRequiresConfirmation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = writer.Write([]byte(`{"merged":false,"message":"Pull Request was not merged"}`))
	}))
	defer server.Close()

	baseURL, err := url.Parse(server.URL + "/")
	require.NoError(t, err)
	restClient := ghrest.NewClient(http.DefaultClient)
	restClient.BaseURL = baseURL
	client := NewMergeClient(nil, restClient)

	_, err = client.Merge(t.Context(), "owner", "repo", 42, "expected-head")

	require.ErrorIs(t, err, ErrMergeNotConfirmed)
}
