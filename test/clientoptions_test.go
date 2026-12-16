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

// TestNewContentfulClient_WithBaseURLProbesGivenHost pins the behaviour the
// options exist for: the constructor's space probe must already go to the
// configured host, so a client can be pointed at a fake CDA before its first
// request rather than after the constructor has failed against the real one.
func TestNewContentfulClient_WithBaseURLProbesGivenHost(t *testing.T) {
	var probes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/spaces/space-under-test", r.URL.Path)
		probes.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"sys":  map[string]any{"id": "space-under-test", "type": "Space"},
			"name": "test",
		})
	}))
	defer server.Close()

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
	require.Equal(t, int32(1), transportCalls.Load(), "the probe must use the configured HTTP client")
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
