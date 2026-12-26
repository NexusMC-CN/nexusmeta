package nexusmeta_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	nexusmeta "github.com/NexusMC-CN/nexusmeta/sdk/go"
)

func hash(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func encode(v any) []byte  { b, _ := json.Marshal(v); return b }

type fixture struct {
	index    []byte
	objects  map[string][]byte
	manifest map[string]any
}

func snapshotFixture(path string, body []byte) *fixture {
	f := &fixture{objects: map[string][]byte{}, manifest: map[string]any{"schemaVersion": 1, "createdAt": "2026-10-31T00:00:00Z", "files": []any{map[string]any{"path": path, "size": len(body), "sha256": hash(body), "contentType": "application/json", "provider": "minecraft"}}}}
	f.publish(map[string][]byte{path: body})
	return f
}
func (f *fixture) publish(files map[string][]byte) {
	m := encode(f.manifest)
	id := hash(m)
	prefix := "/v1/snapshots/" + id + "/"
	f.objects[prefix+"manifest.json"] = m
	for p, b := range files {
		f.objects[prefix+p] = b
	}
	f.index = encode(map[string]any{"schemaVersion": 1, "snapshotId": id, "manifestUrl": prefix + "manifest.json", "publishedAt": "2026-10-31T00:00:00Z"})
}
func serve(t *testing.T, f *fixture) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/index.json" {
			w.Write(f.index)
			return
		}
		if b, ok := f.objects[r.URL.Path]; ok {
			w.Write(b)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(s.Close)
	return s
}
func open(t *testing.T, f *fixture) *nexusmeta.Snapshot {
	t.Helper()
	s := serve(t, f)
	c, e := nexusmeta.New(s.URL, s.Client())
	if e != nil {
		t.Fatal(e)
	}
	snap, e := c.Current(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	return snap
}

func TestManifestExposesCatalogRefreshAndKeepsLegacySnapshots(t *testing.T) {
	legacy := open(t, snapshotFixture("catalogs/minecraft.json", []byte(`{}`)))
	if legacy.Manifest().CatalogRefresh != nil {
		t.Fatal("legacy snapshot unexpectedly has a refresh run")
	}
	f := snapshotFixture("catalogs/minecraft.json", []byte(`{}`))
	f.manifest["providers"] = []any{
		map[string]any{"provider": "minecraft", "state": "refreshed", "sourceFetchedAt": "2026-10-31T00:00:00Z"},
		map[string]any{"provider": "quilt", "state": "missing"},
	}
	f.manifest["catalogRefresh"] = map[string]any{
		"mode": "sync-partial", "startedAt": "2026-10-30T23:59:00Z", "completedAt": "2026-10-31T00:00:00Z",
		"selectedProviders": []string{"minecraft", "quilt"}, "failedProviders": []string{"quilt"},
	}
	f.publish(map[string][]byte{"catalogs/minecraft.json": []byte(`{}`)})
	snap := open(t, f)
	got := snap.Manifest().CatalogRefresh
	if got == nil || got.Mode != "sync-partial" || got.StartedAt.Format(time.RFC3339) != "2026-10-30T23:59:00Z" || got.CompletedAt.Format(time.RFC3339) != "2026-10-31T00:00:00Z" || strings.Join(got.SelectedProviders, ",") != "minecraft,quilt" || strings.Join(got.FailedProviders, ",") != "quilt" {
		t.Fatalf("refresh run not exposed: %+v", got)
	}
	got.SelectedProviders[0] = "changed"
	if snap.Manifest().CatalogRefresh.SelectedProviders[0] == "changed" {
		t.Fatal("manifest refresh run is mutable")
	}
}

func TestCurrentRejectsMalformedCatalogRefresh(t *testing.T) {
	for name, mutate := range map[string]func(map[string]any){
		"unknown mode":              func(run map[string]any) { run["mode"] = "partial" },
		"reversed times":            func(run map[string]any) { run["completedAt"] = "2026-10-30T23:58:00Z" },
		"failure outside selection": func(run map[string]any) { run["failedProviders"] = []string{"fabric"} },
	} {
		t.Run(name, func(t *testing.T) {
			f := snapshotFixture("catalogs/minecraft.json", []byte(`{}`))
			run := map[string]any{"mode": "sync-partial", "startedAt": "2026-10-30T23:59:00Z", "completedAt": "2026-10-31T00:00:00Z", "selectedProviders": []string{"minecraft"}, "failedProviders": []string{"minecraft"}}
			mutate(run)
			f.manifest["catalogRefresh"] = run
			f.publish(map[string][]byte{"catalogs/minecraft.json": []byte(`{}`)})
			s := serve(t, f)
			c, err := nexusmeta.New(s.URL, s.Client())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := c.Current(context.Background()); err == nil {
				t.Fatal("accepted malformed catalog refresh run")
			}
		})
	}
}

func TestCurrentPreservesAndValidatesProviderProvenance(t *testing.T) {
	const oldID = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	for _, test := range []struct {
		name     string
		provider map[string]any
		valid    bool
	}{
		{"retained", map[string]any{"provider": "minecraft", "state": "retained", "originSnapshotId": oldID, "sourceFetchedAt": "2026-10-30T00:00:00Z", "historical": true}, true},
		{"missing", map[string]any{"provider": "quilt", "state": "missing"}, true},
		{"no origin", map[string]any{"provider": "minecraft", "state": "retained", "sourceFetchedAt": "2026-10-30T00:00:00Z"}, false},
		{"bad time", map[string]any{"provider": "minecraft", "state": "untouched", "originSnapshotId": oldID, "sourceFetchedAt": "yesterday"}, false},
		{"bad origin", map[string]any{"provider": "minecraft", "state": "retained", "originSnapshotId": "BAD", "sourceFetchedAt": "2026-10-30T00:00:00Z"}, false},
		{"missing with source", map[string]any{"provider": "quilt", "state": "missing", "sourceFetchedAt": "2026-10-30T00:00:00Z"}, false},
		{"missing with zero source", map[string]any{"provider": "quilt", "state": "missing", "sourceFetchedAt": "0001-01-01T00:00:00Z"}, false},
		{"missing with empty origin", map[string]any{"provider": "quilt", "state": "missing", "originSnapshotId": ""}, false},
		{"refreshed with zero source", map[string]any{"provider": "minecraft", "state": "refreshed", "sourceFetchedAt": "0001-01-01T00:00:00Z"}, false},
		{"unknown state", map[string]any{"provider": "minecraft", "state": "partial", "originSnapshotId": oldID, "sourceFetchedAt": "2026-10-30T00:00:00Z"}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := snapshotFixture("catalogs/minecraft.json", []byte(`{}`))
			f.manifest["providers"] = []any{test.provider}
			f.publish(map[string][]byte{"catalogs/minecraft.json": []byte(`{}`)})
			s := serve(t, f)
			c, err := nexusmeta.New(s.URL, s.Client())
			if err != nil {
				t.Fatal(err)
			}
			snap, err := c.Current(context.Background())
			if !test.valid {
				if err == nil {
					t.Fatal("accepted invalid provider provenance")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			manifest := snap.Manifest()
			if got := manifest.CreatedAt.Format("2006-01-02T15:04:05Z07:00"); got != "2026-10-31T00:00:00Z" {
				t.Fatalf("manifest timestamp lost: %s", got)
			}
			if len(manifest.Providers) != 1 || manifest.Providers[0].Provider != test.provider["provider"] {
				t.Fatalf("provenance not preserved: %+v", manifest.Providers)
			}
			manifest.Providers[0].Provider = "changed"
			if snap.Manifest().Providers[0].Provider == "changed" {
				t.Fatal("manifest provider slice is mutable")
			}
		})
	}
}

// Catches re-reading the current index or exposing mutable manifest state.
func TestSnapshotStaysPinnedAndFilesAreCopies(t *testing.T) {
	f := snapshotFixture("catalogs/minecraft.json", []byte("old bytes"))
	s := serve(t, f)
	c, e := nexusmeta.New(s.URL, s.Client())
	if e != nil {
		t.Fatal(e)
	}
	a, e := c.Current(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	oldID := a.ID()
	f.manifest["createdAt"] = "2026-11-01T00:00:00Z"
	f.publish(map[string][]byte{"catalogs/minecraft.json": []byte("new bytes")})
	files := a.Files()
	files[0].Path = "catalogs/other.json"
	files[0].SHA256 = strings.Repeat("0", 64)
	b, e := a.Read(context.Background(), "catalogs/minecraft.json")
	if e != nil || string(b) != "old bytes" || a.ID() != oldID {
		t.Fatalf("pinned: %q %v", b, e)
	}
	if _, e = a.Read(context.Background(), "catalogs/other.json"); e == nil {
		t.Fatal("unlisted read accepted")
	}
}

func TestRejectsCorruptManifestAndBodies(t *testing.T) {
	for _, kind := range []string{"manifest", "digest", "short", "long", "missing"} {
		t.Run(kind, func(t *testing.T) {
			f := snapshotFixture("catalogs/minecraft.json", []byte("expected"))
			var idx map[string]any
			json.Unmarshal(f.index, &idx)
			prefix := "/v1/snapshots/" + idx["snapshotId"].(string) + "/"
			switch kind {
			case "manifest":
				f.objects[prefix+"manifest.json"] = append(f.objects[prefix+"manifest.json"], ' ')
			case "digest":
				f.objects[prefix+"catalogs/minecraft.json"] = []byte("modified")
			case "short":
				f.objects[prefix+"catalogs/minecraft.json"] = []byte("short")
			case "long":
				f.objects[prefix+"catalogs/minecraft.json"] = []byte("expected-extra")
			case "missing":
				delete(f.objects, prefix+"catalogs/minecraft.json")
			}
			s := serve(t, f)
			c, _ := nexusmeta.New(s.URL, s.Client())
			snap, e := c.Current(context.Background())
			if kind == "manifest" {
				if e == nil {
					t.Fatal("bad manifest accepted")
				}
				return
			}
			if e != nil {
				t.Fatal(e)
			}
			if _, e = snap.Read(context.Background(), "catalogs/minecraft.json"); e == nil {
				t.Fatal("bad body accepted")
			}
		})
	}
}

func TestRejectsInvalidFileTables(t *testing.T) {
	for _, path := range []string{"../outside.json", "/catalogs/a.json", "catalogs/../a.json", "catalogs//a.json", "catalogs/%61.json", "catalogs/a\\b.json", "unknown/a.json", "resources/not-a-digest.json"} {
		t.Run(path, func(t *testing.T) {
			f := snapshotFixture(path, []byte("x"))
			s := serve(t, f)
			c, _ := nexusmeta.New(s.URL, s.Client())
			if _, e := c.Current(context.Background()); e == nil {
				t.Fatal("invalid path accepted")
			}
		})
	}
	for _, kind := range []string{"duplicate", "negative", "per-file", "aggregate", "count", "sha"} {
		t.Run(kind, func(t *testing.T) {
			f := snapshotFixture("sources/minecraft/0.json", []byte("x"))
			files := f.manifest["files"].([]any)
			first := files[0].(map[string]any)
			switch kind {
			case "duplicate":
				files = append(files, first)
			case "negative":
				first["size"] = -1
			case "per-file":
				first["size"] = 16<<20 + 1
			case "aggregate":
				files = nil
				for i := 0; i < 5; i++ {
					files = append(files, map[string]any{"path": fmt.Sprintf("sources/minecraft/%d.json", i), "sha256": hash([]byte("x")), "size": 16 << 20})
				}
			case "count":
				files = nil
				for i := 0; i < 1025; i++ {
					files = append(files, map[string]any{"path": fmt.Sprintf("catalogs/%d.json", i), "sha256": hash([]byte("x")), "size": 1})
				}
			case "sha":
				first["sha256"] = strings.Repeat("G", 64)
			}
			f.manifest["files"] = files
			f.publish(nil)
			s := serve(t, f)
			c, _ := nexusmeta.New(s.URL, s.Client())
			if _, e := c.Current(context.Background()); e == nil {
				t.Fatal("invalid table accepted")
			}
		})
	}
}

func TestHTTPPolicyAndCancellation(t *testing.T) {
	for _, base := range []string{"file:///tmp/meta", "https://user:pass@example.org", "https://example.org?query=1", "https://example.org/#fragment", "https://example.org/prefix"} {
		if _, e := nexusmeta.New(base, nil); e == nil {
			t.Fatalf("invalid base %s", base)
		}
	}
	for _, status := range []int{http.StatusFound, http.StatusNoContent, http.StatusInternalServerError} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Location", "/unexpected")
				w.WriteHeader(status)
			}))
			defer s.Close()
			c, _ := nexusmeta.New(s.URL, s.Client())
			if _, e := c.Current(context.Background()); e == nil {
				t.Fatal("non-200 accepted")
			}
		})
	}
	f := snapshotFixture("catalogs/minecraft.json", []byte("x"))
	s := serve(t, f)
	c, _ := nexusmeta.New(s.URL, s.Client())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := c.Current(ctx); e == nil {
		t.Fatal("cancellation ignored")
	}
	f.index = []byte(strings.Repeat(" ", 64<<10+1))
	if _, e := c.Current(context.Background()); e == nil {
		t.Fatal("index limit ignored")
	}
}

func TestManifestRejectsFileFieldAlias(t *testing.T) {
	f := snapshotFixture("catalogs/minecraft.json", []byte("x"))
	f.manifest["files"].([]any)[0].(map[string]any)["Path"] = "catalogs/minecraft.json"
	f.publish(nil)
	s := serve(t, f)
	c, _ := nexusmeta.New(s.URL, s.Client())
	if _, err := c.Current(context.Background()); err == nil {
		t.Fatal("manifest file alias accepted")
	}
}
