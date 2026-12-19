package github

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync/atomic"
	"testing"

	ghrest "github.com/google/go-github/v69/github"
	"github.com/shurcooL/githubv4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIssueClient_RejectsIssueNumbersOutsideGraphQLRange(t *testing.T) {
	maxIssueNumber := int(math.MaxInt32)
	if maxIssueNumber == int(^uint(0)>>1) {
		t.Skip("the platform int cannot represent a number above math.MaxInt32")
	}
	tooLargeIssueNumber := maxIssueNumber + 1

	var requestCount atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		requestCount.Add(1)
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"data":{}}`))
	}))
	defer server.Close()

	graphqlClient := githubv4.NewEnterpriseClient(server.URL, server.Client())
	restClient := ghrest.NewClient(server.Client())
	restBaseURL, err := url.Parse(server.URL + "/")
	require.NoError(t, err)
	restClient.BaseURL = restBaseURL
	client := NewIssueClient(graphqlClient, restClient)

	tests := []struct {
		name string
		set  func() error
	}{
		{
			name: "child issue number",
			set: func() error {
				return client.SetIssueParent(context.Background(), "owner", "repo", tooLargeIssueNumber, 1)
			},
		},
		{
			name: "parent issue number",
			set: func() error {
				return client.SetIssueParent(context.Background(), "owner", "repo", 1, tooLargeIssueNumber)
			},
		},
		{
			name: "issue type target number",
			set: func() error {
				return client.SetIssueType(context.Background(), "owner", "repo", tooLargeIssueNumber, "Bug")
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := test.set()
			assert.ErrorIs(t, err, ErrIssueNumberOutOfRange)
			assert.ErrorContains(t, err, strconv.Itoa(tooLargeIssueNumber))
			assert.Zero(t, requestCount.Load())
		})
	}
}
