package github

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// makeTransport creates a rateLimitTransport with a static token for testing.
func makeTransport(token string, inner http.RoundTripper) *rateLimitTransport {
	return &rateLimitTransport{getToken: func() (string, error) { return token, nil }, inner: inner}
}

func TestRateLimitTransport_AuthHeader(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"data":{}}`))
	}))
	defer srv.Close()

	transport := makeTransport("my-secret-token", http.DefaultTransport)
	client := &http.Client{Transport: transport}

	resp, err := client.Get(srv.URL) //nolint:noctx // test helper, no request context needed
	require.NoError(t, err)
	resp.Body.Close() //nolint:errcheck,gosec // test cleanup

	assert.Equal(t, "Bearer my-secret-token", gotAuth)
}

func TestRateLimitTransport_SuccessPassthrough(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "4500")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"data":{}}`))
	}))
	defer srv.Close()

	transport := makeTransport("token", http.DefaultTransport)
	client := &http.Client{Transport: transport}

	resp, err := client.Get(srv.URL) //nolint:noctx // test helper, no request context needed
	require.NoError(t, err)
	resp.Body.Close() //nolint:errcheck,gosec // test cleanup
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

func TestRateLimitTransport_RetryOn429_EventuallySucceeds(t *testing.T) {
	var callCount atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := callCount.Add(1)
		if n < 3 { //nolint:mnd // fail first two attempts
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"data":{}}`))
	}))
	defer srv.Close()

	// use a fast backoff by injecting a transport with negligible delay — we override
	// initialBackoff via a short initial wait by patching the transport's inner with
	// a custom RoundTripper that responds instantly
	transport := makeTransport("token", http.DefaultTransport)
	// patch initialBackoff to 1ms for test speed
	origBackoff := initialBackoff
	const testBackoff = 1 * time.Millisecond
	initialBackoff = testBackoff
	t.Cleanup(func() { initialBackoff = origBackoff })

	client := &http.Client{Transport: transport}
	resp, err := client.Get(srv.URL) //nolint:noctx // test helper, no request context needed
	require.NoError(t, err)
	resp.Body.Close() //nolint:errcheck,gosec // test cleanup

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, int32(3), callCount.Load()) //nolint:mnd // expects 3 calls: 2 failures + 1 success
}

func TestRateLimitTransport_RetryContinuesWhenClosingLimitedResponseFails(t *testing.T) {
	attempts := 0
	inner := roundTripperFunc(func(request *http.Request) (*http.Response, error) {
		attempts++
		response := &http.Response{Header: make(http.Header), Request: request}
		if attempts == 1 {
			response.StatusCode = http.StatusTooManyRequests
			response.Body = closeErrorBody{Reader: strings.NewReader("{}")}
			return response, nil
		}
		response.StatusCode = http.StatusOK
		response.Body = io.NopCloser(strings.NewReader(`{"data":{}}`))
		return response, nil
	})
	originalBackoff := initialBackoff
	initialBackoff = time.Millisecond
	t.Cleanup(func() { initialBackoff = originalBackoff })
	transport := makeTransport("token", inner)
	request := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "https://api.github.com/graphql", nil)

	response, err := transport.RoundTrip(request)
	require.NoError(t, err)
	require.NoError(t, response.Body.Close())
	assert.Equal(t, http.StatusOK, response.StatusCode)
	assert.Equal(t, 2, attempts)
}

// TestRateLimitTransport_403_NoRateLimitSignal verifies that a plain 403 (no rate-limit
// headers) is returned immediately without retry — it is a permission error, not a rate limit.
func TestRateLimitTransport_403_NoRateLimitSignal(t *testing.T) {
	var callCount atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount.Add(1)
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	transport := makeTransport("token", http.DefaultTransport)
	client := &http.Client{Transport: transport}

	resp, err := client.Get(srv.URL) //nolint:noctx // test helper, no request context needed
	require.NoError(t, err)
	resp.Body.Close() //nolint:errcheck,gosec // test cleanup

	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	assert.Equal(t, int32(1), callCount.Load()) // no retries on plain 403
}

// TestRateLimitTransport_403_WithRateLimitHeader verifies that a 403 with
// X-RateLimit-Remaining:0 is retried (rate-limit signal from GitHub).
func TestRateLimitTransport_403_WithRateLimitHeader(t *testing.T) {
	var callCount atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := callCount.Add(1)
		if n == 1 {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"data":{}}`))
	}))
	defer srv.Close()

	origBackoff := initialBackoff
	initialBackoff = 1 * time.Millisecond
	t.Cleanup(func() { initialBackoff = origBackoff })

	transport := makeTransport("token", http.DefaultTransport)
	client := &http.Client{Transport: transport}

	resp, err := client.Get(srv.URL) //nolint:noctx // test helper, no request context needed
	require.NoError(t, err)
	resp.Body.Close() //nolint:errcheck,gosec // test cleanup

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, int32(2), callCount.Load()) //nolint:mnd // 1 rate-limited 403 + 1 success
}

func TestRateLimitTransport_MaxRetries_ReturnsLastResponse(t *testing.T) {
	var callCount atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount.Add(1)
		// always rate-limit
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"errors":"rate limited"}`))
	}))
	defer srv.Close()

	origBackoff := initialBackoff
	initialBackoff = 1 * time.Millisecond
	t.Cleanup(func() { initialBackoff = origBackoff })

	transport := makeTransport("token", http.DefaultTransport)
	client := &http.Client{Transport: transport}

	resp, err := client.Get(srv.URL) //nolint:noctx // test helper, no request context needed
	require.NoError(t, err)          // no Go-level error — HTTP error is in the response
	resp.Body.Close()                //nolint:errcheck,gosec // test cleanup

	// should have tried maxRetries times and returned the last 429
	assert.Equal(t, http.StatusTooManyRequests, resp.StatusCode)
	assert.Equal(t, int32(maxRetries), callCount.Load())
}

func TestRateLimitTransport_RespectsRetryAfterHeader(t *testing.T) {
	var callCount atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := callCount.Add(1)
		if n == 1 {
			w.Header().Set("Retry-After", "0") // 0 seconds — test stays fast
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"data":{}}`))
	}))
	defer srv.Close()

	origBackoff := initialBackoff
	initialBackoff = 1 * time.Millisecond
	t.Cleanup(func() { initialBackoff = origBackoff })

	transport := makeTransport("token", http.DefaultTransport)
	client := &http.Client{Transport: transport}

	resp, err := client.Get(srv.URL) //nolint:noctx // test helper, no request context needed
	require.NoError(t, err)
	resp.Body.Close() //nolint:errcheck,gosec // test cleanup

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, int32(2), callCount.Load()) //nolint:mnd // 1 failure + 1 success
}

func TestRateLimitTransport_RetryWaitHonorsRequestContext(t *testing.T) {
	var callCount atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		callCount.Add(1)
		writer.Header().Set(retryAfterHeader, "60")
		writer.WriteHeader(http.StatusTooManyRequests)
		_, _ = writer.Write([]byte(`{}`))
	}))
	defer server.Close()

	client := &http.Client{Transport: makeTransport("token", http.DefaultTransport)}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL, nil)
	require.NoError(t, err)
	response, err := client.Do(request)
	if response != nil {
		require.NoError(t, response.Body.Close())
	}
	require.Error(t, err)
	assert.True(t, errors.Is(err, context.DeadlineExceeded))
	assert.Equal(t, int32(1), callCount.Load())
}

func TestNewGraphQLClient_CreatesClient(t *testing.T) {
	// smoke test: NewGraphQLClient returns a non-nil client
	client := NewGraphQLClient("test-token")
	assert.NotNil(t, client)
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (roundTripper roundTripperFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return roundTripper(request)
}

type closeErrorBody struct {
	io.Reader
}

func (closeErrorBody) Close() error {
	return errors.New("test close error")
}
