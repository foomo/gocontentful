package test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/foomo/gocontentful/test/testapi"
	"github.com/stretchr/testify/require"
)

// newSpaceServer serves the space probe of NewContentfulClient and records the
// path of the last request, to be checked from the test goroutine: a failed
// assertion inside the handler would end the handler without a response and
// surface as an EOF on the client side instead of the assertion message.
func newSpaceServer(t *testing.T, probes *atomic.Int32, lastPath *atomic.Value) *httptest.Server {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastPath.Store(r.URL.Path)
		probes.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"sys":  map[string]any{"id": "space-under-test", "type": "Space"},
			"name": "test",
		})
	}))
	t.Cleanup(server.Close)

	return server
}

// TestNewContentfulClient_WithBaseURLProbesGivenHost pins the behaviour the
// options exist for: the constructor's space probe must already go to the
// configured host, so a client can be pointed at a fake CDA before its first
// request rather than after the constructor has failed against the real one.
func TestNewContentfulClient_WithBaseURLProbesGivenHost(t *testing.T) {
	var (
		probes   atomic.Int32
		lastPath atomic.Value
	)

	server := newSpaceServer(t, &probes, &lastPath)

	var transportCalls atomic.Int32
	httpClient := &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		transportCalls.Add(1)
		return http.DefaultTransport.RoundTrip(r)
	})}

	client, err := testapi.NewContentfulClient(
		context.Background(),
		"space-under-test",
		testapi.ClientModeCDA,
		"any-key",
		100,
		nil,
		LogError,
		false,
		testapi.WithBaseURL(server.URL),
		testapi.WithHTTPClient(httpClient),
	)
	require.NoError(t, err)
	require.NotNil(t, client)
	require.Equal(t, int32(1), probes.Load(), "the probe must reach the configured host exactly once")
	require.Equal(t, "/spaces/space-under-test", lastPath.Load())
	require.Equal(t, int32(1), transportCalls.Load(), "the probe must use the configured HTTP client")
}

// TestNewContentfulClient_WithBaseURLCoversUploads: a base URL stands for one
// host that fronts all of Contentful, e.g. a reverse proxy that keeps
// consumers off the Contentful infrastructure, so CMA uploads follow it too
// unless WithUploadURL names another host for them.
func TestNewContentfulClient_WithBaseURLCoversUploads(t *testing.T) {
	var (
		probes   atomic.Int32
		lastPath atomic.Value
	)

	server := newSpaceServer(t, &probes, &lastPath)

	newClient := func(opts ...testapi.ClientOption) *testapi.ContentfulClient {
		client, err := testapi.NewContentfulClient(
			context.Background(),
			"space-under-test",
			testapi.ClientModeCMA,
			"any-key",
			100,
			nil,
			LogError,
			false,
			opts...,
		)
		require.NoError(t, err)

		return client
	}

	proxied := newClient(testapi.WithBaseURL(server.URL))
	require.Equal(t, server.URL, proxied.Client.BaseURL)
	require.Equal(t, server.URL, proxied.Client.UploadURL, "uploads follow the base URL")

	split := newClient(testapi.WithBaseURL(server.URL), testapi.WithUploadURL("https://uploads.example.test"))
	require.Equal(t, server.URL, split.Client.BaseURL)
	require.Equal(t, "https://uploads.example.test", split.Client.UploadURL)
}

// TestNewContentfulClient_WithNilHTTPClientKeepsDefault: a nil *http.Client is
// not an HTTP client, so the option must leave the SDK's default in place
// rather than store the nil and let the space probe panic on it - the same
// way the options loop skips a nil option.
func TestNewContentfulClient_WithNilHTTPClientKeepsDefault(t *testing.T) {
	var (
		probes   atomic.Int32
		lastPath atomic.Value
	)

	server := newSpaceServer(t, &probes, &lastPath)

	client, err := testapi.NewContentfulClient(
		context.Background(),
		"space-under-test",
		testapi.ClientModeCDA,
		"any-key",
		100,
		nil,
		LogError,
		false,
		testapi.WithBaseURL(server.URL),
		testapi.WithHTTPClient(nil),
	)
	require.NoError(t, err)
	require.NotNil(t, client)
	require.Equal(t, int32(1), probes.Load())
}

// customLogger stands for a caller's own named logger type. LogFunc is a type
// alias so that such a type stays assignable, as it was when the parameter had
// no name; this line fails to compile if LogFunc becomes a defined type.
type customLogger func(fields map[string]interface{}, level int, args ...interface{})

var _ testapi.LogFunc = customLogger(nil)

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
