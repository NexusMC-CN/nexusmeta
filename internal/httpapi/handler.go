// Package httpapi exposes only verified, immutable metadata and bounded status.
package httpapi

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"nexusmc.local/nexusmeta/internal/repository"
	"strings"
)

func New(store *repository.Store) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "If-None-Match")
		w.Header().Set("Access-Control-Expose-Headers", "ETag, Cache-Control")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD, OPTIONS")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		b, ct, e := store.ReadPublicContext(r.Context(), r.URL.Path)
		if e != nil {
			w.Header().Set("Cache-Control", "no-store")
			code := http.StatusNotFound
			if r.URL.Path == "/v1/index.json" {
				code = http.StatusServiceUnavailable
			}
			w.WriteHeader(code)
			return
		}
		w.Header().Set("Content-Type", ct)
		etag := fmt.Sprintf(`"%x"`, sha256.Sum256(b))
		w.Header().Set("ETag", etag)
		cache := "public, max-age=30"
		if strings.HasPrefix(r.URL.Path, "/v1/snapshots/") {
			cache = "public, max-age=31536000, immutable"
		}
		w.Header().Set("Cache-Control", cache)
		for _, candidate := range strings.Split(r.Header.Get("If-None-Match"), ",") {
			candidate = strings.TrimSpace(candidate)
			if candidate == "*" || strings.TrimPrefix(candidate, "W/") == etag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
		}
		w.Header().Set("Content-Length", fmt.Sprint(len(b)))
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			_, _ = w.Write(b)
		}
	})
}
