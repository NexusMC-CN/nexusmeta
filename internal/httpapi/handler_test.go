package httpapi

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http/httptest"
	"nexusmc.local/nexusmeta/internal/catalog"
	"nexusmc.local/nexusmeta/internal/repository"
	"testing"
	"time"
)

func TestReadonlyCacheAndPaths(t *testing.T) {
	s, _ := repository.Open(t.TempDir())
	h := New(s)
	req := func(method, p, etag string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, p, nil)
		if etag != "" {
			r.Header.Set("If-None-Match", etag)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := req("GET", "/v1/index.json", ""); w.Code != 503 {
		t.Fatal(w.Code)
	}
	b := []byte(`{"versions":[]}`)
	idx, e := s.Publish(context.Background(), []catalog.Bundle{{Catalog: catalog.Catalog{SchemaVersion: 1, GameID: catalog.GameID, Provider: "minecraft", GameVersions: []catalog.GameVersion{{ID: "1.21"}}, Compatibility: catalog.Compatibility{Status: "unknown"}}, Sources: []catalog.Source{{URL: "https://example.com/list.json", ContentType: "application/json", SHA256: fmt.Sprintf("%x", sha256.Sum256(b)), Body: b, FetchedAt: time.Now().UTC()}}}}, time.Now())
	if e != nil {
		t.Fatal(e)
	}
	w := req("GET", "/v1/index.json", "")
	if w.Code != 200 || w.Header().Get("Access-Control-Allow-Origin") != "*" || w.Header().Get("ETag") == "" {
		t.Fatal(w)
	}
	if v := req("GET", "/v1/index.json", "W/"+w.Header().Get("ETag")); v.Code != 304 || v.Body.Len() != 0 {
		t.Fatal(v)
	}
	if v := req("HEAD", idx.ManifestURL, ""); v.Code != 200 || v.Body.Len() != 0 || v.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Fatal(v)
	}
	for _, p := range []string{"/writer.lock", "/v1/../failure.json", "/v1/snapshots/../../failure.json", "/v1/snapshots/no/manifest.json", "/v1/index.json/"} {
		if v := req("GET", p, ""); v.Code != 404 {
			t.Fatalf("%s: %d", p, v.Code)
		}
	}
	if v := req("POST", "/v1/index.json", ""); v.Code != 405 {
		t.Fatal(v.Code)
	}
	if v := req("OPTIONS", "/v1/index.json", ""); v.Code != 204 {
		t.Fatal(v.Code)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, p := range []string{"/v1/index.json", "/v1/status.json", idx.ManifestURL} {
		r := httptest.NewRequest("GET", p, nil).WithContext(ctx)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code == 200 {
			t.Fatalf("canceled HTTP request served %s", p)
		}
	}
}
