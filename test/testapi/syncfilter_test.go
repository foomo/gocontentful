package testapi

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const (
	syncedBrandID   = "syncedBrand"
	syncedProductID = "syncedProduct"
)

func syncedEntry(id, contentType string) string {
	return `{"sys":{"id":"` + id + `","type":"Entry","contentType":{"sys":{"type":"Link","linkType":"ContentType","id":"` + contentType + `"}}},"fields":{}}`
}

// syncContentful answers a sync with a new brand and a new product.
func syncContentful(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/vnd.contentful.delivery.v1+json")
	switch {
	case strings.HasSuffix(r.URL.Path, "/sync"):
		_, _ = io.WriteString(w, `{"sys":{"type":"Array"},"nextSyncUrl":"https://cdn.contentful.com/spaces/OFFLINE/sync?sync_token=next","items":[`+
			syncedEntry(syncedBrandID, ContentTypeBrand)+`,`+syncedEntry(syncedProductID, ContentTypeProduct)+`]}`)
	case strings.HasSuffix(r.URL.Path, "/tags"):
		_, _ = io.WriteString(w, `{"sys":{"type":"Array"},"total":0,"skip":0,"limit":1000,"items":[]}`)
	default:
		http.Error(w, "unexpected request", http.StatusNotFound)
	}
}

func TestSyncCachesOnlyTheGivenContentTypes(t *testing.T) {
	cc := newLockTestClient(t)
	srv := httptest.NewServer(http.HandlerFunc(syncContentful))
	t.Cleanup(srv.Close)
	cc.Client.SetBaseURL(srv.URL)
	cc.cacheMutex.sharedDataGcLock.Lock()
	cc.offline = false // sync needs an online client
	cc.cacheMutex.sharedDataGcLock.Unlock()

	if _, _, err := cc.syncCache(context.Background(), []string{ContentTypeBrand}); err != nil {
		t.Fatal(err)
	}
	if _, ok := cc.Cache.entryMaps.brand[syncedBrandID]; !ok {
		t.Fatal("the synced brand is not cached")
	}
	if _, ok := cc.Cache.entryMaps.product[syncedProductID]; ok {
		t.Fatal("the synced product is cached, though only brands were asked for")
	}
}
