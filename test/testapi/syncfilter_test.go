package testapi

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const (
	syncedBrandID   = "syncedBrand"
	syncedProductID = "syncedProduct"
)

func syncedEntry(id, contentType string) string {
	return `{"sys":{"id":"` + id + `","type":"Entry","contentType":{"sys":{"type":"Link","linkType":"ContentType","id":"` + contentType + `"}}},"fields":{}}`
}

// syncContentful answers an initial sync with a new brand and a new product, and every later sync
// with the deletion of that product.
func syncContentful(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/vnd.contentful.delivery.v1+json")
	switch {
	case strings.HasSuffix(r.URL.Path, "/sync"):
		items := `{"sys":{"id":"` + syncedProductID + `","type":"DeletedEntry"}}`
		if r.URL.Query().Get("initial") == "true" {
			items = syncedEntry(syncedBrandID, ContentTypeBrand) + `,` + syncedEntry(syncedProductID, ContentTypeProduct)
		}
		_, _ = io.WriteString(w, `{"sys":{"type":"Array"},"nextSyncUrl":"https://cdn.contentful.com/spaces/OFFLINE/sync?sync_token=next","items":[`+items+`]}`)
	case strings.HasSuffix(r.URL.Path, "/tags"):
		_, _ = io.WriteString(w, `{"sys":{"type":"Array"},"total":0,"skip":0,"limit":1000,"items":[]}`)
	default:
		http.Error(w, "unexpected request", http.StatusNotFound)
	}
}

func newSyncTestClient(t *testing.T, filter bool) *ContentfulClient {
	t.Helper()
	cc := newLockTestClient(t)
	srv := httptest.NewServer(http.HandlerFunc(syncContentful))
	t.Cleanup(srv.Close)
	cc.Client.SetBaseURL(srv.URL)
	cc.cacheMutex.sharedDataGcLock.Lock()
	cc.offline = false // sync needs an online client
	cc.cacheMutex.sharedDataGcLock.Unlock()
	if err := cc.SetSyncContentTypeFilter(filter); err != nil {
		t.Fatal(err)
	}
	return cc
}

func TestSyncCachesEveryContentTypeByDefault(t *testing.T) {
	cc := newSyncTestClient(t, false)
	if _, _, err := cc.syncCache(context.Background(), []string{ContentTypeBrand}); err != nil {
		t.Fatal(err)
	}
	if _, ok := cc.Cache.entryMaps.product[syncedProductID]; !ok {
		t.Fatal("the synced product is not cached")
	}
}

func TestSyncContentTypeFilter(t *testing.T) {
	ctx := context.Background()
	cc := newSyncTestClient(t, true)
	if _, _, err := cc.syncCache(ctx, []string{ContentTypeBrand}); err != nil {
		t.Fatal(err)
	}
	if _, ok := cc.Cache.entryMaps.brand[syncedBrandID]; !ok {
		t.Fatal("the synced brand is not cached")
	}
	if _, ok := cc.Cache.entryMaps.product[syncedProductID]; ok {
		t.Fatal("the synced product is cached, though only brands were asked for")
	}

	if _, _, err := cc.syncCache(ctx, []string{ContentTypeProduct, ContentTypeBrand}); err == nil || !strings.Contains(err.Error(), "ResetSync") {
		t.Fatalf("expected a sync with another list to fail, got %v", err)
	}

	synced, _, err := cc.syncCache(ctx, []string{ContentTypeBrand})
	if err != nil {
		t.Fatal(err)
	}
	if len(synced) != 0 {
		t.Fatalf("expected the deletion of the product the cache never held to be skipped, got %v", synced)
	}

	cc.ResetSync()
	if _, _, err := cc.syncCache(ctx, []string{ContentTypeProduct, ContentTypeBrand}); err != nil {
		t.Fatal(err)
	}
	if _, ok := cc.Cache.entryMaps.product[syncedProductID]; !ok {
		t.Fatal("the synced product is not cached after ResetSync widened the list")
	}
}

func TestSyncContentTypeFilterOnlyChangesBeforeTheFirstSync(t *testing.T) {
	for _, filter := range []bool{true, false} {
		cc := newSyncTestClient(t, filter)
		if _, _, err := cc.syncCache(context.Background(), []string{ContentTypeBrand}); err != nil {
			t.Fatal(err)
		}
		if err := cc.SetSyncContentTypeFilter(!filter); err == nil {
			t.Fatalf("expected switching the filter to %v after a sync to fail", !filter)
		}
		if err := cc.SetSyncContentTypeFilter(filter); err != nil {
			t.Fatalf("expected keeping the filter at %v to succeed, got %v", filter, err)
		}
		cc.ResetSync()
		if err := cc.SetSyncContentTypeFilter(!filter); err != nil {
			t.Fatalf("expected switching the filter to %v after ResetSync to succeed, got %v", !filter, err)
		}
	}
}

func TestSyncContentTypeFilterWaitsForARunningUpdate(t *testing.T) {
	cc := newSyncTestClient(t, false)
	if err := cc.cacheMutex.cacheUpdateGcLock.lock(context.Background()); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cc.SetSyncContentTypeFilter(true) }()
	select {
	case err := <-done:
		t.Fatalf("the filter changed while a cache update was running: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	cc.cacheMutex.cacheUpdateGcLock.unlock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
