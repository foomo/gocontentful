package test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/foomo/gocontentful/test/testapi"
	"github.com/stretchr/testify/require"
)

const (
	flakySpaceID    = "space"
	emptyCollection = `{"sys":{"type":"Array"},"total":0,"skip":0,"limit":100,"items":[]}`
	brandCollection = `{"sys":{"type":"Array"},"total":1,"skip":0,"limit":100,"items":[{"sys":{"id":"` + originalBrandID +
		`","type":"Entry","contentType":{"sys":{"type":"Link","linkType":"ContentType","id":"brand"}}},"fields":{}}]}`
)

// flakyContentful always serves the space, its tags and single brands, but the listings of a full
// rebuild only once it is up.
type flakyContentful struct {
	up             atomic.Bool
	singleRequests atomic.Int32
}

func (f *flakyContentful) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/vnd.contentful.delivery.v1+json")
	query := r.URL.Query()
	switch {
	case r.URL.Path == "/spaces/"+flakySpaceID:
		_, _ = io.WriteString(w, `{"sys":{"id":"`+flakySpaceID+`","type":"Space"},"name":"space"}`)
	case strings.HasSuffix(r.URL.Path, "/tags"):
		_, _ = io.WriteString(w, emptyCollection)
	case query.Get("sys.id") != "":
		f.singleRequests.Add(1)
		_, _ = io.WriteString(w, brandCollection)
	case !f.up.Load():
		http.Error(w, "unavailable", http.StatusInternalServerError)
	case query.Get("content_type") == testapi.ContentTypeBrand:
		_, _ = io.WriteString(w, brandCollection)
	default:
		_, _ = io.WriteString(w, emptyCollection)
	}
}

type redirectTransport struct {
	target *url.URL
	next   http.RoundTripper
}

func (rt redirectTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.URL.Scheme, r.URL.Host = rt.target.Scheme, rt.target.Host
	return rt.next.RoundTrip(r)
}

func newClientAfterFailedRebuild(t *testing.T, strict bool) (*testapi.ContentfulClient, *flakyContentful) {
	t.Helper()
	fake := &flakyContentful{}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	target, err := url.Parse(srv.URL)
	require.NoError(t, err)
	// NewContentfulClient already calls Contentful, through http.DefaultClient.
	previous := http.DefaultTransport
	http.DefaultTransport = redirectTransport{target: target, next: previous}
	t.Cleanup(func() { http.DefaultTransport = previous })

	cc, err := testapi.NewContentfulClient(context.Background(), flakySpaceID, testapi.ClientModeCDA, "key", 100, GetContenfulLogger(testLogger), LogError, false)
	require.NoError(t, err)
	cc.SetStrictCacheInit(strict)
	_, _, err = cc.UpdateCache(context.Background(), nil, false)
	require.Error(t, err)
	return cc, fake
}

func TestFailedFirstRebuildCountsAsInitialized(t *testing.T) {
	cc, _ := newClientAfterFailedRebuild(t, false)
	require.True(t, cc.IsCacheInitialized())
	_, err := cc.GetBrandByID(context.Background(), originalBrandID)
	require.ErrorContains(t, err, "not found in cache")
}

func TestStrictCacheInitWaitsForASuccessfulRebuild(t *testing.T) {
	ctx := context.Background()
	cc, fake := newClientAfterFailedRebuild(t, true)
	require.False(t, cc.IsCacheInitialized())
	brand, err := cc.GetBrandByID(ctx, originalBrandID)
	require.NoError(t, err)
	require.Equal(t, originalBrandID, brand.Sys.ID)
	_, err = cc.GetBrandByTag(ctx, "any")
	require.ErrorContains(t, err, "only available with cache")

	// The flag flips while these getters run, which only -race (as in make test) checks. They make no
	// requests until it flips: a shared HTTP transport would order them after the rebuild's requests.
	fake.up.Store(true)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
				_, _ = cc.GetBrandByTag(ctx, "any")
				_ = cc.IsCacheInitialized()
				time.Sleep(time.Millisecond)
			}
		}
	})
	_, _, err = cc.UpdateCache(ctx, nil, false)
	close(stop)
	wg.Wait()
	require.NoError(t, err)
	require.True(t, cc.IsCacheInitialized())

	requests := fake.singleRequests.Load()
	brand, err = cc.GetBrandByID(ctx, originalBrandID)
	require.NoError(t, err)
	require.Equal(t, originalBrandID, brand.Sys.ID)
	require.Equal(t, requests, fake.singleRequests.Load(), "the brand was not served from the cache")
}
