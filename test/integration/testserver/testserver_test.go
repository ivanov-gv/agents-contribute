package testserver

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRejectsSinceArgumentInCommentsSelection(t *testing.T) {
	server := New()
	defer server.Close()

	requestBody, err := json.Marshal(map[string]string{
		"query": `query { repository { pullRequest { comments(first: 50, after: $cursor, since: $since) { nodes { id } } } } }`,
	})
	require.NoError(t, err)
	request, err := http.NewRequestWithContext(context.Background(), http.MethodPost, server.GraphQLURL(), strings.NewReader(string(requestBody)))
	require.NoError(t, err)
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	require.NoError(t, err)
	responseBody, err := io.ReadAll(response.Body)
	closeErr := response.Body.Close()
	require.NoError(t, err)
	require.NoError(t, closeErr)
	assert.Contains(t, string(responseBody), "Field 'comments' doesn't accept argument 'since'")
}
