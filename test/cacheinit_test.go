package test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/foomo/gocontentful/test/testapi"
	"github.com/stretchr/testify/require"
)

const fakeSpaceID = "space"

// fakeContentful serves the space, its tags and a single brand, and fails every other request,
// so a full cache build fails unless it is limited to brands.
type fakeContentful struct{}

func (fakeContentful) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/vnd.contentful.delivery.v1+json")
	switch {
	case r.URL.Path == "/spaces/"+fakeSpaceID:
		_, _ = io.WriteString(w, `{"sys":{"id":"`+fakeSpaceID+`","type":"Space"},"name":"space"}`)
	case strings.HasSuffix(r.URL.Path, "/tags"):
		_, _ = io.WriteString(w, `{"sys":{"type":"Array"},"total":0,"skip":0,"limit":100,"items":[]}`)
	case r.URL.Query().Get("content_type") == testapi.ContentTypeBrand:
		_, _ = io.WriteString(w, `{"sys":{"type":"Array"},"total":1,"skip":0,"limit":100,"items":[{"sys":{"id":"`+originalBrandID+
			`","type":"Entry","contentType":{"sys":{"type":"Link","linkType":"ContentType","id":"brand"}}},"fields":{}}]}`)
	default:
		http.Error(w, "unavailable", http.StatusInternalServerError)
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

func newFakeContentfulClient(t *testing.T) *testapi.ContentfulClient {
	t.Helper()
	srv := httptest.NewServer(fakeContentful{})
	t.Cleanup(srv.Close)
	target, err := url.Parse(srv.URL)
	require.NoError(t, err)
	// NewContentfulClient already calls Contentful, through http.DefaultClient.
	previous := http.DefaultTransport
	http.DefaultTransport = redirectTransport{target: target, next: previous}
	t.Cleanup(func() { http.DefaultTransport = previous })

	cc, err := testapi.NewContentfulClient(context.Background(), fakeSpaceID, testapi.ClientModeCDA, "key", 100, GetContenfulLogger(testLogger), LogError, false)
	require.NoError(t, err)
	return cc
}

func newClientWithFailedCache(t *testing.T) *testapi.ContentfulClient {
	t.Helper()
	cc := newFakeContentfulClient(t)
	_, _, err := cc.UpdateCache(context.Background(), nil, false)
	require.Error(t, err)
	return cc
}

func TestFailedFirstCacheBuildLeavesTheCacheUninitialized(t *testing.T) {
	cc := newClientWithFailedCache(t)
	require.False(t, cc.IsCacheInitialized())

	// The getters read from Contentful instead of answering from the empty cache.
	brand, err := cc.GetBrandByID(context.Background(), originalBrandID)
	require.NoError(t, err)
	require.Equal(t, originalBrandID, brand.Sys.ID)
}

func TestUpdateCacheForEntityBeforeTheFirstSuccessfulBuild(t *testing.T) {
	cc := newClientWithFailedCache(t)
	require.NoError(t, cc.UpdateCacheForEntity(context.Background(), "Entry", testapi.ContentTypeBrand, originalBrandID))
}

func TestUpdateCacheForEntityRefusesContentTypesOutsideTheCache(t *testing.T) {
	ctx := context.Background()
	cc := newFakeContentfulClient(t)
	_, _, err := cc.UpdateCache(ctx, []string{testapi.ContentTypeBrand}, false)
	require.NoError(t, err)
	err = cc.UpdateCacheForEntity(ctx, "Entry", testapi.ContentTypeProduct, regressedProductID)
	require.ErrorContains(t, err, "not available in cache")
}
