package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"nexusmc.local/nexusmeta/internal/catalog"
	"nexusmc.local/nexusmeta/internal/repository"
)

// Catch losing the public stale signal on report publish or exposing private
// recovery metadata through LastFailure after a successful directory refresh.
func TestStatusRetainsCatalogFailureAndHidesPrivateRecovery(t *testing.T) {
	root := t.TempDir()
	s, e := repository.Open(root)
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now().UTC().Add(-time.Minute)
	body := []byte(`{"versions":[]}`)
	bundles := []catalog.Bundle{{Catalog: catalog.Catalog{SchemaVersion: 1, GameID: catalog.GameID, Provider: "minecraft", GameVersions: []catalog.GameVersion{{ID: "1.21"}}, Compatibility: catalog.Compatibility{Status: "unknown"}}, Sources: []catalog.Source{{URL: "https://example.com/list.json", ContentType: "application/json", SHA256: fmt.Sprintf("%x", sha256.Sum256(body)), Body: body, FetchedAt: now}}}}
	if _, e = s.Publish(context.Background(), bundles, now); e != nil {
		t.Fatal(e)
	}
	failedAt := now.Add(time.Second)
	if e = s.RecordFailure(failedAt, "sync_failed"); e != nil {
		t.Fatal(e)
	}
	if _, e = s.PublishDocuments(context.Background(), []repository.Document{{Kind: "resources", Body: json.RawMessage(`{"schema_version":1,"document_type":"resource_report"}`)}}, now.Add(2*time.Second)); e != nil {
		t.Fatal(e)
	}
	h := New(s)
	read := func(wantStale bool) {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/status.json", nil))
		var got struct {
			Ready       bool                       `json:"ready"`
			Stale       bool                       `json:"stale"`
			LastFailure map[string]json.RawMessage `json:"lastFailure"`
		}
		if e := json.Unmarshal(w.Body.Bytes(), &got); e != nil || w.Code != http.StatusOK || !got.Ready || got.Stale != wantStale {
			t.Fatalf("wrong public failure status: %d %s %v", w.Code, w.Body.String(), e)
		}
		if len(got.LastFailure) != 2 || string(got.LastFailure["code"]) != `"sync_failed"` || string(got.LastFailure["at"]) != fmt.Sprintf("%q", failedAt.Format(time.RFC3339Nano)) || bytes.Contains(w.Body.Bytes(), []byte("recovered_by_snapshot")) {
			t.Fatalf("private marker leaked or original failure changed: %s", w.Body.String())
		}
	}
	read(true)
	if _, e = s.Publish(context.Background(), bundles, now.Add(3*time.Second)); e != nil {
		t.Fatal(e)
	}
	private, e := os.ReadFile(filepath.Join(root, "failure.json"))
	if e != nil || !bytes.Contains(private, []byte("recovered_by_snapshot")) {
		t.Fatal("fixture did not write private recovery evidence", e)
	}
	read(false)
}
