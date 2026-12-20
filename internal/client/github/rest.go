package github

import (
	ghrest "github.com/google/go-github/v69/github"

	"github.com/ivanov-gv/contribute/internal/client/auth"
)

// NewRESTClientWithProvider creates a REST client that refreshes its app token per request.
func NewRESTClientWithProvider(provider *auth.TokenProvider) *ghrest.Client {
	return ghrest.NewClient(newGitHubHTTPClient(provider.Token))
}

// NewRESTClient creates a REST client with a static token.
func NewRESTClient(token string) *ghrest.Client {
	getToken := func() (string, error) { return token, nil }
	return ghrest.NewClient(newGitHubHTTPClient(getToken))
}
