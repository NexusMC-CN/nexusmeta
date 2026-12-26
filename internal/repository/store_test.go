package repository

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"nexusmc.local/nexusmeta/internal/catalog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func fixture() catalog.Bundle {
	b := []byte(`{"versions":[]}`)
	return catalog.Bundle{Catalog: catalog.Catalog{SchemaVersion: 1, GameID: catalog.GameID, Provider: "minecraft", GameVersions: []catalog.GameVersion{{ID: "1.21", Type: "release"}}, Compatibility: catalog.Compatibility{Status: "unknown"}}, Sources: []catalog.Source{{URL: "https://example.com/manifest.json", ContentType: "application/json", SHA256: fmt.Sprintf("%x", sha256.Sum256(b)), FetchedAt: time.Now().UTC(), Body: b}}}
}
func TestPublishExportAndFailure(t *testing.T) {
	s, e := Open(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	idx, e := s.Publish(context.Background(), []catalog.Bundle{fixture()}, time.Now().UTC())
	if e != nil {
		t.Fatal(e)
	}
	if idx.SnapshotID == "" {
		t.Fatal("missing snapshot")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e = s.Publish(ctx, []catalog.Bundle{fixture()}, time.Now()); e == nil {
		t.Fatal("cancel published")
	}
	got, e := s.Latest()
	if e != nil || got.SnapshotID != idx.SnapshotID {
		t.Fatal("lost prior entry", e)
	}
	if e = s.RecordFailure(time.Now(), "upstream_failed"); e != nil {
		t.Fatal(e)
	}
	if !s.Status(time.Now()).Ready || s.Status(time.Now()).LastFailure == nil {
		t.Fatal("status lost readiness or failure")
	}
	dest := filepath.Join(t.TempDir(), "public")
	if e = s.Export(context.Background(), dest); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(filepath.Join(dest, "v1", "index.json")); e != nil {
		t.Fatal(e)
	}
	if e = s.Export(context.Background(), dest); e == nil {
		t.Fatal("overwrote export")
	}
	if e = s.Export(context.Background(), s.root); e == nil {
		t.Fatal("exported over source")
	}
}
func TestCorruptionAndWriterLock(t *testing.T) {
	s, _ := Open(t.TempDir())
	idx, e := s.Publish(context.Background(), []catalog.Bundle{fixture()}, time.Now())
	if e != nil {
		t.Fatal(e)
	}
	lock := filepath.Join(s.root, "writer.lock")
	if e = os.WriteFile(lock, []byte("held"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Publish(context.Background(), []catalog.Bundle{fixture()}, time.Now()); e == nil {
		t.Fatal("concurrent writer accepted")
	}
	os.Remove(lock)
	p := filepath.Join(s.root, "v1", "snapshots", idx.SnapshotID, "catalogs", "minecraft.json")
	os.WriteFile(p, []byte("{}"), 0600)
	if _, e = s.Latest(); e == nil {
		t.Fatal("corruption ignored")
	}
	os.Remove(p)
	if _, e = s.Latest(); e == nil {
		t.Fatal("missing file ignored")
	}
}
func TestRejectPathsAndSymlink(t *testing.T) {
	s, _ := Open(t.TempDir())
	for _, p := range []string{"/writer.lock", "/v1/../writer.lock", "/v1/snapshots/no/manifest.json", "/v1/status-private.json"} {
		if _, _, e := s.ReadPublic(p); e == nil {
			t.Fatalf("exposed %s", p)
		}
	}
	outside := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if e := os.Symlink(outside, link); e != nil {
		t.Skip("symlinks unavailable:", e)
	}
	if _, e := Open(link); e == nil {
		t.Fatal("symlink root accepted")
	}
}

// Catch accepting an executable upstream body or publishing after fetch failure.
func TestUnsafeSourceAndSynchronization(t *testing.T) {
	s, _ := Open(t.TempDir())
	initial, e := s.Publish(context.Background(), []catalog.Bundle{fixture()}, time.Now())
	if e != nil {
		t.Fatal(e)
	}
	bad := fixture()
	bad.Sources[0].Body = []byte(`<html><script>bad()</script></html>`)
	bad.Sources[0].ContentType = "text/html"
	bad.Sources[0].SHA256 = fmt.Sprintf("%x", sha256.Sum256(bad.Sources[0].Body))
	if _, e = s.Publish(context.Background(), []catalog.Bundle{bad}, time.Now()); e == nil {
		t.Fatal("executable source accepted")
	}
	entered := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, e := s.Synchronize(context.Background(), func(context.Context) ([]catalog.Bundle, error) {
			close(entered)
			<-release
			return nil, fmt.Errorf("private failure")
		})
		done <- e
	}()
	<-entered
	other, _ := Open(s.root)
	if _, e = other.Synchronize(context.Background(), func(context.Context) ([]catalog.Bundle, error) {
		t.Error("fetch entered despite held lock")
		return nil, nil
	}); e == nil {
		t.Error("second writer accepted")
	}
	close(release)
	if e = <-done; e == nil {
		t.Fatal("fetch failure hidden")
	}
	idx, e := s.Latest()
	if e != nil || idx.SnapshotID != initial.SnapshotID {
		t.Fatal("failure changed index", e)
	}
	if f := s.Status(time.Now()).LastFailure; f == nil || f.Code != "sync_failed" {
		t.Fatal(f)
	}
}
func TestSnapshotSymlinkAndStaticExport(t *testing.T) {
	s, _ := Open(t.TempDir())
	idx, e := s.Publish(context.Background(), []catalog.Bundle{fixture()}, time.Now())
	if e != nil {
		t.Fatal(e)
	}
	dest := filepath.Join(t.TempDir(), "export")
	if e = s.Export(context.Background(), dest); e != nil {
		t.Fatal(e)
	}
	exported, _ := Open(dest)
	if got, e := exported.Latest(); e != nil || got.SnapshotID != idx.SnapshotID {
		t.Fatal("export not independently readable", e)
	}
	p := filepath.Join(s.root, "v1", "snapshots", idx.SnapshotID, "catalogs", "minecraft.json")
	data, _ := os.ReadFile(p)
	outside := filepath.Join(t.TempDir(), "secret.json")
	os.WriteFile(outside, data, 0600)
	os.Remove(p)
	if e = os.Symlink(outside, p); e != nil {
		t.Skip("symlink unavailable", e)
	}
	if _, _, e = s.ReadPublic("/v1/snapshots/" + idx.SnapshotID + "/catalogs/minecraft.json"); e == nil {
		t.Fatal("symlink exposed")
	}
}

type cancelAtBoundary struct {
	context.Context
	calls int
}

func (c *cancelAtBoundary) Err() error {
	c.calls++
	if c.calls >= 4 {
		return context.Canceled
	}
	return nil
}
func TestCanceledBeforeCommitKeepsOldIndex(t *testing.T) {
	s, _ := Open(t.TempDir())
	first, e := s.Publish(context.Background(), []catalog.Bundle{fixture()}, time.Now())
	if e != nil {
		t.Fatal(e)
	}
	ctx := &cancelAtBoundary{Context: context.Background()}
	if _, e = s.Publish(ctx, []catalog.Bundle{fixture()}, time.Now().Add(time.Hour)); e != context.Canceled {
		t.Fatal("expected cancellation", e)
	}
	idx, e := s.Latest()
	if e != nil || idx.SnapshotID != first.SnapshotID {
		t.Fatal("cancellation replaced entry", e)
	}
	if _, _, e = s.ReadPublic(first.ManifestURL); e != nil {
		t.Fatal("old snapshot unavailable", e)
	}
}
func TestXMLAndMalformedSources(t *testing.T) {
	for _, tc := range []struct {
		body, kind string
		ok         bool
	}{{`<metadata><version>1</version></metadata>`, "text/xml", true}, {`<metadata>`, "application/xml", false}, {`<one/><two/>`, "application/xml", false}, {`<!DOCTYPE metadata><metadata/>`, "application/xml", false}, {`<?xml-stylesheet href="https://bad.test"?><metadata/>`, "application/xml", false}, {`{`, "application/json", false}} {
		t.Run(tc.body, func(t *testing.T) {
			s, _ := Open(t.TempDir())
			b := fixture()
			b.Sources[0].Body = []byte(tc.body)
			b.Sources[0].ContentType = tc.kind
			b.Sources[0].SHA256 = fmt.Sprintf("%x", sha256.Sum256(b.Sources[0].Body))
			_, e := s.Publish(context.Background(), []catalog.Bundle{b}, time.Now())
			if (e == nil) != tc.ok {
				t.Fatal(e)
			}
		})
	}
}

func TestManifestBudgets(t *testing.T) {
	s, _ := Open(t.TempDir())
	for _, count := range []int{166, 1} {
		m := Manifest{SchemaVersion: 1, CreatedAt: time.Now(), Files: make([]File, count)}
		for i := range m.Files {
			m.Files[i] = File{Path: fmt.Sprintf("sources/minecraft/%d.json", i), Size: 17 << 20, SHA256: strings.Repeat("a", 64)}
		}
		b := encode(m)
		id := digest(b)
		p := filepath.Join(s.root, "v1", "snapshots", id, "manifest.json")
		if e := writeFile(p, b); e != nil {
			t.Fatal(e)
		}
		if _, _, e := s.manifest(id); !errors.Is(e, errLimits) {
			t.Fatalf("expected bounded manifest rejection, got %v", e)
		}
	}
}

func TestCurrentSourcesAreVerifiedCopies(t *testing.T) {
	s, _ := Open(t.TempDir())
	if _, e := s.CurrentSources(); !errors.Is(e, ErrNotReady) {
		t.Fatal(e)
	}
	b := fixture()
	if _, e := s.Publish(context.Background(), []catalog.Bundle{b}, time.Now()); e != nil {
		t.Fatal(e)
	}
	sources, e := s.CurrentSources()
	if e != nil || len(sources) != 1 {
		t.Fatal(e)
	}
	if sources[0].URL != "https://example.com/manifest.json" || string(sources[0].Body) != `{"versions":[]}` {
		t.Fatal("source not reconstructed")
	}
	sources[0].Body[0] = '!'
	sources[0].URL = "https://changed.test"
	again, e := s.CurrentSources()
	if e != nil || again[0].URL != b.Sources[0].URL || string(again[0].Body) != string(b.Sources[0].Body) {
		t.Fatal("caller mutated persisted cache", e)
	}
}

func TestExportPublicPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permission bits unavailable")
	}
	s, _ := Open(t.TempDir())
	if _, e := s.Publish(context.Background(), []catalog.Bundle{fixture()}, time.Now()); e != nil {
		t.Fatal(e)
	}
	dest := filepath.Join(t.TempDir(), "public")
	if e := s.Export(context.Background(), dest); e != nil {
		t.Fatal(e)
	}
	e := filepath.WalkDir(dest, func(p string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		i, e := d.Info()
		if e != nil {
			return e
		}
		want := os.FileMode(0644)
		if d.IsDir() {
			want = 0755
		}
		if i.Mode().Perm() != want {
			t.Errorf("%s permissions %o want %o", p, i.Mode().Perm(), want)
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
}

func TestExportAcrossVolumes(t *testing.T) {
	targetRoot := os.Getenv("NEXUSMETA_TEST_EXPORT_ROOT")
	if runtime.GOOS != "windows" || targetRoot == "" {
		t.Skip("set NEXUSMETA_TEST_EXPORT_ROOT to another Windows volume")
	}
	s, e := Open(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	if strings.EqualFold(filepath.VolumeName(s.root), filepath.VolumeName(targetRoot)) {
		t.Skip("export test requires distinct volumes")
	}
	parent, e := os.MkdirTemp(targetRoot, "nexusmeta-export-test-")
	if e != nil {
		t.Fatal(e)
	}
	defer os.RemoveAll(parent)
	idx, e := s.Publish(context.Background(), []catalog.Bundle{fixture()}, time.Now())
	if e != nil {
		t.Fatal(e)
	}
	dest := filepath.Join(parent, "public")
	if e = s.Export(context.Background(), dest); e != nil {
		t.Fatal(e)
	}
	exported, e := Open(dest)
	if e != nil {
		t.Fatal(e)
	}
	got, e := exported.Latest()
	if e != nil || got.SnapshotID != idx.SnapshotID {
		t.Fatal("cross-volume export unusable", e)
	}
}

func TestCanceledPublicReads(t *testing.T) {
	s, _ := Open(t.TempDir())
	idx, e := s.Publish(context.Background(), []catalog.Bundle{fixture()}, time.Now())
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, path := range []string{"/v1/index.json", "/v1/status.json", idx.ManifestURL, "/v1/snapshots/" + idx.SnapshotID + "/catalogs/minecraft.json"} {
		if _, _, e := s.ReadPublicContext(ctx, path); !errors.Is(e, context.Canceled) {
			t.Fatalf("%s ignored cancellation: %v", path, e)
		}
	}
}

type cancelAfterRead struct {
	reader *strings.Reader
	cancel context.CancelFunc
	bytes  int
}

func (r *cancelAfterRead) Read(p []byte) (int, error) {
	n, e := r.reader.Read(p)
	r.bytes += n
	r.cancel()
	return n, e
}
func TestReadBoundsActualBytesAndCancellation(t *testing.T) {
	if _, e := readBounded(context.Background(), strings.NewReader(strings.Repeat("x", 65)), 64); !errors.Is(e, errLimits) {
		t.Fatalf("read exceeded actual-byte limit: %v", e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := &cancelAfterRead{reader: strings.NewReader(strings.Repeat("x", 128<<10)), cancel: cancel}
	if _, e := readBounded(ctx, r, 256<<10); !errors.Is(e, context.Canceled) {
		t.Fatalf("chunk cancellation ignored: %v", e)
	}
	if r.bytes > 32<<10 {
		t.Fatalf("read %d bytes after first cancellation", r.bytes)
	}
}

func TestSnapshotTotalReadBudget(t *testing.T) {
	s, _ := Open(t.TempDir())
	m := Manifest{SchemaVersion: 1, CreatedAt: time.Now()}
	for i := 0; i < 5; i++ {
		m.Files = append(m.Files, File{Path: fmt.Sprintf("sources/minecraft/%d.json", i), Size: 13 << 20, SHA256: strings.Repeat("a", 64)})
	}
	b := encode(m)
	id := digest(b)
	if e := writeFile(filepath.Join(s.root, "v1", "snapshots", id, "manifest.json"), b); e != nil {
		t.Fatal(e)
	}
	if _, _, e := s.ReadPublicContext(context.Background(), "/v1/snapshots/"+id+"/manifest.json"); !errors.Is(e, errLimits) {
		t.Fatalf("65MiB snapshot must fail work budget before reading files: %v", e)
	}
	m.Files = m.Files[:4]
	for i := range m.Files {
		m.Files[i].Size = 16 << 20
	}
	b = encode(m)
	id = digest(b)
	if e := writeFile(filepath.Join(s.root, "v1", "snapshots", id, "manifest.json"), b); e != nil {
		t.Fatal(e)
	}
	if _, _, e := s.ReadPublicContext(context.Background(), "/v1/snapshots/"+id+"/manifest.json"); !os.IsNotExist(e) {
		t.Fatalf("64MiB boundary should pass budget and reach missing-file validation: %v", e)
	}
}
