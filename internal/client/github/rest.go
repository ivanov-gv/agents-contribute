package github

import (
	"net/http"

	ghrest "github.com/google/go-github/v69/github"

	"github.com/ivanov-gv/contribute/internal/client/auth"
)

// NewRESTClientWithProvider creates a REST client that refreshes its app token per request.
func NewRESTClientWithProvider(provider *auth.TokenProvider) *ghrest.Client {
	httpClient := &http.Client{Transport: &rateLimitTransport{getToken: provider.Token}}
	return ghrest.NewClient(httpClient)
}
