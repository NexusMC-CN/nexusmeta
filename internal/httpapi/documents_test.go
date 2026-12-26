package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"nexusmc.local/nexusmeta/internal/repository"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Catch excluding new documents from public reads/export or changing readonly/cache behavior.
func TestDocumentHTTPAndStaticConsistency(t *testing.T) {
	root := t.TempDir()
	s, e := repository.Open(root)
	if e != nil {
		t.Fatal(e)
	}
	docs := []repository.Document{
		{Kind: "resources", Body: json.RawMessage("{\n\"schema_version\":1,\"document_type\":\"resource_report\",\"components\":[]\n}\n")},
		{Kind: "installations", Body: json.RawMessage(`{"schema_version":1,"document_type":"installation_plan","downloads":[]}`)},
	}
	idx, e := s.PublishDocuments(context.Background(), docs, time.Now())
	if e != nil {
		t.Fatal(e)
	}
	dest := filepath.Join(t.TempDir(), "public")
	if e = s.Export(context.Background(), dest); e != nil {
		t.Fatal(e)
	}
	h := New(s)
	for _, doc := range docs {
		p := fmt.Sprintf("/v1/snapshots/%s/%s/%x.json", idx.SnapshotID, doc.Kind, sha256.Sum256(doc.Body))
		request := func(method, etag string) *httptest.ResponseRecorder {
			r := httptest.NewRequest(method, p, nil)
			r.Header.Set("If-None-Match", etag)
			r.Header.Set("Origin", "https://launcher.example")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			return w
		}
		got := request(http.MethodGet, "")
		wantETag := fmt.Sprintf(`"%x"`, sha256.Sum256(doc.Body))
		if got.Code != http.StatusOK || !bytes.Equal(got.Body.Bytes(), doc.Body) || got.Header().Get("Content-Type") != "application/json" || got.Header().Get("ETag") != wantETag {
			t.Fatalf("invalid document GET: %s: %d %s", p, got.Code, got.Body.String())
		}
		if got.Header().Get("Access-Control-Allow-Origin") != "*" || got.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
			t.Fatalf("missing public immutable headers: %v", got.Header())
		}
		static, e := os.ReadFile(filepath.Join(dest, filepath.FromSlash(strings.TrimPrefix(p, "/"))))
		if e != nil || !bytes.Equal(static, got.Body.Bytes()) {
			t.Fatal("HTTP/static document bytes differ", e)
		}
		if head := request(http.MethodHead, ""); head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("Content-Length") != fmt.Sprint(len(doc.Body)) {
			t.Fatalf("invalid document HEAD: %d %v", head.Code, head.Header())
		}
		for _, match := range []string{wantETag, "W/" + wantETag, `"unrelated", ` + wantETag, "*"} {
			if cached := request(http.MethodGet, match); cached.Code != http.StatusNotModified || cached.Body.Len() != 0 {
				t.Fatalf("invalid conditional document request %s: %d", match, cached.Code)
			}
		}
		if preflight := request(http.MethodOptions, ""); preflight.Code != http.StatusNoContent || preflight.Header().Get("Access-Control-Allow-Methods") != "GET, HEAD, OPTIONS" {
			t.Fatalf("invalid document preflight: %d %v", preflight.Code, preflight.Header())
		}
		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
			if write := request(method, ""); write.Code != http.StatusMethodNotAllowed || write.Header().Get("Allow") != "GET, HEAD, OPTIONS" {
				t.Fatalf("document accepted %s: %d", method, write.Code)
			}
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		canceled := httptest.NewRecorder()
		h.ServeHTTP(canceled, httptest.NewRequest(http.MethodGet, p, nil).WithContext(ctx))
		if canceled.Code == http.StatusOK {
			t.Fatal("canceled document HTTP request served")
		}
	}
	corruptPath := fmt.Sprintf("v1/snapshots/%s/resources/%x.json", idx.SnapshotID, sha256.Sum256(docs[0].Body))
	if e = os.WriteFile(filepath.Join(root, filepath.FromSlash(corruptPath)), []byte("{}"), 0600); e != nil {
		t.Fatal(e)
	}
	corrupt := httptest.NewRecorder()
	h.ServeHTTP(corrupt, httptest.NewRequest(http.MethodGet, "/"+corruptPath, nil))
	if corrupt.Code != http.StatusNotFound || corrupt.Header().Get("Cache-Control") != "no-store" || corrupt.Body.Len() != 0 {
		t.Fatalf("corrupt report exposed: %d %s", corrupt.Code, corrupt.Body.String())
	}
	if e := s.Export(context.Background(), filepath.Join(t.TempDir(), "corrupt-export")); e == nil {
		t.Fatal("corrupt report exported")
	}
}
